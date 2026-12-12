package config

import (
	"encoding/json"

	"github.com/invopop/jsonschema"
)

// SchemaFile is the committed JSON Schema, relative to the module root.
const SchemaFile = "ravel.schema.json"

// Schema generates the JSON Schema for ravel.json from the Go types, so
// the schema editors use and the parser cannot disagree.
func Schema() ([]byte, error) {
	reflector := jsonschema.Reflector{DoNotReference: true}
	schema := reflector.Reflect(&Config{})
	schema.Title = "ravel.json"
	schema.Description = "Task configuration for ravel, a task runner for pnpm workspaces. See https://github.com/airstate/ravelrepo/blob/main/docs/config.md."
	encoded, err := json.MarshalIndent(schema, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(encoded, '\n'), nil
}

// JSONSchema describes the three accepted forms of "cache".
func (CacheMode) JSONSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Description: `true (default): skip when up to date and use the shared cache; "local": never use the shared cache; false: always run`,
		OneOf: []*jsonschema.Schema{
			{Type: "boolean"},
			{Type: "string", Enum: []any{"local"}},
		},
	}
}

// JSONSchema describes the three accepted forms of "restart".
func (RestartMode) JSONSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Description: `"swap": keep the old process until the dependency tasks succeed; "stop-first": stop, run the dependency tasks, start; false (default): never restarted`,
		OneOf: []*jsonschema.Schema{
			{Type: "boolean", Enum: []any{false}},
			{Type: "string", Enum: []any{"swap", "stop-first"}},
		},
	}
}
