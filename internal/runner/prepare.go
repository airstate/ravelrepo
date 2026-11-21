package runner

import (
	"path/filepath"
	"strings"
	"sync"

	"github.com/social-square/ravel/internal/cache"
	"github.com/social-square/ravel/internal/config"
	"github.com/social-square/ravel/internal/freshness"
	"github.com/social-square/ravel/internal/graph"
	"github.com/social-square/ravel/internal/hashing"
	"github.com/social-square/ravel/internal/inputs"
	"github.com/social-square/ravel/internal/state"
)

// packageScan is one walk of a package and its memo, shared by every task
// of that package in one invocation.
type packageScan struct {
	once    sync.Once
	listing *inputs.Listing
	err     error

	packageName string
	memoMutex   sync.Mutex
	memo        *hashing.Memo
	memoUsed    bool
}

func (engine *Engine) scan(node *graph.Node) (*packageScan, error) {
	engine.scansMutex.Lock()
	scan, ok := engine.scans[node.Package.Dir]
	if !ok {
		scan = &packageScan{packageName: node.Package.Name}
		engine.scans[node.Package.Dir] = scan
	}
	engine.scansMutex.Unlock()
	scan.once.Do(func() {
		scan.listing, scan.err = inputs.Walk(engine.Root, node.Package.Dir)
		scan.memo = hashing.LoadMemo(engine.Store.MemoPath(node.Package.Name))
	})
	return scan, scan.err
}

// prepared is everything the decision needs about one node.
type prepared struct {
	facts       freshness.Facts
	selection   inputs.Selection
	scan        *packageScan
	stamp       state.Stamp
	roots       []string
	pathsDigest string
	digests     map[string]string // input path -> content digest, once hashed
	context     map[string]string // contextNames -> digest
}

func (engine *Engine) packageDir(node *graph.Node) string {
	return filepath.Join(engine.Root, filepath.FromSlash(node.Package.Dir))
}

// prepare gathers the stat-path facts. It reads no file content.
func (engine *Engine) prepare(node *graph.Node, depHashes map[string]string, watchDirty bool) (*prepared, error) {
	result := &prepared{facts: freshness.Facts{
		CacheOff:   node.Def.CacheModeOrDefault() == config.CacheOff,
		Forced:     engine.Options.Force,
		DepHashes:  depHashes,
		WatchDirty: watchDirty || !engine.Config.TrustsModificationTimes(),
		OutputsOK:  true,
		OwnersOK:   true,
	}}
	for _, depID := range node.Deps {
		if engine.Graph.Nodes[depID].Def.CacheModeOrDefault() == config.CacheOff {
			result.facts.DepsAlwaysRun = append(result.facts.DepsAlwaysRun, depID)
		}
	}
	roots, err := outputRoots(node.Def.Outputs)
	if err != nil {
		return nil, err
	}
	result.roots = roots
	if len(node.Def.Outputs) > 0 {
		ok, missing, err := cache.OutputsPresent(engine.packageDir(node), node.Def.Outputs)
		if err != nil {
			return nil, err
		}
		result.facts.OutputsOK, result.facts.MissingOutput = ok, missing
	}
	stamp, hasStamp := engine.Store.ReadStamp(node.ID)
	result.stamp = stamp
	result.facts.HasStamp, result.facts.StampHash, result.facts.StampDeps = hasStamp, stamp.Hash, stamp.DepHashes
	for _, root := range roots {
		owner, ok := engine.Store.ReadOwner(node.Package.Name, root)
		if !ok || owner.Task != node.ID || owner.Hash != stamp.Hash {
			result.facts.OwnersOK = false
		}
	}
	if result.context, err = engine.contextDigests(node); err != nil {
		return nil, err
	}
	if hasStamp {
		for _, name := range contextNames {
			if stamp.Context[name] != result.context[name] {
				result.facts.ContextChanged = name
				break
			}
		}
	}
	scan, err := engine.scan(node)
	if err != nil {
		return nil, err
	}
	result.scan = scan
	result.selection, err = inputs.Select(engine.Root, node.Package.Dir, scan.listing, node.Def.InputsOrDefault(), node.Def.Outputs)
	if err != nil {
		return nil, err
	}
	result.pathsDigest = pathsDigest(result.selection)
	if hasStamp {
		result.facts.NewerInput = newerThan(result.selection, stamp.StartedAtNs)
		result.facts.PathsChanged = stamp.PathsDigest != result.pathsDigest
	}
	return result, nil
}

