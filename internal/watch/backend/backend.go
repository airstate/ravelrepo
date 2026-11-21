// Package backend turns OS file-change notifications into "this path
// changed" events. Events carry no reliable kind: on a Docker Desktop bind
// mount an atomic save arrives as delete+create, a new directory's create
// lacks the directory bit, and CLOSE_WRITE never comes. Callers lstat the
// path for facts.
package backend

// Event is one changed path, or an overflow: events were lost, so every
// watched path must be treated as changed.
type Event struct {
	Path     string
	Overflow bool
}

// Backend watches directories.
type Backend interface {
	// Add watches one directory (not recursively). Adding twice is fine.
	Add(dir string) error
	// Remove stops watching a directory.
	Remove(dir string) error
	// Events delivers changes until Close.
	Events() <-chan Event
	// Close releases every watch.
	Close() error
}

// Count is implemented by backends that can report their number of OS
// watches (for rav status).
type Count interface {
	Watches() int
}
