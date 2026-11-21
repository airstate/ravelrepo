package workspace

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/social-square/ravel/internal/diag"
	"github.com/social-square/ravel/internal/fixture"
)

func sampleWorkspace(t *testing.T) string {
	return fixture.Write(t, fixture.Workspace{
		Globs: []string{"apps/*", "packages/*", "!packages/ignored"},
		Packages: []fixture.Package{
			{Name: "@x/persistence", Dir: "packages/persistence", Scripts: fixture.Script("build=tsc")},
			{Name: "@x/contracts", Dir: "packages/contracts"},
			{Name: "@x/core", Dir: "apps/core", Deps: []string{"@x/persistence", "left-pad"}, DevDeps: []string{"@x/contracts"}},
			{Name: "@x/app", Dir: "apps/app", DevDeps: []string{"@x/core"}},
			{Name: "@x/ravel", Dir: "packages/ravel", Internal: true},
			{Name: "@x/ignored", Dir: "packages/ignored"},
		},
	})
}

func TestLoadReadsPackagesSortedAndSkipsInternalAndExcluded(t *testing.T) {
	workspace, err := Load(sampleWorkspace(t))
	require.NoError(t, err)

	assert.Equal(t, []string{"@x/app", "@x/contracts", "@x/core", "@x/persistence"}, workspace.Names())
	core, ok := workspace.Package("@x/core")
	require.True(t, ok)
	assert.Equal(t, "apps/core", core.Dir)
	assert.Equal(t, []string{"@x/contracts", "@x/persistence"}, core.Deps, "external deps are dropped, dev deps count")
	persistence, _ := workspace.Package("@x/persistence")
	assert.Equal(t, "tsc", persistence.Scripts["build"])
}

func TestClosures(t *testing.T) {
	workspace, err := Load(sampleWorkspace(t))
	require.NoError(t, err)

	assert.Equal(t, []string{"@x/contracts", "@x/core", "@x/persistence"}, workspace.Dependencies("@x/app"))
	assert.Equal(t, []string{"@x/app", "@x/core"}, workspace.Dependents("@x/persistence"))
	assert.Empty(t, workspace.Dependents("@x/app"))
}

func TestDuplicateNamesAreAnError(t *testing.T) {
	root := fixture.Write(t, fixture.Workspace{Packages: []fixture.Package{
		{Name: "@x/a", Dir: "apps/a"},
		{Name: "@x/a", Dir: "packages/a"},
	}})
	_, err := Load(root)
	require.Error(t, err)
	assert.Equal(t, diag.CodeWorkspace, diag.As(err).Code)
}

func TestFindRootPicksTheNearestCheckout(t *testing.T) {
	outer := sampleWorkspace(t)
	inner := filepath.Join(outer, ".claude", "worktrees", "feature")
	fixture.WriteAt(t, inner, fixture.Workspace{Packages: []fixture.Package{{Name: "@x/core", Dir: "apps/core"}}})

	found, err := FindRoot(filepath.Join(inner, "apps", "core"))
	require.NoError(t, err)
	assert.Equal(t, inner, found)

	found, err = FindRoot(filepath.Join(outer, "apps", "core"))
	require.NoError(t, err)
	assert.Equal(t, outer, found)
}

func TestFindRootOutsideAnyCheckout(t *testing.T) {
	_, err := FindRoot(t.TempDir())
	require.Error(t, err)
	assert.Equal(t, diag.CodeConfigNotFound, diag.As(err).Code)
}

func TestFindRootNeedsBothFiles(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, ManifestFile), []byte("packages: []\n"), 0o644))
	_, err := FindRoot(root)
	assert.Error(t, err)
}
