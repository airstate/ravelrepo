// Package freshness decides whether a task can be skipped. The decision is a
// pure function of facts the caller gathers, so every rule is unit-tested
// without a file system.
package freshness

import (
	"fmt"
	"slices"
	"sort"
)

// Kind is the outcome of a decision.
type Kind string

const (
	StatSkip Kind = "stat-skip" // nothing newer than the stamp
	HashSkip Kind = "hash-skip" // something was touched, but the hash is unchanged
	Restore  Kind = "restored"  // a shared cache entry has this hash
	Run      Kind = "ran"       // the task must run
)

// Facts are what the stat path needs; none of them requires reading file
// content.
type Facts struct {
	CacheOff      bool              // cache: false
	Forced        bool              // --force
	OutputsOK     bool              // every positive output glob matches something
	MissingOutput string            // the first glob that matched nothing, for the cause
	HasStamp      bool              // the task has a stamp
	StampHash     string            // the stamp's hash
	StampDeps     map[string]string // the dependency hashes recorded in the stamp
	OwnersOK      bool              // every output root's owner is this task at the stamp's hash
	NewerInput    string            // the first input file newer than the stamp; "" if none
	PathsChanged  bool              // an input was added or removed since the stamp
	DepHashes     map[string]string // the dependencies' current hashes
	DepsAlwaysRun []string          // dependencies with cache: false; they count as changed
	WatchDirty    bool              // a watch event marked the task: skip the stat path
	// ContextChanged names the first non-file part of the task hash
	// (definition, script, env, fingerprint, workspace) that differs from
	// the stamp's record; "" if none.
	ContextChanged string
}

// Decision is what to do next, and why.
type Decision struct {
	Kind  Kind
	Cause string
}

// StatPath applies the cheap checks. It returns ok=false when the hash path
// must decide.
func StatPath(facts Facts) (Decision, bool) {
	switch {
	case facts.CacheOff:
		return Decision{Run, "cache: false"}, true
	case facts.Forced:
		return Decision{Run, "--force"}, true
	case !facts.OutputsOK:
		// Never a skip, but the shared cache may still restore it: a fresh
		// worktree has no dist/ yet.
		return Decision{}, false
	case facts.WatchDirty:
		return Decision{}, false
	case !facts.HasStamp:
		return Decision{}, false
	case !facts.OwnersOK:
		return Decision{}, false
	case facts.NewerInput != "", facts.PathsChanged, facts.ContextChanged != "":
		return Decision{}, false
	case len(facts.DepsAlwaysRun) > 0:
		return Decision{}, false
	}
	if changed := changedDependency(facts.StampDeps, facts.DepHashes); changed != "" {
		return Decision{}, false
	}
	return Decision{StatSkip, "up to date (stat path)"}, true
}

// HashFacts are what the hash path adds.
type HashFacts struct {
	Facts
	Hash          string
	CacheAllowed  bool // cache: true (not "local"), and --no-cache not given
	CacheHasEntry bool // the shared cache holds an entry for this hash
}

// HashPath decides once the task hash is known. It must only be called when
// StatPath returned ok=false.
func HashPath(facts HashFacts) Decision {
	// A cache: false dependency ran again, and nothing in its hash says what
	// it wrote: the dependents run too.
	if len(facts.DepsAlwaysRun) > 0 {
		return Decision{Run, cause(facts)}
	}
	if facts.OutputsOK && facts.HasStamp && facts.OwnersOK && facts.Hash == facts.StampHash {
		return Decision{HashSkip, "up to date (hash unchanged)"}
	}
	if facts.CacheAllowed && facts.CacheHasEntry {
		return Decision{Restore, "restored from the shared cache"}
	}
	return Decision{Run, cause(facts)}
}

func cause(facts HashFacts) string {
	switch {
	case !facts.OutputsOK:
		return fmt.Sprintf("output %s is missing", facts.MissingOutput)
	case !facts.HasStamp:
		return "no previous run"
	case !facts.OwnersOK:
		return "another task wrote its outputs"
	}
	if facts.ContextChanged != "" {
		return fmt.Sprintf("its %s changed", facts.ContextChanged)
	}
	if changed := changedDependency(facts.StampDeps, facts.DepHashes); changed != "" {
		return fmt.Sprintf("dependency %s changed", changed)
	}
	if len(facts.DepsAlwaysRun) > 0 {
		return fmt.Sprintf("dependency %s always runs", facts.DepsAlwaysRun[0])
	}
	if facts.NewerInput != "" {
		return fmt.Sprintf("input %s changed", facts.NewerInput)
	}
	if facts.PathsChanged {
		return "an input was added or removed"
	}
	return "inputs changed"
}

// changedDependency returns the first dependency (sorted) whose hash differs
// from the stamp's record, or that the stamp does not know.
func changedDependency(recorded, current map[string]string) string {
	names := make([]string, 0, len(current)+len(recorded))
	for name := range current {
		names = append(names, name)
	}
	for name := range recorded {
		names = append(names, name)
	}
	sort.Strings(names)
	names = slices.Compact(names)
	for _, name := range names {
		if recorded[name] != current[name] {
			return name
		}
	}
	return ""
}
