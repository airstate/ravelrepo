package runner

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/social-square/ravel/internal/fixture"
)

func TestBuildsInOrderThenSkips(t *testing.T) {
	box := newDefaultSandbox(t, "")
	first, reporter := box.run(t, []string{"build"}, []string{"@x/app..."}, Options{})

	assert.Equal(t, OutcomeRan, first["@x/lib#build"].Outcome)
	assert.Equal(t, OutcomeRan, first["@x/app#build"].Outcome)
	assert.Equal(t, []string{"@x/lib#build", "@x/app#build"}, reporter.started, "dependencies first")

	second, _ := box.run(t, []string{"build"}, []string{"@x/app..."}, Options{})
	assert.Equal(t, OutcomeStatSkip, second["@x/lib#build"].Outcome)
	assert.Equal(t, OutcomeStatSkip, second["@x/app#build"].Outcome)
	assert.Equal(t, 1, box.runs(t, "lib"))
}

func TestTouchedButUnchangedInputsTakeTheHashPath(t *testing.T) {
	box := newDefaultSandbox(t, "")
	box.run(t, []string{"build"}, nil, Options{})
	future := time.Now().Add(time.Minute)
	require.NoError(t, os.Chtimes(filepath.Join(box.root, "packages", "lib", "src", "a.txt"), future, future))

	results, _ := box.run(t, []string{"build"}, nil, Options{})
	assert.Equal(t, OutcomeHashSkip, results["@x/lib#build"].Outcome)
	assert.Equal(t, 1, box.runs(t, "lib"))
}

func TestChangedInputRunsWithACause(t *testing.T) {
	box := newDefaultSandbox(t, "")
	box.run(t, []string{"build"}, nil, Options{})
	fixture.File(t, box.root, "packages/lib/src/a.txt", "lib-a changed\n")

	results, _ := box.run(t, []string{"build"}, nil, Options{})
	assert.Equal(t, OutcomeRan, results["@x/lib#build"].Outcome)
	assert.Equal(t, "input src/a.txt changed", results["@x/lib#build"].Cause)
	assert.Equal(t, OutcomeRan, results["@x/app#build"].Outcome, "a dependent of a changed task runs too")
	assert.Equal(t, "dependency @x/lib#build changed", results["@x/app#build"].Cause)
}

func TestDependencyRebuiltInAnEarlierRunIsCaught(t *testing.T) {
	box := newDefaultSandbox(t, "")
	box.run(t, []string{"build"}, nil, Options{})
	fixture.File(t, box.root, "packages/lib/src/a.txt", "lib-a changed\n")
	box.run(t, []string{"build"}, []string{"@x/lib"}, Options{}) // only lib rebuilds

	results, _ := box.run(t, []string{"build"}, []string{"@x/app"}, Options{})
	assert.Equal(t, OutcomeRan, results["@x/app#build"].Outcome, "app's inputs are unchanged, but its dependency's hash moved")
}

func TestDeletedInputRuns(t *testing.T) {
	box := newDefaultSandbox(t, "")
	fixture.File(t, box.root, "packages/lib/src/extra.txt", "extra\n")
	box.run(t, []string{"build"}, []string{"@x/lib"}, Options{})
	require.NoError(t, os.Remove(filepath.Join(box.root, "packages", "lib", "src", "extra.txt")))

	results, _ := box.run(t, []string{"build"}, []string{"@x/lib"}, Options{})
	assert.Equal(t, OutcomeRan, results["@x/lib#build"].Outcome)
}

func TestDeletedOutputRuns(t *testing.T) {
	box := newDefaultSandbox(t, "")
	box.run(t, []string{"build"}, []string{"@x/lib"}, Options{})
	require.NoError(t, os.RemoveAll(filepath.Join(box.root, "packages", "lib", "dist")))

	results, _ := box.run(t, []string{"build"}, []string{"@x/lib"}, Options{})
	assert.Equal(t, OutcomeRan, results["@x/lib#build"].Outcome)
	assert.Contains(t, results["@x/lib#build"].Cause, "dist/** is missing")
}

func TestCacheOffAlwaysRuns(t *testing.T) {
	box := newDefaultSandbox(t, "")
	box.run(t, []string{"test"}, []string{"@x/lib"}, Options{})
	results, reporter := box.run(t, []string{"test"}, []string{"@x/lib"}, Options{})

	assert.Equal(t, OutcomeRan, results["@x/lib#test"].Outcome)
	assert.Contains(t, reporter.lines, "@x/lib#test: testing")
}

func TestFailureBlocksDependentsAndStopsTheRun(t *testing.T) {
	box := newDefaultSandbox(t, "")
	scripts := defaultScripts(box)
	scripts["lib"]["build"] = "echo broken >&2; exit 4"
	writeSandbox(t, box, scripts)

	results, _ := box.run(t, []string{"build"}, nil, Options{})
	assert.Equal(t, OutcomeFailed, results["@x/lib#build"].Outcome)
	assert.Equal(t, "exited with code 4", results["@x/lib#build"].Cause)
	assert.Equal(t, OutcomeBlocked, results["@x/app#build"].Outcome)
	assert.Equal(t, 0, box.runs(t, "app"))
	_, hasStamp := statePath(box, "@x/lib#build")
	assert.False(t, hasStamp, "a failed run leaves no stamp")
}

func TestForceRunsAndStillRecords(t *testing.T) {
	box := newDefaultSandbox(t, "")
	box.run(t, []string{"build"}, []string{"@x/lib"}, Options{})
	results, _ := box.run(t, []string{"build"}, []string{"@x/lib"}, Options{Force: true})

	assert.Equal(t, OutcomeRan, results["@x/lib#build"].Outcome)
	assert.Equal(t, 2, box.runs(t, "lib"))
	again, _ := box.run(t, []string{"build"}, []string{"@x/lib"}, Options{})
	assert.Equal(t, OutcomeStatSkip, again["@x/lib#build"].Outcome)
}

func TestAnEditDuringTheRunLeavesNoStamp(t *testing.T) {
	box := newDefaultSandbox(t, "")
	scripts := defaultScripts(box)
	scripts["lib"]["build"] = "mkdir -p dist && cat src/* > dist/out.txt && sleep 0.05 && echo edited >> src/a.txt"
	writeSandbox(t, box, scripts)

	box.run(t, []string{"build"}, []string{"@x/lib"}, Options{})
	_, hasStamp := statePath(box, "@x/lib#build")
	assert.False(t, hasStamp, "the outputs may not match the edited inputs")
}
