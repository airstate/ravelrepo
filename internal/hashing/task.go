package hashing

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/bmatcuk/doublestar/v4"
	"gopkg.in/yaml.v3"

	"github.com/social-square/ravel/internal/config"
)

// FormatVersion is part of every cache key: changing what goes into a task
// hash bumps it, so old cache entries can never be mistaken for new ones.
const FormatVersion = 1

// TaskInput is everything that decides a task's hash. Paths are relative,
// so two checkouts with the same content get the same hash.
type TaskInput struct {
	Task         string            `json:"task"` // package#task
	Script       string            `json:"script"`
	Definition   config.Task       `json:"definition"`
	Files        []FileDigest      `json:"files"`
	Env          map[string]string `json:"env"`
	Fingerprints map[string]string `json:"fingerprints"`
	Workspace    string            `json:"workspace"` // WorkspaceDigest
	Dependencies map[string]string `json:"dependencies"`
}

// TaskHash is the canonical hash of a task's inputs. JSON with sorted map
// keys is the canonical encoding. Watch-only keys are dropped first, so
// tuning a restart never invalidates a build.
func TaskHash(input TaskInput) (Digest, error) {
	input.Definition.RerunDependencies = nil
	input.Definition.Restart = config.RestartNever
	input.Definition.StopGraceMs = nil
	encoded, err := json.Marshal(struct {
		Format int `json:"format"`
		TaskInput
	}{FormatVersion, input})
	if err != nil {
		return Digest{}, err
	}
	return Bytes(encoded), nil
}

// NoOpHash is the hash of a node with no script: only its dependencies
// decide it.
func NoOpHash(task string, dependencies map[string]string) (Digest, error) {
	encoded, err := json.Marshal(map[string]any{"format": FormatVersion, "noop": task, "dependencies": dependencies})
	if err != nil {
		return Digest{}, err
	}
	return Bytes(encoded), nil
}

// EnvValues resolves env patterns (with * wildcards) against the
// environment. A name that is unset still appears, with an empty value
// that differs from any set value.
func EnvValues(patterns []string, environ []string) map[string]string {
	values := map[string]string{}
	for _, pattern := range patterns {
		if !strings.ContainsAny(pattern, "*?") {
			values[pattern] = lookup(environ, pattern)
			continue
		}
		for _, entry := range environ {
			name, value, _ := strings.Cut(entry, "=")
			if matched, _ := doublestar.Match(pattern, name); matched {
				values[name] = "=" + value
			}
		}
	}
	return values
}

func lookup(environ []string, name string) string {
	for _, entry := range slices.Backward(environ) {
		if key, value, ok := strings.Cut(entry, "="); ok && key == name {
			return "=" + value
		}
	}
	return ""
}

// Fingerprints runs fingerprint commands once per invocation and caches
// their output digests.
type Fingerprints struct {
	Dir   string
	mutex sync.Mutex
	seen  map[string]string
}

// Of returns the digest of each command's stdout. A failing command is part
// of the hash too, as its error text.
func (fingerprints *Fingerprints) Of(commands []string) map[string]string {
	result := map[string]string{}
	for _, command := range commands {
		result[command] = fingerprints.one(command)
	}
	return result
}

func (fingerprints *Fingerprints) one(command string) string {
	fingerprints.mutex.Lock()
	defer fingerprints.mutex.Unlock()
	if fingerprints.seen == nil {
		fingerprints.seen = map[string]string{}
	}
	if digest, ok := fingerprints.seen[command]; ok {
		return digest
	}
	run := exec.Command("sh", "-c", command)
	run.Dir = fingerprints.Dir
	output, err := run.Output()
	if err != nil {
		output = append(output, []byte("error: "+err.Error())...)
	}
	digest := Bytes(output).String()
	fingerprints.seen[command] = digest
	return digest
}

// WorkspaceDigest hashes what changes the resolved dependencies of every
// package: the whole lockfile, plus pnpm-workspace.yaml's overrides and
// patched dependencies. One package's lockfile section lists only direct
// dependencies, so a transitive bump would be missed.
func WorkspaceDigest(root string) (string, error) {
	lockfile, err := os.ReadFile(filepath.Join(root, "pnpm-lock.yaml"))
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	manifest, err := os.ReadFile(filepath.Join(root, "pnpm-workspace.yaml"))
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	var parsed struct {
		Overrides           map[string]string `yaml:"overrides"`
		PatchedDependencies map[string]string `yaml:"patchedDependencies"`
	}
	if err := yaml.Unmarshal(manifest, &parsed); err != nil {
		return "", err
	}
	encoded, err := json.Marshal(map[string]any{
		"lockfile":  Bytes(lockfile).String(),
		"overrides": parsed.Overrides,
		"patched":   parsed.PatchedDependencies,
	})
	if err != nil {
		return "", err
	}
	return Bytes(encoded).String(), nil
}
