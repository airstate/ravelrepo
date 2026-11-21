package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/social-square/ravel/internal/fixture"
)

// A package of 10,000 files in 100 directories, about the size of this
// repo's largest package. The targets are a no-op run under 300 ms and a
// touch-only change under 1 s (docs/up-to-date.md).
func benchWorkspace(b *testing.B) (string, func(...string) *exec.Cmd) {
	b.Helper()
	root, cache := b.TempDir(), b.TempDir()
	files := map[string]string{}
	for index := range 10000 {
		files[fmt.Sprintf("src/d%02d/f%04d.ts", index%100, index)] = fmt.Sprintf("export const value%d = %d\n", index, index)
	}
	fixture.WriteAt(b, root, fixture.Workspace{
		Config:   `{"tasks": {"build": {"outputs": ["dist/**"]}}}`,
		Files:    map[string]string{".gitignore": "dist/\n.ravel/\n"},
		Packages: []fixture.Package{{Name: "@x/big", Dir: "packages/big", Scripts: map[string]string{"build": "mkdir -p dist && touch dist/out"}, Files: files}},
	})
	run := func(args ...string) *exec.Cmd {
		command := exec.Command(binary, args...)
		command.Dir = root
		command.Env = append(os.Environ(), "RAVEL_CACHE_DIR="+cache, "RAVEL_OUTPUT=json")
		return command
	}
	if output, err := run("run", "build").CombinedOutput(); err != nil {
		b.Fatalf("first build: %v\n%s", err, output)
	}
	return root, run
}

func BenchmarkNoOpRun(b *testing.B) {
	_, run := benchWorkspace(b)
	for b.Loop() {
		if err := run("run", "build").Run(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkTouchOnlyRun(b *testing.B) {
	root, run := benchWorkspace(b)
	touched := filepath.Join(root, "packages/big/src/d07/f0007.ts")
	for b.Loop() {
		b.StopTimer()
		now := time.Now()
		_ = os.Chtimes(touched, now, now)
		b.StartTimer()
		if err := run("run", "build").Run(); err != nil {
			b.Fatal(err)
		}
	}
}
