package output

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/social-square/ravel/internal/diag"
)

func newTestPrinter(mode Mode, color bool) (*Printer, *bytes.Buffer, *bytes.Buffer) {
	var stdout, stderr bytes.Buffer
	fixed := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	return &Printer{Out: &stdout, Err: &stderr, Mode: mode, Color: color, Now: func() time.Time { return fixed }}, &stdout, &stderr
}

func TestResolvePrecedence(t *testing.T) {
	cases := []struct {
		name      string
		settings  Settings
		mode      Mode
		withColor bool
	}{
		{"default on a TTY", Settings{IsTTY: true}, ModeHuman, true},
		{"default in a pipe", Settings{}, ModeHuman, false},
		{"NO_COLOR", Settings{IsTTY: true, NoColor: true}, ModeHuman, false},
		{"env json", Settings{Env: "json", IsTTY: true}, ModeJSON, false},
		{"flag beats env", Settings{Flag: "human", Env: "json", IsTTY: true}, ModeHuman, true},
		{"case-insensitive", Settings{Flag: "JSON"}, ModeJSON, false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			mode, color, err := Resolve(testCase.settings)
			require.NoError(t, err)
			assert.Equal(t, testCase.mode, mode)
			assert.Equal(t, testCase.withColor, color)
		})
	}
}

func TestResolveRejectsUnknownMode(t *testing.T) {
	_, _, err := Resolve(Settings{Flag: "yaml"})
	require.Error(t, err)
	assert.Equal(t, diag.CodeUsage, diag.As(err).Code)
}

func TestDocumentAddsSchema(t *testing.T) {
	printer, stdout, _ := newTestPrinter(ModeJSON, false)
	require.NoError(t, printer.Document("ls", struct {
		Packages []string `json:"packages"`
	}{Packages: []string{"a"}}))

	assert.JSONEq(t, `{"schema":"ravel/ls@1","packages":["a"]}`, stdout.String())
}

func TestEventCarriesTypeAndTime(t *testing.T) {
	printer, stdout, _ := newTestPrinter(ModeJSON, false)
	require.NoError(t, printer.Event("task_started", map[string]any{"task": "core#build"}))

	assert.JSONEq(t, `{"schema":"ravel/event@1","type":"task_started","at":"2026-11-21T12:00:00Z","task":"core#build"}`, stdout.String())
}

func TestJSONModeKeepsStdoutPureJSON(t *testing.T) {
	printer, stdout, stderr := newTestPrinter(ModeJSON, false)
	printer.Line("ravel: checkout main")
	require.NoError(t, printer.Event("summary", nil))

	for line := range bytes.SplitSeq(bytes.TrimSpace(stdout.Bytes()), []byte("\n")) {
		assert.True(t, json.Valid(line), string(line))
	}
	assert.Contains(t, stderr.String(), "checkout main")
}

func TestErrorRendering(t *testing.T) {
	failure := diag.New(diag.CodeTaskNotFound, `"biuld"`).WithSuggestion(`did you mean "build"?`)

	human, _, humanErr := newTestPrinter(ModeHuman, false)
	human.Error(failure)
	assert.Equal(t, "error: task.not_found: \"biuld\" — did you mean \"build\"?\n", humanErr.String())

	machine, machineOut, _ := newTestPrinter(ModeJSON, false)
	machine.Error(failure)
	assert.JSONEq(t, `{"schema":"ravel/error@1","error":{"code":"task.not_found","message":"\"biuld\"","suggestion":"did you mean \"build\"?","exit":2}}`, machineOut.String())
}

func TestPaintOnlyWithColor(t *testing.T) {
	plain, _, _ := newTestPrinter(ModeHuman, false)
	colored, _, _ := newTestPrinter(ModeHuman, true)

	assert.Equal(t, "ok", plain.Paint(StyleSuccess, "ok"))
	assert.NotEqual(t, "ok", colored.Paint(StyleSuccess, "ok"))
	assert.Contains(t, colored.Paint(StyleSuccess, "ok"), "ok")
}

func TestPrefixPadsToWidth(t *testing.T) {
	printer, _, _ := newTestPrinter(ModeHuman, false)
	assert.Equal(t, "core#dev    │", printer.Prefix("core#dev", 11, 0))
}
