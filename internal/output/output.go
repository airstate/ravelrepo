// Package output renders ravel's results for people and for programs. Every
// command writes through a Printer, so the human and JSON forms can never
// drift apart in what they report.
package output

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/social-square/ravel/internal/diag"
)

// Mode selects human text or machine-readable JSON.
type Mode string

const (
	ModeHuman Mode = "human"
	ModeJSON  Mode = "json"
)

// SchemaVersion is the major version of every JSON shape ravel prints.
const SchemaVersion = 1

// Settings are the inputs that decide the output mode.
type Settings struct {
	Flag    string // --output value; "" when not given
	Env     string // RAVEL_OUTPUT
	NoColor bool   // --no-color or NO_COLOR set
	IsTTY   bool   // stdout is a terminal
}

// Resolve applies the precedence: flag, then env, then human.
func Resolve(settings Settings) (Mode, bool, error) {
	chosen := settings.Flag
	if chosen == "" {
		chosen = settings.Env
	}
	mode := ModeHuman
	switch strings.ToLower(chosen) {
	case "", "human":
	case "json":
		mode = ModeJSON
	default:
		return "", false, diag.New(diag.CodeUsage, "unknown output mode %q", chosen).
			WithSuggestion("use --output=human or --output=json")
	}
	color := mode == ModeHuman && settings.IsTTY && !settings.NoColor
	return mode, color, nil
}

// Printer writes results. It is safe for concurrent use: task output from
// several goroutines never interleaves within a line.
type Printer struct {
	Out   io.Writer
	Err   io.Writer
	Mode  Mode
	Color bool
	Now   func() time.Time

	mutex sync.Mutex
}

// New returns a Printer on the process's stdout and stderr.
func New(mode Mode, color bool) *Printer {
	return &Printer{Out: os.Stdout, Err: os.Stderr, Mode: mode, Color: color, Now: time.Now}
}

// JSON reports whether the printer writes machine-readable output.
func (p *Printer) JSON() bool { return p.Mode == ModeJSON }

// Document prints one JSON document of the given kind. Fields come from
// payload, which must marshal to a JSON object; "schema" is added.
func (p *Printer) Document(kind string, payload any) error {
	object, err := toObject(payload)
	if err != nil {
		return err
	}
	object["schema"] = schemaName(kind)
	return p.writeJSON(p.Out, object)
}

// Event prints one NDJSON event line with "schema", "type" and "at".
func (p *Printer) Event(eventType string, fields map[string]any) error {
	object := make(map[string]any, len(fields)+3)
	maps.Copy(object, fields)
	object["schema"] = schemaName("event")
	object["type"] = eventType
	object["at"] = p.Now().UTC().Format(time.RFC3339Nano)
	return p.writeJSON(p.Out, object)
}

// Line prints one human line to stdout. In JSON mode it goes to stderr, so
// stdout stays pure JSON.
func (p *Printer) Line(format string, args ...any) {
	target := p.Out
	if p.JSON() {
		target = p.Err
	}
	p.writeText(target, fmt.Sprintf(format, args...)+"\n")
}

// Notice prints a human-only note to stderr in either mode.
func (p *Printer) Notice(format string, args ...any) {
	p.writeText(p.Err, fmt.Sprintf(format, args...)+"\n")
}

// Error renders a failure: a JSON document on stdout in JSON mode, a line on
// stderr otherwise.
func (p *Printer) Error(err *diag.Error) {
	if p.JSON() {
		_ = p.Document("error", map[string]any{"error": errorFields(err)})
		return
	}
	p.writeText(p.Err, p.Paint(StyleError, "error")+": "+err.Error()+"\n")
}

func errorFields(err *diag.Error) map[string]any {
	fields := map[string]any{"code": err.Code, "message": err.Message, "exit": int(err.Exit)}
	if err.Suggestion != "" {
		fields["suggestion"] = err.Suggestion
	}
	if err.File != "" {
		fields["file"] = err.File
	}
	if err.Line > 0 {
		fields["line"] = err.Line
	}
	return fields
}

func (p *Printer) writeJSON(target io.Writer, object map[string]any) error {
	encoded, err := json.Marshal(object)
	if err != nil {
		return diag.New(diag.CodeInternal, "encode output: %v", err).Wrap(err)
	}
	p.writeText(target, string(encoded)+"\n")
	return nil
}

func (p *Printer) writeText(target io.Writer, text string) {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	_, _ = io.WriteString(target, text)
}

func schemaName(kind string) string {
	return fmt.Sprintf("ravel/%s@%d", kind, SchemaVersion)
}

func toObject(payload any) (map[string]any, error) {
	if object, ok := payload.(map[string]any); ok {
		copied := make(map[string]any, len(object)+1)
		maps.Copy(copied, object)
		return copied, nil
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, diag.New(diag.CodeInternal, "encode output: %v", err).Wrap(err)
	}
	object := map[string]any{}
	if err := json.Unmarshal(encoded, &object); err != nil {
		return nil, diag.New(diag.CodeInternal, "output payload is not an object").Wrap(err)
	}
	return object, nil
}
