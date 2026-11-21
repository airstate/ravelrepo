package watch

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jonboulle/clockwork"

	"github.com/social-square/ravel/internal/config"
	"github.com/social-square/ravel/internal/fixture"
	"github.com/social-square/ravel/internal/output"
	"github.com/social-square/ravel/internal/state"
	"github.com/social-square/ravel/internal/watch/backend"
)

type lockedBuffer struct {
	mutex sync.Mutex
	buf   bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	return b.buf.Write(p)
}

// A reload while a server prints must not race on the output reporter
// (the race detector fails this test when it does).
func TestAReloadWhileAServerPrintsIsRaceFree(t *testing.T) {
	root := t.TempDir()
	fake := backend.NewFake()
	cfg := `{"tasks": {"dev": {"persistent": true, "stopGraceMs": 200}}}`
	fixture.WriteAt(t, root, fixture.Workspace{Config: cfg, Files: map[string]string{".gitignore": ".ravel/\n"}, Packages: []fixture.Package{
		{Name: "@x/app", Dir: "apps/app", Scripts: map[string]string{"dev": "trap 'exit 0' INT TERM; while true; do echo tick; sleep 0.001; done"}},
	}})
	out := &lockedBuffer{}
	engine := &Engine{
		Root: root, Tasks: []string{"dev"},
		Store: state.Open(root), Printer: &output.Printer{Out: out, Err: out, Mode: output.ModeHuman, Now: time.Now},
		Environ: os.Environ(), Backend: fake, Clock: clockwork.NewRealClock(), Debounce: 5 * time.Millisecond,
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- engine.Run(ctx) }()
	time.Sleep(500 * time.Millisecond)
	for range 20 {
		fake.Emit(backend.Event{Path: filepath.Join(root, config.FileName)})
		time.Sleep(30 * time.Millisecond)
	}
	cancel()
	<-done
}
