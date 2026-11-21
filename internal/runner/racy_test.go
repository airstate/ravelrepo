package runner

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/social-square/ravel/internal/config"
	"github.com/social-square/ravel/internal/fixture"
	"github.com/social-square/ravel/internal/graph"
	"github.com/social-square/ravel/internal/hashing"
	"github.com/social-square/ravel/internal/inputs"
	"github.com/social-square/ravel/internal/workspace"
)

// An input stamped in the marker's own tick may or may not have changed
// during the run; its content decides, not its time.
func TestAnInputInTheMarkersTickIsJudgedByContent(t *testing.T) {
	root := fixture.Write(t, fixture.Workspace{Packages: []fixture.Package{{Name: "@x/lib", Dir: "packages/lib", Files: map[string]string{"src/a.txt": "aaaa"}}}})
	path := filepath.Join(root, "packages/lib/src/a.txt")
	engine := &Engine{Root: root, Config: &config.Config{}}
	node := &graph.Node{ID: "@x/lib#build", Package: &workspace.Package{Name: "@x/lib", Dir: "packages/lib"}}

	listing, err := inputs.Walk(root, "packages/lib")
	require.NoError(t, err)
	selection, err := inputs.Select(root, "packages/lib", listing, []string{"$DEFAULT$"}, nil)
	require.NoError(t, err)
	hashed, err := hashing.HashFiles(selection.Files, hashing.NewMemo())
	require.NoError(t, err)
	prep := &prepared{selection: selection, pathsDigest: pathsDigest(selection), digests: map[string]string{}}
	for _, file := range hashed.Files {
		prep.digests[file.Rel] = file.Digest
	}
	inTick := func(content string) int64 {
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
		stat, err := inputs.StatPath(path, false)
		require.NoError(t, err)
		marker := time.Unix(0, stat.ChangedNs())
		require.NoError(t, os.Chtimes(path, marker, marker))
		stat, err = inputs.StatPath(path, false)
		require.NoError(t, err)
		return stat.ChangedNs() // the marker shares the file's tick
	}

	marker := inTick("aaaa")
	changed, err := engine.changedDuringRun(node, prep, marker)
	require.NoError(t, err)
	assert.False(t, changed, "same tick, same content: the stamp is good")

	marker = inTick("bbbb")
	changed, err = engine.changedDuringRun(node, prep, marker)
	require.NoError(t, err)
	assert.True(t, changed, "same tick, new content: no stamp")

	changed, err = engine.changedDuringRun(node, prep, marker-1)
	require.NoError(t, err)
	assert.True(t, changed, "after the marker's tick: changed")
}
