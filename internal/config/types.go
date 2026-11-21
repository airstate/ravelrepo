// Package config loads and validates ravel.json.
package config

import (
	"encoding/json"
	"fmt"
)

// FileName is the config file at the workspace root.
const FileName = "ravel.json"

// Config is the whole of ravel.json.
type Config struct {
	Schema string          `json:"$schema,omitempty" jsonschema:"description=Path to ravel.schema.json for editor support"`
	Tasks  map[string]Task `json:"tasks" jsonschema:"description=Task definitions. A key is a task name (applies to every package with that script) or pkg#task (replaces the generic task for one package)"`
	Cache  CacheSettings   `json:"cache,omitzero"`
	Watch  WatchSettings   `json:"watch,omitzero"`
	// TrustModificationTimes false makes every decision by content alone.
	TrustModificationTimes *bool `json:"trustModificationTimes,omitempty" jsonschema:"description=true (default): skip a task when no input is newer than its stamp\\, and reuse a file's hash while its size\\, times and inode are unchanged. false: hash every input's content on every run (slower; never depends on file times)"`

	// Path is where the config was read from; not part of the file.
	Path string `json:"-"`
	// lines maps a dotted key path ("tasks.build.outputs") to its line.
	lines map[string]int
}

// Line returns the line of a dotted key path, or 0 when unknown.
func (config *Config) Line(keyPath string) int {
	return config.lines[keyPath]
}

// CacheSettings configures the shared output cache.
type CacheSettings struct {
	Dir       string `json:"dir,omitempty" jsonschema:"description=Shared cache directory; relative to the main checkout. Default: <main checkout>/.ravel-cache"`
	MaxSizeMB *int   `json:"maxSizeMB,omitempty" jsonschema:"minimum=1,description=Eviction limit in MB. Default: 10240"`
}

// WatchSettings configures rav watch.
type WatchSettings struct {
	DebounceMs *int `json:"debounceMs,omitempty" jsonschema:"minimum=0,description=Quiet time after the last event of a burst before a cycle starts. Default: 200"`
}

// Task is one task definition.
type Task struct {
	DependsOn         []string    `json:"dependsOn,omitempty" jsonschema:"description=^task (same task in workspace dependencies)\\, task (same package) or pkg#task"`
	Inputs            []string    `json:"inputs,omitempty" jsonschema:"description=Globs relative to the package. $DEFAULT$ is every non-ignored file. ! excludes. Default: [\"$DEFAULT$\"]"`
	Outputs           []string    `json:"outputs,omitempty" jsonschema:"description=Globs relative to the package; each must start with a literal path segment (its output root)"`
	Env               []string    `json:"env,omitempty" jsonschema:"description=Env var names hashed into the task; * wildcards allowed"`
	Fingerprint       []string    `json:"fingerprint,omitempty" jsonschema:"description=Commands whose stdout is hashed into the task (e.g. go version)"`
	Cache             *CacheMode  `json:"cache,omitempty" jsonschema:"description=true (default): skip when up to date and use the shared cache; \"local\": no shared cache; false: always run"`
	Persistent        bool        `json:"persistent,omitempty" jsonschema:"description=Long-running task such as a dev server"`
	RerunDependencies *bool       `json:"rerunDependencies,omitempty" jsonschema:"description=Persistent tasks in watch: re-run the transitive dependency tasks when their inputs change. Default: true"`
	Restart           RestartMode `json:"restart,omitempty" jsonschema:"description=Persistent tasks in watch: \"swap\"\\, \"stop-first\" or false (default: never restarted)"`
	StopGraceMs       *int        `json:"stopGraceMs,omitempty" jsonschema:"minimum=0,description=Persistent tasks: SIGINT\\, then SIGKILL after this many ms. Default: 10000"`
}

// CacheMode is the value of a task's "cache" key.
type CacheMode string

const (
	CacheShared CacheMode = "shared"
	CacheLocal  CacheMode = "local"
	CacheOff    CacheMode = "off"
)

// UnmarshalJSON accepts true, false or "local".
func (mode *CacheMode) UnmarshalJSON(data []byte) error {
	switch string(data) {
	case "true":
		*mode = CacheShared
	case "false":
		*mode = CacheOff
	case `"local"`:
		*mode = CacheLocal
	default:
		return fmt.Errorf(`"cache" must be true, false or "local", not %s`, data)
	}
	return nil
}

// MarshalJSON writes the file form back.
func (mode CacheMode) MarshalJSON() ([]byte, error) {
	switch mode {
	case CacheShared:
		return []byte("true"), nil
	case CacheOff:
		return []byte("false"), nil
	case CacheLocal:
		return []byte(`"local"`), nil
	default:
		return nil, fmt.Errorf("unknown cache mode %q", string(mode))
	}
}

// RestartMode is the value of a persistent task's "restart" key.
type RestartMode string

const (
	RestartNever     RestartMode = ""
	RestartSwap      RestartMode = "swap"
	RestartStopFirst RestartMode = "stop-first"
)

// UnmarshalJSON accepts false, "swap" or "stop-first".
func (mode *RestartMode) UnmarshalJSON(data []byte) error {
	switch string(data) {
	case "false":
		*mode = RestartNever
	case `"swap"`:
		*mode = RestartSwap
	case `"stop-first"`:
		*mode = RestartStopFirst
	default:
		return fmt.Errorf(`"restart" must be false, "swap" or "stop-first", not %s`, data)
	}
	return nil
}

// MarshalJSON writes the file form back.
func (mode RestartMode) MarshalJSON() ([]byte, error) {
	if mode == RestartNever {
		return []byte("false"), nil
	}
	return json.Marshal(string(mode))
}

// Defaults applied when a key is absent.
const (
	DefaultDebounceMs  = 200
	DefaultStopGraceMs = 10000
	DefaultMaxSizeMB   = 10240
	DefaultInput       = "$DEFAULT$"
)

// CacheModeOrDefault returns the task's cache mode.
func (task Task) CacheModeOrDefault() CacheMode {
	if task.Cache == nil {
		return CacheShared
	}
	return *task.Cache
}

// TrustsModificationTimes reports whether up-to-date checks may use file
// times (the stat path and the memo), or must hash content only.
func (config *Config) TrustsModificationTimes() bool {
	return config == nil || config.TrustModificationTimes == nil || *config.TrustModificationTimes
}

// RerunDependenciesOrDefault returns the task's rerunDependencies value.
func (task Task) RerunDependenciesOrDefault() bool {
	return task.RerunDependencies == nil || *task.RerunDependencies
}

// StopGrace returns the task's stop grace in milliseconds.
func (task Task) StopGrace() int {
	if task.StopGraceMs == nil {
		return DefaultStopGraceMs
	}
	return *task.StopGraceMs
}

// InputsOrDefault returns the task's input globs.
func (task Task) InputsOrDefault() []string {
	if len(task.Inputs) == 0 {
		return []string{DefaultInput}
	}
	return task.Inputs
}

// DebounceMs returns the configured debounce.
func (settings WatchSettings) DebounceMsOrDefault() int {
	if settings.DebounceMs == nil {
		return DefaultDebounceMs
	}
	return *settings.DebounceMs
}

// MaxSizeMBOrDefault returns the cache size limit.
func (settings CacheSettings) MaxSizeMBOrDefault() int {
	if settings.MaxSizeMB == nil {
		return DefaultMaxSizeMB
	}
	return *settings.MaxSizeMB
}
