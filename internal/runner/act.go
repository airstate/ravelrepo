package runner

import (
	"context"
	"errors"
	"io/fs"
	"time"

	"github.com/social-square/ravel/internal/cache"
	"github.com/social-square/ravel/internal/config"
	"github.com/social-square/ravel/internal/freshness"
	"github.com/social-square/ravel/internal/graph"
	"github.com/social-square/ravel/internal/hashing"
	"github.com/social-square/ravel/internal/inputs"
	"github.com/social-square/ravel/internal/lock"
	"github.com/social-square/ravel/internal/state"
)

// runTask decides and acts for one non-persistent node.
func (engine *Engine) runTask(ctx context.Context, node *graph.Node) Result {
	started := time.Now()
	depHashes := engine.depHashes(node)
	if node.NoOp() {
		digest, err := hashing.NoOpHash(node.ID, depHashes)
		return engine.finish(node, started, Result{Outcome: OutcomeNoOp, Hash: digest.String(), Cause: "no script"}, err)
	}
	release, err := lock.AcquireAll(ctx, engine.lockRequests(node))
	if err != nil {
		return engine.finish(node, started, Result{Outcome: OutcomeCancelled}, err)
	}
	defer release()
	if node.Def.CacheModeOrDefault() == config.CacheOff {
		// Nothing to skip and nothing to store: no walk, no hash.
		return engine.execute(ctx, node, nil, "", depHashes, 0, started, "cache: false")
	}

	prep, err := engine.prepare(node, depHashes, engine.WatchDirty[node.ID])
	if err != nil {
		return engine.finish(node, started, Result{Outcome: OutcomeFailed}, err)
	}
	statDecision, decided := freshness.StatPath(prep.facts)
	if decided && statDecision.Kind == freshness.StatSkip {
		return engine.finish(node, started, Result{Outcome: OutcomeStatSkip, Hash: prep.stamp.Hash, Cause: statDecision.Cause}, nil)
	}
	markerNs, err := engine.Store.Now()
	if err != nil {
		return engine.finish(node, started, Result{Outcome: OutcomeFailed}, err)
	}
	hash, err := engine.hash(node, prep, depHashes)
	if err != nil {
		return engine.finish(node, started, Result{Outcome: OutcomeFailed}, err)
	}
	if decided { // --force: run, but still record the hash for dependents and the cache
		return engine.execute(ctx, node, prep, hash, depHashes, markerNs, started, statDecision.Cause)
	}
	decision := freshness.HashPath(freshness.HashFacts{
		Facts:         prep.facts,
		Hash:          hash,
		CacheAllowed:  engine.cacheAllowed(node),
		CacheHasEntry: engine.Cache != nil && engine.Cache.Has(cache.Key(hash)),
	})
	switch decision.Kind {
	case freshness.HashSkip:
		err := engine.writeStamp(node, prep, hash, depHashes, markerNs, "ran")
		return engine.finish(node, started, Result{Outcome: OutcomeHashSkip, Hash: hash, Cause: decision.Cause}, err)
	case freshness.Restore:
		result, ok, fallback := engine.restore(node, prep, hash, depHashes, markerNs, started)
		if ok {
			return result
		}
		decision.Cause = fallback
	}
	return engine.execute(ctx, node, prep, hash, depHashes, markerNs, started, decision.Cause)
}

// lockRequests takes the node's own output roots exclusively and its
// dependencies' output roots shared, so a reader never sees a dependency's
// outputs half rewritten.
func (engine *Engine) lockRequests(node *graph.Node) []lock.Request {
	requests := []lock.Request{}
	add := func(target *graph.Node, mode lock.Mode) {
		roots, _ := outputRoots(target.Def.Outputs)
		for _, root := range roots {
			requests = append(requests, lock.Request{Path: engine.Store.OutputLockPath(target.Package.Name, root), Mode: mode})
		}
	}
	add(node, lock.Exclusive)
	for _, depID := range node.Deps {
		add(engine.Graph.Nodes[depID], lock.Shared)
	}
	return requests
}

func (engine *Engine) cacheAllowed(node *graph.Node) bool {
	return engine.Cache != nil && !engine.Options.NoCache && !engine.Options.Force &&
		node.Def.CacheModeOrDefault() == config.CacheShared
}

