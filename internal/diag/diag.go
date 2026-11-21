// Package diag holds ravel's error type, its stable error codes and its exit
// codes. Every user-facing failure is an *Error, so both output modes can
// render the same facts.
package diag

import (
	"errors"
	"fmt"
)

// ExitCode is a process exit status with a documented meaning.
type ExitCode int

const (
	ExitOK          ExitCode = 0
	ExitTaskFailed  ExitCode = 1
	ExitUsage       ExitCode = 2
	ExitEnvironment ExitCode = 3
	ExitInterrupted ExitCode = 130
	ExitTerminated  ExitCode = 143
)

// Code is a stable, dotted error identifier such as "config.unknown_key".
type Code string

const (
	CodeUsage            Code = "usage.invalid"
	CodeConfigSyntax     Code = "config.syntax"
	CodeConfigUnknownKey Code = "config.unknown_key"
	CodeConfigDuplicate  Code = "config.duplicate_key"
	CodeConfigInvalid    Code = "config.invalid"
	CodeConfigNotFound   Code = "config.not_found"
	CodeWorkspace        Code = "workspace.invalid"
	CodeTaskNotFound     Code = "task.not_found"
	CodeTaskCycle        Code = "task.cycle"
	CodeTaskFailed       Code = "task.failed"
	CodeFilterNoMatch    Code = "filter.no_match"
	CodeFilterInvalid    Code = "filter.invalid"
	CodeLock             Code = "lock.unavailable"
	CodeEnvironment      Code = "environment.invalid"
	CodeWatchRunning     Code = "watch.already_running"
	CodeWatchNotRunning  Code = "watch.not_running"
	CodeCache            Code = "cache.invalid"
	CodeInternal         Code = "internal.error"
	CodeInterrupted      Code = "run.interrupted"
)

// Error is a failure the user can act on.
type Error struct {
	Code       Code
	Message    string
	Suggestion string
	File       string
	Line       int
	Exit       ExitCode
	Cause      error
}

func (e *Error) Error() string {
	location := ""
	if e.File != "" {
		location = e.File
		if e.Line > 0 {
			location = fmt.Sprintf("%s:%d", e.File, e.Line)
		}
		location += ": "
	}
	text := fmt.Sprintf("%s%s: %s", location, e.Code, e.Message)
	if e.Suggestion != "" {
		text += " — " + e.Suggestion
	}
	return text
}

func (e *Error) Unwrap() error { return e.Cause }

// New builds an *Error. The exit code follows from the code's family.
func New(code Code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...), Exit: exitFor(code)}
}

// WithSuggestion returns a copy with a suggestion.
func (e *Error) WithSuggestion(format string, args ...any) *Error {
	copied := *e
	copied.Suggestion = fmt.Sprintf(format, args...)
	return &copied
}

// At returns a copy that points to a file and line.
func (e *Error) At(file string, line int) *Error {
	copied := *e
	copied.File = file
	copied.Line = line
	return &copied
}

// Wrap returns a copy that keeps an underlying cause.
func (e *Error) Wrap(cause error) *Error {
	copied := *e
	copied.Cause = cause
	return &copied
}

// As returns err as an *Error, wrapping a plain error as internal.error.
func As(err error) *Error {
	var target *Error
	if errors.As(err, &target) {
		return target
	}
	return New(CodeInternal, "%v", err).Wrap(err)
}

func exitFor(code Code) ExitCode {
	switch code {
	case CodeTaskFailed:
		return ExitTaskFailed
	case CodeLock, CodeEnvironment, CodeWatchRunning, CodeWatchNotRunning, CodeCache, CodeInternal:
		return ExitEnvironment
	default:
		return ExitUsage
	}
}
