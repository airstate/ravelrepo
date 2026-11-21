package runner

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/social-square/ravel/internal/cache"
	"github.com/social-square/ravel/internal/config"
	"github.com/social-square/ravel/internal/graph"
	"github.com/social-square/ravel/internal/groups"
	"github.com/social-square/ravel/internal/lock"
	"github.com/social-square/ravel/internal/supervisor"
)

// taskLog collects a task's output for its log file and the cache entry.
type taskLog struct {
	mutex  sync.Mutex
	buffer bytes.Buffer
}

func (log *taskLog) add(stream supervisor.Stream, line string) {
	log.mutex.Lock()
	defer log.mutex.Unlock()
	if stream == supervisor.Stderr {
		log.buffer.WriteString("! ")
	} else {
		log.buffer.WriteString("  ")
	}
	log.buffer.WriteString(line)
	log.buffer.WriteByte('\n')
}

func (log *taskLog) bytes() []byte {
	log.mutex.Lock()
	defer log.mutex.Unlock()
	return bytes.Clone(log.buffer.Bytes())
}

// execute runs a non-persistent task. prep is nil for a cache: false task.
func (engine *Engine) execute(ctx context.Context, node *graph.Node, prep *prepared, hash string, depHashes map[string]string, markerNs int64, started time.Time, cause string) Result {
	if prep != nil {
		if err := engine.claimOutputs(node, prep, hash); err != nil {
			return engine.finish(node, started, Result{Outcome: OutcomeFailed}, err)
		}
	}
	engine.Reporter.TaskStarted(node.ID, cause)
	log := &taskLog{}
	process, err := engine.spawn(node, log)
	if err != nil {
		return engine.finish(node, started, Result{Outcome: OutcomeFailed}, err)
	}
	cancelled := false
	select {
	case <-process.Done():
	case <-ctx.Done():
		process.Stop(time.Duration(config.DefaultStopGraceMs) * time.Millisecond)
		cancelled = true
	}
	engine.forget(node.ID)
	logPath := engine.Store.LogPath(node.ID)
	_ = lock.WriteFile(logPath, log.bytes())
	result := Result{Outcome: OutcomeRan, Hash: hash, Cause: cause, ExitCode: process.ExitCode(), Log: logPath}
	switch {
	case cancelled:
		result.Outcome, result.Cause = OutcomeCancelled, "the run was stopped"
		return engine.finish(node, started, result, nil)
	case process.Err() != nil:
		return engine.finish(node, started, result, process.Err())
	case process.ExitCode() != 0:
		result.Outcome = OutcomeFailed
		result.Cause = fmt.Sprintf("exited with code %d", process.ExitCode())
		return engine.finish(node, started, result, nil)
	case prep == nil:
		return engine.finish(node, started, result, nil)
	}
	return engine.finish(node, started, result, engine.settle(node, prep, hash, depHashes, markerNs, log.bytes(), &result))
}

// settle records a successful run: a stamp, and a cache entry. If an input
// changed while the task ran, neither is written, so the next run repeats
// the task instead of trusting outputs that may not match the inputs.
func (engine *Engine) settle(node *graph.Node, prep *prepared, hash string, depHashes map[string]string, markerNs int64, logText []byte, result *Result) error {
	changed, err := engine.changedDuringRun(node, prep, markerNs)
	if err != nil {
		return err
	}
	if changed {
		result.Cause += " (an input changed while it ran, so it will run again next time)"
		return nil
	}
	if err := engine.writeStamp(node, prep, hash, depHashes, markerNs, "ran"); err != nil {
		return err
	}
	if engine.Cache == nil || engine.Options.NoCache || node.Def.CacheModeOrDefault() != config.CacheShared {
		return nil
	}
	files, err := cache.MatchOutputs(engine.packageDir(node), node.Def.Outputs)
	if err != nil {
		return err
	}
	meta := cache.Meta{Task: node.ID, BuiltIn: engine.Options.Label}
	return engine.Cache.Store(cache.Key(hash), meta, engine.packageDir(node), files, logText)
}

// spawn starts the node's script and registers its process group, unless
// ravel is already stopping.
func (engine *Engine) spawn(node *graph.Node, log *taskLog) (*supervisor.Process, error) {
	engine.processesMutex.Lock()
	defer engine.processesMutex.Unlock()
	if engine.stopping {
		return nil, fmt.Errorf("ravel is stopping")
	}
	process, err := supervisor.Start(supervisor.Spec{
		Script: node.Script,
		Dir:    engine.packageDir(node),
		Env:    engine.taskEnv(node),
		OnLine: func(stream supervisor.Stream, line string) {
			log.add(stream, line)
			engine.Reporter.TaskLine(node.ID, stream, line)
		},
	})
	if err != nil {
		return nil, err
	}
	engine.processes[node.ID] = process
	groups.Track(engine.Store.GroupsDir(), node.ID, process.Pgid, process.Done())
	return process, nil
}

func (engine *Engine) forget(id string) {
	engine.processesMutex.Lock()
	defer engine.processesMutex.Unlock()
	delete(engine.processes, id)
}

// replay prints a restored task's log, as if it had run.
func (engine *Engine) replay(node *graph.Node, logText []byte) {
	for _, line := range strings.Split(strings.TrimSuffix(string(logText), "\n"), "\n") {
		if line == "" {
			continue
		}
		stream := supervisor.Stdout
		if strings.HasPrefix(line, "! ") {
			stream = supervisor.Stderr
		}
		engine.Reporter.TaskLine(node.ID, stream, strings.TrimPrefix(strings.TrimPrefix(line, "! "), "  "))
	}
}

// taskEnv is ravel's environment with the package's and the root's
// node_modules/.bin first on PATH, as pnpm run would set it.
func (engine *Engine) taskEnv(node *graph.Node) []string {
	return TaskEnv(engine.Root, node.Package.Dir, engine.Environ, engine.Options.ForceColor)
}

// TaskEnv builds a task's environment from ravel's.
func TaskEnv(root, packageDir string, environ []string, forceColor bool) []string {
	binDirs := filepath.Join(root, filepath.FromSlash(packageDir), "node_modules", ".bin") + string(os.PathListSeparator) +
		filepath.Join(root, "node_modules", ".bin")
	env := make([]string, 0, len(environ)+2)
	pathSet := false
	for _, entry := range environ {
		if value, ok := strings.CutPrefix(entry, "PATH="); ok {
			entry = "PATH=" + binDirs + string(os.PathListSeparator) + value
			pathSet = true
		}
		env = append(env, entry)
	}
	if !pathSet {
		env = append(env, "PATH="+binDirs)
	}
	if forceColor {
		env = append(env, "FORCE_COLOR=1")
	}
	return env
}
