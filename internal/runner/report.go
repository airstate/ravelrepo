package runner

import (
	"fmt"
	"sync"

	"github.com/social-square/ravel/internal/output"
	"github.com/social-square/ravel/internal/supervisor"
)

// PrinterReporter reports through an output.Printer: prefixed lines for
// people, NDJSON events for programs.
type PrinterReporter struct {
	Printer *output.Printer
	Width   int // the widest task label, for aligned prefixes

	mutex   sync.Mutex
	indexes map[string]int
}

// Prefix is the aligned, coloured label for a task.
func (reporter *PrinterReporter) Prefix(task string) string {
	reporter.mutex.Lock()
	if reporter.indexes == nil {
		reporter.indexes = map[string]int{}
	}
	index, ok := reporter.indexes[task]
	if !ok {
		index = len(reporter.indexes)
		reporter.indexes[task] = index
	}
	reporter.mutex.Unlock()
	return reporter.Printer.Prefix(task, reporter.Width, index)
}

// TaskStarted announces a task that is about to run.
func (reporter *PrinterReporter) TaskStarted(task string, decision string) {
	if reporter.Printer.JSON() {
		_ = reporter.Printer.Event("task_started", map[string]any{"task": task, "decision": decision})
		return
	}
	reporter.Printer.Line("%s %s", reporter.Prefix(task), reporter.Printer.Paint(output.StyleMuted, "▶ "+decision))
}

// TaskLine passes one line of task output on.
func (reporter *PrinterReporter) TaskLine(task string, stream supervisor.Stream, line string) {
	if reporter.Printer.JSON() {
		_ = reporter.Printer.Event("task_output", map[string]any{"task": task, "stream": string(stream), "line": line})
		return
	}
	reporter.Printer.Line("%s %s", reporter.Prefix(task), line)
}

// TaskFinished reports a task's result.
func (reporter *PrinterReporter) TaskFinished(result Result) {
	if reporter.Printer.JSON() {
		_ = reporter.Printer.Event("task_finished", map[string]any{
			"task": result.Task, "result": result.Outcome, "durationMs": result.DurationMs,
			"cause": result.Cause, "log": result.Log, "hash": result.Hash, "exitCode": result.ExitCode,
		})
		return
	}
	if result.Outcome == OutcomeNoOp {
		return
	}
	reporter.Printer.Line("%s %s", reporter.Prefix(result.Task), reporter.status(result))
}

func (reporter *PrinterReporter) status(result Result) string {
	text := fmt.Sprintf("%s %s", Symbol(result.Outcome), result.Outcome)
	if result.Cause != "" {
		text += " · " + result.Cause
	}
	if result.DurationMs > 0 {
		text += fmt.Sprintf(" · %s", FormatDuration(result.DurationMs))
	}
	return reporter.Printer.Paint(StyleFor(result.Outcome), text)
}

// Symbol is a one-character marker for an outcome.
func Symbol(outcome Outcome) string {
	switch outcome {
	case OutcomeRan, OutcomeExited:
		return "✓"
	case OutcomeRestored:
		return "↺"
	case OutcomeStatSkip, OutcomeHashSkip, OutcomeNoOp:
		return "="
	case OutcomeStarted:
		return "▶"
	default:
		return "✗"
	}
}

// StyleFor colours an outcome.
func StyleFor(outcome Outcome) output.Style {
	switch outcome {
	case OutcomeRan, OutcomeExited, OutcomeRestored:
		return output.StyleSuccess
	case OutcomeStatSkip, OutcomeHashSkip, OutcomeNoOp, OutcomeStarted:
		return output.StyleMuted
	default:
		return output.StyleError
	}
}

// FormatDuration prints milliseconds compactly.
func FormatDuration(ms int64) string {
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	return fmt.Sprintf("%.1fs", float64(ms)/1000)
}