// newerThan returns the first input file changed at or after startedAtNs.
// "At" counts: file systems stamp from a coarse clock (a few ms on Linux),
// so an edit in the same tick as the marker carries the marker's time.
func newerThan(selection inputs.Selection, startedAtNs int64) string {
	for _, file := range selection.Files {
		if file.Stat.ChangedNs() >= startedAtNs {
			return file.Rel
		}
	}
	return ""
}

// pathsDigest hashes the sorted input paths (and link targets), so adding
// or deleting an input shows without reading any content. Directory mtimes
// cannot do this: a build creating dist/ moves its parent's mtime too.
func pathsDigest(selection inputs.Selection) string {
	var builder strings.Builder
	for _, file := range selection.Files {
		builder.WriteString(file.Rel)
		builder.WriteByte(0)
		builder.WriteString(file.LinkTarget)
		builder.WriteByte(0)
	}
	return hashing.String(builder.String()).String()
}

// hash computes the task hash through the memo.
func (engine *Engine) hash(node *graph.Node, prep *prepared, depHashes map[string]string) (string, error) {
	prep.scan.memoMutex.Lock()
	memo := prep.scan.memo
	if engine.Config.TrustsModificationTimes() {
		for rel := range engine.WatchChanged[node.Package.Dir] {
			memo.Forget(strings.TrimPrefix(rel, "/"))
		}
		prep.scan.memoUsed = true
	} else {
		memo = hashing.NewMemo() // content only: every file is read
	}
	result, err := hashing.HashFiles(prep.selection.Files, memo)
	prep.scan.memoMutex.Unlock()
	if err != nil {
		return "", err
	}
	prep.digests = make(map[string]string, len(result.Files))
	for _, file := range result.Files {
		prep.digests[file.Rel] = file.Digest
	}
	workspaceDigest, err := engine.workspaceDigest()
	if err != nil {
		return "", err
	}
	digest, err := hashing.TaskHash(hashing.TaskInput{
		Task:         node.ID,
		Script:       node.Script,
		Definition:   node.Def,
		Files:        result.Files,
		Env:          hashing.EnvValues(node.Def.Env, engine.Environ),
		Fingerprints: engine.fingerprints.Of(node.Def.Fingerprint),
		Workspace:    workspaceDigest,
		Dependencies: depHashes,
	})
	return digest.String(), err
}

func (engine *Engine) workspaceDigest() (string, error) {
	engine.digestOnce.Do(func() {
		engine.digest, engine.digestErr = hashing.WorkspaceDigest(engine.Root)
	})
	return engine.digest, engine.digestErr
}

// saveMemos writes every memo used in this invocation, stamped with the
// marker time taken before any hashing, so a file changed during the run is
// racy and reread next time.
func (engine *Engine) saveMemos() {
	engine.scansMutex.Lock()
	defer engine.scansMutex.Unlock()
	for _, scan := range engine.scans {
		if scan.memo != nil && scan.memoUsed {
			_ = scan.memo.Save(engine.Store.MemoPath(scan.packageName), engine.startedAtNs)
		}
	}
}

func outputRoots(outputs []string) ([]string, error) {
	seen := map[string]bool{}
	roots := []string{}
	for _, glob := range outputs {
		if len(glob) > 0 && glob[0] == '!' {
			continue
		}
		root, err := config.OutputRoot(glob)
		if err != nil {
			return nil, err
		}
		if !seen[root] {
			seen[root] = true
			roots = append(roots, root)
		}
	}
	return roots, nil
}

// contextNames are the non-file parts of the task hash, in the order a
// change is reported.
var contextNames = []string{"definition", "script", "env", "fingerprint", "workspace"}

// contextDigests digests each non-file part of the task hash. All are cheap;
// fingerprint commands run once per invocation.
func (engine *Engine) contextDigests(node *graph.Node) (map[string]string, error) {
	workspace, err := engine.workspaceDigest()
	if err != nil {
		return nil, err
	}
	parts := map[string]hashing.TaskInput{
		"definition":  {Definition: node.Def},
		"script":      {Script: node.Script},
		"env":         {Env: hashing.EnvValues(node.Def.Env, engine.Environ)},
		"fingerprint": {Fingerprints: engine.fingerprints.Of(node.Def.Fingerprint)},
		"workspace":   {Workspace: workspace},
	}
	digests := make(map[string]string, len(parts))
	for name, part := range parts {
		digest, err := hashing.TaskHash(part)
		if err != nil {
			return nil, err
		}
		digests[name] = digest.String()
	}
	return digests, nil
}
