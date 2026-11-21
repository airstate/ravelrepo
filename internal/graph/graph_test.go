package graph

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/social-square/ravel/internal/config"
	"github.com/social-square/ravel/internal/diag"
	"github.com/social-square/ravel/internal/fixture"
	"github.com/social-square/ravel/internal/workspace"
)

const sampleConfig = `{"tasks": {
	"build": {"dependsOn": ["^build"], "outputs": ["dist/**"]},
	"build:no-check": {"dependsOn": ["^build:no-check"], "outputs": ["dist/**"]},
	"test": {"cache": false},
	"@x/core#test": {"cache": false, "dependsOn": ["@x/persistence#build"]},
	"dev": {"persistent": true, "dependsOn": ["build:no-check"]},
	"@x/core#dev": {"persistent": true, "dependsOn": ["build:no-check"], "restart": "swap"}
}}`

// persistence <- bridge (no scripts) <- core
func load(t *testing.T, configText string) (*workspace.Workspace, *config.Config) {
	root := fixture.Write(t, fixture.Workspace{
		Config: configText,
		Packages: []fixture.Package{
			{Name: "@x/persistence", Dir: "packages/persistence", Scripts: fixture.Script("build=tsc", "build:no-check=tsc --noCheck")},
			{Name: "@x/bridge", Dir: "packages/bridge", Deps: []string{"@x/persistence"}},
			{Name: "@x/core", Dir: "apps/core", Deps: []string{"@x/bridge"},
				Scripts: fixture.Script("build=tsc", "build:no-check=tsc --noCheck", "test=vitest", "dev=node dist/cli.mjs")},
		},
	})
	ws, err := workspace.Load(root)
	require.NoError(t, err)
	cfg, err := config.Parse("ravel.json", []byte(configText))
	require.NoError(t, err)
	require.NoError(t, config.Validate(cfg))
	return ws, cfg
}

func TestCaretDependencyFlowsThroughANoOpNode(t *testing.T) {
	ws, cfg := load(t, sampleConfig)
	built, err := Build(ws, cfg, []string{"build"}, []string{"@x/core"}, false)
	require.NoError(t, err)

	assert.Equal(t, []string{"@x/core#build"}, built.Roots)
	assert.Equal(t, []string{"@x/bridge#build"}, built.Nodes["@x/core#build"].Deps)
	bridge := built.Nodes["@x/bridge#build"]
	assert.True(t, bridge.NoOp(), "bridge has no build script")
	assert.Equal(t, []string{"@x/persistence#build"}, bridge.Deps, "the no-op node still expands")
	assert.Equal(t, []string{"@x/persistence#build", "@x/bridge#build", "@x/core#build"}, built.Order)
}

func TestPackageScopedDefinitionReplacesTheGenericOne(t *testing.T) {
	ws, cfg := load(t, sampleConfig)
	built, err := Build(ws, cfg, []string{"test", "dev"}, []string{"@x/core"}, false)
	require.NoError(t, err)

	coreTest := built.Nodes["@x/core#test"]
	assert.Equal(t, "@x/core#test", coreTest.DefKey)
	assert.Equal(t, []string{"@x/persistence#build"}, coreTest.Deps)
	assert.Equal(t, config.RestartSwap, built.Nodes["@x/core#dev"].Def.Restart)
	assert.Equal(t, []string{"@x/core#build:no-check"}, built.Nodes["@x/core#dev"].Deps)
}

func TestRootsWithoutAScriptAreLeftOutUnlessKept(t *testing.T) {
	ws, cfg := load(t, sampleConfig)
	all := []string{"@x/bridge", "@x/core", "@x/persistence"}

	built, err := Build(ws, cfg, []string{"test"}, all, false)
	require.NoError(t, err)
	assert.Equal(t, []string{"@x/core#test"}, built.Roots)

	kept, err := Build(ws, cfg, []string{"test"}, all, true)
	require.NoError(t, err)
	assert.Equal(t, []string{"@x/bridge#test", "@x/core#test", "@x/persistence#test"}, kept.Roots)
}

func TestOrderPutsDependenciesFirst(t *testing.T) {
	ws, cfg := load(t, sampleConfig)
	built, err := Build(ws, cfg, []string{"dev"}, []string{"@x/core", "@x/persistence"}, false)
	require.NoError(t, err)

	position := func(id string) int { return slices.Index(built.Order, id) }
	for _, node := range built.Nodes {
		for _, dep := range node.Deps {
			assert.Less(t, position(dep), position(node.ID), "%s before %s", dep, node.ID)
		}
	}
}

