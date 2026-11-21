package backend

import (
	"path/filepath"
	"strings"
	"sync"

	"github.com/fsnotify/fsevents"
)

// fseventsBackend runs one recursive FSEvents stream per watched root and
// filters events in Go to the added directories. kqueue is not used: it
// needs one open descriptor per watched file.
type fseventsBackend struct {
	mutex   sync.Mutex
	dirs    map[string]bool // resolved paths, as FSEvents reports them
	streams map[string]*fsevents.EventStream
	events  chan Event
}

// New returns the macOS backend.
func New() (Backend, error) {
	return &fseventsBackend{dirs: map[string]bool{}, streams: map[string]*fsevents.EventStream{}, events: make(chan Event, 4096)}, nil
}

// Add watches dir. The first directory not under an existing stream's root
// starts a new recursive stream there.
func (backend *fseventsBackend) Add(dir string) error {
	resolved, err := filepath.EvalSymlinks(dir) // /var is /private/var in FSEvents paths
	if err != nil {
		return err
	}
	backend.mutex.Lock()
	defer backend.mutex.Unlock()
	backend.dirs[resolved] = true
	for root := range backend.streams {
		if resolved == root || strings.HasPrefix(resolved, root+"/") {
			return nil
		}
	}
	stream := &fsevents.EventStream{
		Paths:   []string{resolved},
		Latency: 0,
		Flags:   fsevents.FileEvents | fsevents.NoDefer, // Resume unset: events since now only
	}
	if err := stream.Start(); err != nil {
		return err
	}
	backend.streams[resolved] = stream
	go backend.forward(stream)
	return nil
}

func (backend *fseventsBackend) forward(stream *fsevents.EventStream) {
	for batch := range stream.Events {
		for _, event := range batch {
			path := event.Path
			if !strings.HasPrefix(path, "/") {
				path = "/" + path
			}
			if event.Flags&(fsevents.MustScanSubDirs|fsevents.KernelDropped|fsevents.UserDropped) != 0 {
				backend.events <- Event{Overflow: true}
				continue
			}
			if backend.watched(path) {
				backend.events <- Event{Path: path}
			}
		}
	}
}

// watched reports whether a path is a watched directory or directly inside
// one, matching inotify's per-directory semantics.
func (backend *fseventsBackend) watched(path string) bool {
	backend.mutex.Lock()
	defer backend.mutex.Unlock()
	return backend.dirs[path] || backend.dirs[filepath.Dir(path)]
}

func (backend *fseventsBackend) Remove(dir string) error {
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		resolved = dir
	}
	backend.mutex.Lock()
	defer backend.mutex.Unlock()
	delete(backend.dirs, resolved)
	return nil
}

func (backend *fseventsBackend) Events() <-chan Event { return backend.events }

func (backend *fseventsBackend) Close() error {
	backend.mutex.Lock()
	defer backend.mutex.Unlock()
	for _, stream := range backend.streams {
		stream.Stop()
	}
	backend.streams = map[string]*fsevents.EventStream{}
	return nil
}

func (backend *fseventsBackend) Watches() int {
	backend.mutex.Lock()
	defer backend.mutex.Unlock()
	return len(backend.dirs)
}
