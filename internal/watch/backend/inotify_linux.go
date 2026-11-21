package backend

import (
	"errors"
	"sync"

	"github.com/fsnotify/fsnotify"
)

// inotify watches each directory with one inotify watch, never one per file.
type inotify struct {
	watcher *fsnotify.Watcher
	events  chan Event
	mutex   sync.Mutex
	dirs    map[string]bool
}

// New returns the Linux backend.
func New() (Backend, error) {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	backend := &inotify{watcher: watcher, events: make(chan Event, 4096), dirs: map[string]bool{}}
	go backend.forward()
	return backend, nil
}

func (backend *inotify) forward() {
	defer close(backend.events)
	for {
		select {
		case event, ok := <-backend.watcher.Events:
			if !ok {
				return
			}
			backend.events <- Event{Path: event.Name}
		case err, ok := <-backend.watcher.Errors:
			if !ok {
				return
			}
			if errors.Is(err, fsnotify.ErrEventOverflow) {
				backend.events <- Event{Overflow: true}
			}
		}
	}
}

func (backend *inotify) Add(dir string) error {
	backend.mutex.Lock()
	defer backend.mutex.Unlock()
	if backend.dirs[dir] {
		return nil
	}
	if err := backend.watcher.Add(dir); err != nil {
		return err
	}
	backend.dirs[dir] = true
	return nil
}

func (backend *inotify) Remove(dir string) error {
	backend.mutex.Lock()
	defer backend.mutex.Unlock()
	if !backend.dirs[dir] {
		return nil
	}
	delete(backend.dirs, dir)
	return backend.watcher.Remove(dir)
}

func (backend *inotify) Events() <-chan Event { return backend.events }

func (backend *inotify) Close() error { return backend.watcher.Close() }

func (backend *inotify) Watches() int {
	backend.mutex.Lock()
	defer backend.mutex.Unlock()
	return len(backend.dirs)
}