func TestUnknownTaskSuggests(t *testing.T) {
	ws, cfg := load(t, sampleConfig)
	_, err := Build(ws, cfg, []string{"biuld"}, []string{"@x/core"}, false)
	require.Error(t, err)

	failure := diag.As(err)
	assert.Equal(t, diag.CodeTaskNotFound, failure.Code)
	assert.Equal(t, `did you mean "build"?`, failure.Suggestion)
}

func TestCycleIsReportedWithItsPath(t *testing.T) {
	ws, cfg := load(t, `{"tasks": {"a": {"dependsOn": ["b"]}, "b": {"dependsOn": ["a"]}}}`)
	_, err := Build(ws, cfg, []string{"a"}, []string{"@x/core"}, true)
	require.Error(t, err)

	failure := diag.As(err)
	assert.Equal(t, diag.CodeTaskCycle, failure.Code)
	assert.Contains(t, failure.Message, "@x/core#a")
	assert.Contains(t, failure.Message, "@x/core#b")
}

func TestNonPersistentTaskMayNotWaitForAPersistentOne(t *testing.T) {
	ws, cfg := load(t, `{"tasks": {"dev": {"persistent": true}, "e2e": {"dependsOn": ["dev"]}}}`)
	_, err := Build(ws, cfg, []string{"e2e"}, []string{"@x/core"}, true)
	require.Error(t, err)
	assert.Equal(t, diag.CodeConfigInvalid, diag.As(err).Code)
}

func TestUnknownPackageInDependsOn(t *testing.T) {
	ws, cfg := load(t, `{"tasks": {"test": {"dependsOn": ["@x/persistance#build"]}, "build": {}}}`)
	_, err := Build(ws, cfg, []string{"test"}, []string{"@x/core"}, false)
	require.Error(t, err)
	assert.Equal(t, `did you mean "@x/persistence"?`, diag.As(err).Suggestion)
}

func TestClosureDependentsAndSubgraph(t *testing.T) {
	ws, cfg := load(t, sampleConfig)
	built, err := Build(ws, cfg, []string{"dev"}, []string{"@x/core"}, false)
	require.NoError(t, err)

	closure := built.Closure([]string{"@x/core#dev"})
	assert.True(t, closure["@x/persistence#build:no-check"])
	assert.Equal(t, map[string]bool{"@x/bridge#build:no-check": true, "@x/core#build:no-check": true, "@x/core#dev": true},
		built.Dependents(map[string]bool{"@x/persistence#build:no-check": true}))

	sub := built.Subgraph(map[string]bool{"@x/core#build:no-check": true, "@x/bridge#build:no-check": true})
	assert.Equal(t, []string{"@x/bridge#build:no-check", "@x/core#build:no-check"}, sub.Order)
	assert.Empty(t, sub.Nodes["@x/bridge#build:no-check"].Deps, "the edge to a dropped node is removed")
	assert.NotEmpty(t, built.Nodes["@x/bridge#build:no-check"].Deps, "the original graph is untouched")
}

func TestNestedOutputRootsInOnePackageAreRefused(t *testing.T) {
	ws, cfg := load(t, `{"tasks": {
		"build": {"outputs": ["dist/**"]},
		"build:no-check": {"outputs": ["dist/types/**"]}
	}}`)
	_, err := Build(ws, cfg, []string{"build", "build:no-check"}, []string{"@x/core"}, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "nest")

	ws, cfg = load(t, `{"tasks": {
		"build": {"outputs": ["tmp/a/**"]},
		"build:no-check": {"outputs": ["tmp/b/**"]}
	}}`)
	_, err = Build(ws, cfg, []string{"build", "build:no-check"}, []string{"@x/core"}, false)
	assert.NoError(t, err, "sibling roots under one directory are apart")
}

func TestAScopedKeyForAPackageThatDoesNotExistIsRefused(t *testing.T) {
	ws, cfg := load(t, `{"tasks": {"build": {}, "@x/cor#build": {"outputs": ["dist/**"]}}}`)
	_, err := Build(ws, cfg, []string{"build"}, []string{"@x/core"}, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `"@x/cor"`)
	assert.Contains(t, err.Error(), "@x/core")
}

func TestATaskDefinedForOnePackageOnlyRunsThere(t *testing.T) {
	ws, cfg := load(t, `{"tasks": {"@x/core#seed": {}}}`)
	built, err := Build(ws, cfg, []string{"seed"}, ws.Names(), true)
	require.NoError(t, err)
	assert.Equal(t, []string{"@x/core#seed"}, built.Roots)
}
