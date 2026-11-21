package watch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/zeebo/xxh3"

	"github.com/social-square/ravel/internal/diag"
	"github.com/social-square/ravel/internal/state"
)

// SocketPath is the control socket of the watch for a checkout. It lives
// under /tmp, not the checkout: Unix socket paths are limited to 104 bytes
// on macOS, and sockets on a Docker Desktop bind mount are unreliable. The
// name hashes the checkout and the environment, so its length is fixed.
func SocketPath(root string) string {
	sum := xxh3.HashString(root + "\x00" + state.Environment())
	return filepath.Join("/tmp", fmt.Sprintf("ravel-%d", os.Getuid()), fmt.Sprintf("%016x.sock", sum))
}

// serveControl answers GET /status and POST /restart?task= until ctx ends.
// The caller holds watch.lock, so a socket file already there is stale.
func (engine *Engine) serveControl(ctx context.Context) (func(), error) {
	path := SocketPath(engine.Root)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	_ = os.Remove(path)
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, diag.New(diag.CodeEnvironment, "cannot open the control socket %s: %v", path, err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", func(writer http.ResponseWriter, _ *http.Request) {
		writeJSON(writer, http.StatusOK, engine.snapshot.Load())
	})
	mux.HandleFunc("POST /restart", func(writer http.ResponseWriter, request *http.Request) {
		task := request.URL.Query().Get("task")
		if !engine.runsServer(task) {
			writeJSON(writer, http.StatusNotFound, map[string]string{"error": "no persistent task " + task})
			return
		}
		select {
		case engine.restarts <- task:
			writeJSON(writer, http.StatusAccepted, map[string]string{"task": task})
		case <-request.Context().Done():
		}
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = server.Serve(listener) }()
	return func() {
		_ = server.Close()
		_ = os.Remove(path)
	}, nil
}

func (engine *Engine) runsServer(task string) bool {
	status := engine.snapshot.Load()
	if status == nil {
		return false
	}
	for _, entry := range status.Tasks {
		if entry.Task == task {
			return true
		}
	}
	return false
}

func writeJSON(writer http.ResponseWriter, code int, body any) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(code)
	_ = json.NewEncoder(writer).Encode(body)
}

// ErrNotRunning means no watch answers for the checkout.
var ErrNotRunning = errors.New("no watch is running")

func client(root string) *http.Client {
	path := SocketPath(root)
	return &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", path)
		},
	}}
}

// ReadStatus asks the checkout's watch for its status.
func ReadStatus(root string) (Status, error) {
	response, err := client(root).Get("http://ravel/status")
	if err != nil {
		return Status{}, ErrNotRunning
	}
	defer response.Body.Close()
	status := Status{}
	return status, json.NewDecoder(response.Body).Decode(&status)
}

// RequestRestart asks the checkout's watch to restart one persistent task.
// The watch restarts it after the cycle in progress, if any.
func RequestRestart(root, task string) error {
	response, err := client(root).Post("http://ravel/restart?task="+url.QueryEscape(task), "application/json", nil)
	if err != nil {
		return ErrNotRunning
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusAccepted {
		return diag.New(diag.CodeTaskNotFound, "the watch runs no persistent task %q", task)
	}
	return nil
}
