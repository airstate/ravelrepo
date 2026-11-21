package config

import (
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var updateSchema = flag.Bool("update-schema", false, "rewrite tools/ravel/ravel.schema.json from the Go types")

// The committed schema must equal the one generated from the Go types.
// Regenerate with: go test ./internal/config -run TestSchemaIsCurrent -update-schema
func TestSchemaIsCurrent(t *testing.T) {
	generated, err := Schema()
	require.NoError(t, err)
	path := filepath.Join("..", "..", SchemaFile)

	if *updateSchema {
		require.NoError(t, os.WriteFile(path, generated, 0o644))
	}
	committed, err := os.ReadFile(path)
	require.NoError(t, err, "run the test with -update-schema to create %s", SchemaFile)
	assert.Equal(t, string(generated), string(committed), "ravel.schema.json is stale: rerun with -update-schema")
}

func TestSchemaKnowsEveryTaskKey(t *testing.T) {
	generated, err := Schema()
	require.NoError(t, err)

	for _, key := range knownKeys(typeOfTask()) {
		assert.Contains(t, string(generated), `"`+key+`"`, key)
	}
}
