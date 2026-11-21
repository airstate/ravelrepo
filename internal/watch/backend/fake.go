package backend

import "sync"

// Fake is a Backend for tests: Emit sends events by hand.
type Fake struct {
	mutex  sync.Mutex
	dirs   map[string]bool
	events chan Event
}

// NewFake returns an empty fake backend.
func NewFake() *Fake {
	return &Fake{dirs: map[string]bool{}, events: make(chan Event, 1024)}
}

func (fake *Fake) Add(dir string) error {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	fake.dirs[dir] = true
	return nil
}

func (fake *Fake) Remove(dir string) error {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	delete(fake.dirs, dir)
	return nil
}

func (fake *Fake) Events() <-chan Event { return fake.events }

func (fake *Fake) Close() error { return nil }

// Watching reports whether a directory is watched.
func (fake *Fake) Watching(dir string) bool {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	return fake.dirs[dir]
}

// Watches is the number of watched directories.
func (fake *Fake) Watches() int {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	return len(fake.dirs)
}

// Emit delivers an event as if the OS had sent it.
func (fake *Fake) Emit(event Event) { fake.events <- event }
