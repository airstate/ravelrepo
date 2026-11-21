package hashing

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/social-square/ravel/internal/config"
	"github.com/social-square/ravel/internal/fixture"
	"github.com/social-square/ravel/internal/inputs"
)

func selection(t *testing.T, root string) []inputs.File {
	t.Helper()
	listing, err := inputs.Walk(root, "pkg")
	require.NoError(t, err)
	selected, err := inputs.Select(root, "pkg", listing, []string{inputs.DefaultInput}, nil)
	require.NoError(t, err)
	return selected.Files
}

func farFuture() int64 { return time.Now().Add(time.Hour).UnixNano() }

func TestMemoSkipsUnchangedFilesAndRereadsChangedOnes(t *testing.T) {
	root := t.TempDir()
	fixture.File(t, root, "pkg/a.ts", "a")
	fixture.File(t, root, "pkg/b.ts", "b")
	memo := NewMemo()

	first, err := HashFiles(selection(t, root), memo)
	require.NoError(t, err)
	assert.EqualValues(t, 2, first.Reads)
	memo.WrittenAtNs = farFuture() // as if written well after both files

	second, err := HashFiles(selection(t, root), memo)
	require.NoError(t, err)
	assert.EqualValues(t, 0, second.Reads, "unchanged files are not read again")
	assert.Equal(t, first.Files, second.Files)

	fixture.File(t, root, "pkg/a.ts", "a changed")
	third, err := HashFiles(selection(t, root), memo)
	require.NoError(t, err)
	assert.EqualValues(t, 1, third.Reads)
	assert.NotEqual(t, first.Files[0].Digest, third.Files[0].Digest)
}

func TestRacyEntryIsReread(t *testing.T) {
	root := t.TempDir()
	fixture.File(t, root, "pkg/a.ts", "a")
	memo := NewMemo()
	_, err := HashFiles(selection(t, root), memo)
	require.NoError(t, err)
	stat, err := inputs.StatPath(filepath.Join(root, "pkg", "a.ts"), false)
	require.NoError(t, err)
	memo.WrittenAtNs = stat.MtimeNs // the memo was written in the same tick as the edit

	again, err := HashFiles(selection(t, root), memo)
	require.NoError(t, err)
	assert.EqualValues(t, 1, again.Reads, "a file not older than the memo is always reread")
}

func TestOldMtimeOnNewContentIsCaughtThroughCtime(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "pkg", "a.ts")
	fixture.File(t, root, "pkg/a.ts", "aaaa")
	memo := NewMemo()
	first, err := HashFiles(selection(t, root), memo)
	require.NoError(t, err)
	memo.WrittenAtNs = farFuture()
	before, err := inputs.StatPath(path, false)
	require.NoError(t, err)

	fixture.AfterClockTick(t, root, before.CtimeNs)
	require.NoError(t, os.WriteFile(path, []byte("bbbb"), 0o644)) // same size
	past := time.Unix(0, before.MtimeNs)
	require.NoError(t, os.Chtimes(path, past, past)) // restore the old mtime, as tar -x does

	again, err := HashFiles(selection(t, root), memo)
	require.NoError(t, err)
	assert.EqualValues(t, 1, again.Reads, "ctime moved, so the file is reread")
	assert.NotEqual(t, first.Files[0].Digest, again.Files[0].Digest)
}

func TestMemoRoundTripsAndRejectsOtherVersions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "memo.bin")
	memo := NewMemo()
	memo.Remember("a.ts", inputs.Stat{Size: 1, MtimeNs: 2, CtimeNs: 3, Inode: 4}, String("x"))
	require.NoError(t, memo.Save(path, 99))

	loaded := LoadMemo(path)
	assert.EqualValues(t, 99, loaded.WrittenAtNs)
	assert.Equal(t, memo.Entries, loaded.Entries)

	require.NoError(t, os.WriteFile(path, []byte("garbage"), 0o644))
	assert.Empty(t, LoadMemo(path).Entries)
}

func TestSymlinkOutsideIsHashedByTarget(t *testing.T) {
	digests, err := HashFiles([]inputs.File{{Rel: "l", LinkTarget: "/elsewhere/a"}, {Rel: "m", LinkTarget: "/elsewhere/b"}}, NewMemo())
	require.NoError(t, err)
	assert.NotEqual(t, digests.Files[0].Digest, digests.Files[1].Digest)
	assert.Zero(t, digests.Reads)
}

func TestTaskHashIgnoresWatchOnlyKeys(t *testing.T) {
	grace := 5
	rerun := false
	base := TaskInput{Task: "@x/core#dev", Script: "node .", Definition: config.Task{Persistent: true}}
	tuned := base
	tuned.Definition = config.Task{Persistent: true, Restart: config.RestartSwap, StopGraceMs: &grace, RerunDependencies: &rerun}

	baseHash, err := TaskHash(base)
	require.NoError(t, err)
	tunedHash, err := TaskHash(tuned)
	require.NoError(t, err)
	assert.Equal(t, baseHash, tunedHash)
}