// restore returns ok=false, with the reason, when the task must run instead.
func (engine *Engine) restore(node *graph.Node, prep *prepared, hash string, depHashes map[string]string, markerNs int64, started time.Time) (Result, bool, string) {
	if err := engine.claimOutputs(node, prep, hash); err != nil {
		return engine.finish(node, started, Result{Outcome: OutcomeFailed}, err), true, ""
	}
	logText, meta, err := engine.Cache.Restore(cache.Key(hash), engine.packageDir(node), engine.Store.TempDir(), node.Def.Outputs)
	if errors.Is(err, cache.ErrCorrupt) {
		return Result{}, false, "the cache entry was corrupt"
	}
	if errors.Is(err, cache.ErrEvicted) {
		return Result{}, false, "the cache entry was evicted during the restore"
	}
	if err != nil {
		return engine.finish(node, started, Result{Outcome: OutcomeFailed}, err), true, ""
	}
	engine.replay(node, logText)
	err = engine.writeStamp(node, prep, hash, depHashes, markerNs, "restored")
	cause := "restored from the shared cache"
	if meta.BuiltIn != "" {
		cause += " (built in " + meta.BuiltIn + ")"
	}
	return engine.finish(node, started, Result{Outcome: OutcomeRestored, Hash: hash, Cause: cause}, err), true, ""
}

// claimOutputs deletes the node's stamp and records it as the owner of its
// output roots before anything is written: a crash afterwards leaves no
// valid stamp, never a wrong one.
func (engine *Engine) claimOutputs(node *graph.Node, prep *prepared, hash string) error {
	if err := engine.Store.DeleteStamp(node.ID); err != nil {
		return err
	}
	for _, root := range prep.roots {
		if err := engine.Store.WriteOwner(node.Package.Name, root, state.Owner{Task: node.ID, Hash: hash}); err != nil {
			return err
		}
	}
	return nil
}

func (engine *Engine) writeStamp(node *graph.Node, prep *prepared, hash string, depHashes map[string]string, markerNs int64, result string) error {
	for _, root := range prep.roots {
		if err := engine.Store.WriteOwner(node.Package.Name, root, state.Owner{Task: node.ID, Hash: hash}); err != nil {
			return err
		}
	}
	return engine.Store.WriteStamp(node.ID, state.Stamp{Hash: hash, DepHashes: depHashes, StartedAtNs: markerNs, PathsDigest: prep.pathsDigest, Result: result, Context: prep.context})
}

// changedDuringRun re-stats the inputs after a run: an edit, addition or
// deletion that landed while the task ran means its outputs may not match
// its hash. An input stamped after the marker's tick changed; one stamped in
// that very tick is racy (the clock is coarse), so its content is hashed
// again and compared with the digest the task hash used.
func (engine *Engine) changedDuringRun(node *graph.Node, prep *prepared, markerNs int64) (bool, error) {
	listing, err := inputs.Walk(engine.Root, node.Package.Dir)
	if err != nil {
		return false, err
	}
	selection, err := inputs.Select(engine.Root, node.Package.Dir, listing, node.Def.InputsOrDefault(), node.Def.Outputs)
	if err != nil {
		return false, err
	}
	if pathsDigest(selection) != prep.pathsDigest {
		return true, nil
	}
	racy := []inputs.File{}
	if !engine.Config.TrustsModificationTimes() {
		racy = selection.Files // content only: every input is compared
	}
	for _, file := range selection.Files {
		if !engine.Config.TrustsModificationTimes() {
			break
		}
		switch changed := file.Stat.ChangedNs(); {
		case changed > markerNs:
			return true, nil
		case changed == markerNs:
			racy = append(racy, file)
		}
	}
	if len(racy) == 0 {
		return false, nil
	}
	rehashed, err := hashing.HashFiles(racy, hashing.NewMemo())
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil // deleted since the walk: changed
	}
	if err != nil {
		return false, err
	}
	for _, file := range rehashed.Files {
		if prep.digests[file.Rel] != file.Digest {
			return true, nil
		}
	}
	return false, nil
}

func (engine *Engine) finish(node *graph.Node, started time.Time, result Result, err error) Result {
	result.Task = node.ID
	result.DurationMs = time.Since(started).Milliseconds()
	if err != nil {
		result.Outcome = OutcomeFailed
		result.Cause = err.Error()
		result.Internal = true
	}
	engine.writeWhy(node, result)
	return result
}

func (engine *Engine) writeWhy(node *graph.Node, result Result) {
	atNs, _ := engine.Store.Now()
	why := state.Why{Task: node.ID, Decision: string(result.Outcome), Cause: result.Cause, Hash: result.Hash, AtNs: atNs}
	_ = engine.Store.WriteWhy(why)
}