func TestTaskHashChangesWithEveryInput(t *testing.T) {
	base := TaskInput{
		Task: "@x/core#build", Script: "tsc",
		Files:        []FileDigest{{Rel: "a.ts", Digest: "1"}},
		Env:          map[string]string{"A": "=1"},
		Fingerprints: map[string]string{"go version": "x"},
		Workspace:    "w",
		Dependencies: map[string]string{"@x/p#build": "d"},
	}
	baseHash, err := TaskHash(base)
	require.NoError(t, err)
	variants := map[string]func(*TaskInput){
		"script":      func(input *TaskInput) { input.Script = "tsc -b" },
		"file":        func(input *TaskInput) { input.Files = []FileDigest{{Rel: "a.ts", Digest: "2"}} },
		"file added":  func(input *TaskInput) { input.Files = append(input.Files, FileDigest{Rel: "b.ts", Digest: "1"}) },
		"env":         func(input *TaskInput) { input.Env = map[string]string{"A": "=2"} },
		"fingerprint": func(input *TaskInput) { input.Fingerprints = map[string]string{"go version": "y"} },
		"workspace":   func(input *TaskInput) { input.Workspace = "v" },
		"dependency":  func(input *TaskInput) { input.Dependencies = map[string]string{"@x/p#build": "e"} },
		"outputs":     func(input *TaskInput) { input.Definition.Outputs = []string{"dist/**"} },
	}
	for name, change := range variants {
		variant := base
		change(&variant)
		hash, err := TaskHash(variant)
		require.NoError(t, err)
		assert.NotEqual(t, baseHash, hash, name)
	}
}

func TestEnvValues(t *testing.T) {
	environ := []string{"NEXT_PUBLIC_A=1", "NEXT_PUBLIC_B=", "OTHER=x", "EMPTY="}
	values := EnvValues([]string{"NEXT_PUBLIC_*", "MISSING", "EMPTY"}, environ)

	assert.Equal(t, map[string]string{"NEXT_PUBLIC_A": "=1", "NEXT_PUBLIC_B": "=", "MISSING": "", "EMPTY": "="}, values)
}

func TestFingerprintsRunOnce(t *testing.T) {
	counter := filepath.Join(t.TempDir(), "count")
	fingerprints := &Fingerprints{Dir: t.TempDir()}
	command := "echo x >> " + counter + "; echo v1"

	first := fingerprints.Of([]string{command})
	second := fingerprints.Of([]string{command})
	assert.Equal(t, first, second)
	content, err := os.ReadFile(counter)
	require.NoError(t, err)
	assert.Equal(t, "x\n", string(content))
}

func TestWorkspaceDigestSeesOverridesAndLockfile(t *testing.T) {
	root := t.TempDir()
	fixture.File(t, root, "pnpm-workspace.yaml", "packages: ['apps/*']\n")
	fixture.File(t, root, "pnpm-lock.yaml", "lockfileVersion: '9.0'\n")
	base, err := WorkspaceDigest(root)
	require.NoError(t, err)

	fixture.File(t, root, "pnpm-workspace.yaml", "packages: ['apps/*']\noverrides:\n  react: 19.0.0\n")
	withOverride, err := WorkspaceDigest(root)
	require.NoError(t, err)
	assert.NotEqual(t, base, withOverride)

	fixture.File(t, root, "pnpm-lock.yaml", "lockfileVersion: '9.0'\nimporters: {}\n")
	withLock, err := WorkspaceDigest(root)
	require.NoError(t, err)
	assert.NotEqual(t, withOverride, withLock)
}

// An entry that was racy when saved stays untrusted until it is read again,
// even after a later save moves the memo's write time past it.
func TestARacyEntryIsDroppedRatherThanTrustedByALaterSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "memo.bin")
	memo := NewMemo()
	memo.WrittenAtNs = 100
	memo.Entries["racy.ts"] = MemoEntry{Size: 1, MtimeNs: 100, CtimeNs: 100, Digest: String("old")}
	memo.Entries["settled.ts"] = MemoEntry{Size: 1, MtimeNs: 50, CtimeNs: 50, Digest: String("ok")}
	memo.Remember("fresh.ts", inputs.Stat{Size: 1, MtimeNs: 150, CtimeNs: 150}, String("new"))
	require.NoError(t, memo.Save(path, 200))

	loaded := LoadMemo(path)
	assert.NotContains(t, loaded.Entries, "racy.ts", "never re-read since it was racy")
	assert.Contains(t, loaded.Entries, "settled.ts")
	assert.Contains(t, loaded.Entries, "fresh.ts", "hashed in this run")
}
