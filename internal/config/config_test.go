package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/social-square/ravel/internal/diag"
)

func parseAndValidate(t *testing.T, text string) (*Config, *diag.Error) {
	t.Helper()
	config, err := Parse("ravel.json", []byte(text))
	if err != nil {
		return nil, diag.As(err)
	}
	if err := Validate(config); err != nil {
		return nil, diag.As(err)
	}
	return config, nil
}

func TestParseAcceptsCommentsAndTrailingCommas(t *testing.T) {
	config, failure := parseAndValidate(t, `{
		// shared build
		"tasks": {
			"build": {"dependsOn": ["^build"], "outputs": ["dist/**"],},
			/* a dev server */
			"@social-square/core#dev": {"persistent": true, "restart": "swap", "stopGraceMs": 35000},
			"@social-square/app#build": {"cache": "local"},
			"test": {"cache": false},
		},
		"watch": {"debounceMs": 50},
	}`)
	require.Nil(t, failure)

	assert.Equal(t, []string{"^build"}, config.Tasks["build"].DependsOn)
	assert.Equal(t, RestartSwap, config.Tasks["@social-square/core#dev"].Restart)
	assert.Equal(t, 35000, config.Tasks["@social-square/core#dev"].StopGrace())
	assert.Equal(t, CacheLocal, config.Tasks["@social-square/app#build"].CacheModeOrDefault())
	assert.Equal(t, CacheOff, config.Tasks["test"].CacheModeOrDefault())
	assert.Equal(t, CacheShared, config.Tasks["build"].CacheModeOrDefault())
	assert.Equal(t, 50, config.Watch.DebounceMsOrDefault())
}

func TestDefaults(t *testing.T) {
	config, failure := parseAndValidate(t, `{"tasks": {"dev": {"persistent": true}}}`)
	require.Nil(t, failure)

	dev := config.Tasks["dev"]
	assert.True(t, dev.RerunDependenciesOrDefault())
	assert.Equal(t, RestartNever, dev.Restart)
	assert.Equal(t, DefaultStopGraceMs, dev.StopGrace())
	assert.Equal(t, []string{DefaultInput}, dev.InputsOrDefault())
	assert.Equal(t, DefaultDebounceMs, config.Watch.DebounceMsOrDefault())
	assert.Equal(t, DefaultMaxSizeMB, config.Cache.MaxSizeMBOrDefault())
}

func TestUnknownKeyIsReportedWithLineAndSuggestion(t *testing.T) {
	_, failure := parseAndValidate(t, "{\n  \"tasks\": {\n    \"build\": {\n      \"output\": [\"dist/**\"]\n    }\n  }\n}")
	require.NotNil(t, failure)

	assert.Equal(t, diag.CodeConfigUnknownKey, failure.Code)
	assert.Equal(t, "tasks.build.output", failure.Message)
	assert.Equal(t, `did you mean "outputs"?`, failure.Suggestion)
	assert.Equal(t, 4, failure.Line)
}

func TestUnknownTopLevelKeyListsTheKnownKeys(t *testing.T) {
	_, failure := parseAndValidate(t, `{"pipeline": {}}`)
	require.NotNil(t, failure)

	assert.Equal(t, diag.CodeConfigUnknownKey, failure.Code)
	assert.Contains(t, failure.Suggestion, "tasks")
}

func TestDuplicateKeyIsAnError(t *testing.T) {
	_, failure := parseAndValidate(t, "{\n\"tasks\": {\n\"build\": {},\n\"build\": {}\n}\n}")
	require.NotNil(t, failure)

	assert.Equal(t, diag.CodeConfigDuplicate, failure.Code)
	assert.Equal(t, 4, failure.Line)
}

func TestSyntaxError(t *testing.T) {
	_, failure := parseAndValidate(t, `{"tasks": `)
	require.NotNil(t, failure)
	assert.Equal(t, diag.CodeConfigSyntax, failure.Code)
}

func TestWrongTypeIsReportedWithLine(t *testing.T) {
	_, failure := parseAndValidate(t, "{\n\"tasks\": {\n\"build\": {\"outputs\": \"dist\"}\n}\n}")
	require.NotNil(t, failure)

	assert.Equal(t, diag.CodeConfigInvalid, failure.Code)
	assert.Equal(t, 3, failure.Line)
}

func TestValidationRules(t *testing.T) {
	cases := map[string]string{
		"restart on a non-persistent task":    `{"tasks": {"build": {"restart": "swap"}}}`,
		"rerunDependencies on non-persistent": `{"tasks": {"build": {"rerunDependencies": false}}}`,
		"stopGraceMs on non-persistent":       `{"tasks": {"build": {"stopGraceMs": 1}}}`,
		"outputs on a persistent task":        `{"tasks": {"dev": {"persistent": true, "outputs": ["dist/**"]}}}`,
		"cache on a persistent task":          `{"tasks": {"dev": {"persistent": true, "cache": false}}}`,
		"own inputs need row 4":               `{"tasks": {"dev": {"persistent": true, "inputs": ["src/**"]}}}`,
		"output without a literal root":       `{"tasks": {"build": {"outputs": ["**/*.js"]}}}`,
		"absolute output":                     `{"tasks": {"build": {"outputs": ["/tmp/x"]}}}`,
		"output escaping the package":         `{"tasks": {"build": {"outputs": ["../x/**"]}}}`,
		"only exclusions":                     `{"tasks": {"build": {"outputs": ["!dist/x"]}}}`,
		"empty package in a scoped key":       `{"tasks": {"#build": {}}}`,
		"^ combined with package#task":        `{"tasks": {"build": {"dependsOn": ["^core#build"]}}}`,
		"negative debounce":                   `{"tasks": {}, "watch": {"debounceMs": -1}}`,
		"invalid cache value":                 `{"tasks": {"build": {"cache": "yes"}}}`,
		"invalid restart value":               `{"tasks": {"dev": {"persistent": true, "restart": "always"}}}`,
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			_, failure := parseAndValidate(t, text)
			assert.NotNil(t, failure)
		})
	}
}

func TestPersistentOwnInputsAreAllowedInRowFour(t *testing.T) {
	_, failure := parseAndValidate(t, `{"tasks": {"dev": {"persistent": true, "rerunDependencies": false, "restart": "swap", "inputs": ["src/**"]}}}`)
	assert.Nil(t, failure)
}

func TestAZeroCacheSizeIsRejectedNotDefaulted(t *testing.T) {
	_, failure := parseAndValidate(t, `{"tasks": {}, "cache": {"maxSizeMB": 0}}`)
	require.NotNil(t, failure)
	assert.Contains(t, failure.Message, "cache.maxSizeMB must be positive")
}

func TestOutputRootIsTheLiteralLeadingPath(t *testing.T) {
	cases := map[string]string{"dist/**": "dist", "tmp/search-engine": "tmp/search-engine", "tmp/a/**": "tmp/a", ".next/**/*.js": ".next"}
	for glob, root := range cases {
		got, err := OutputRoot(glob)
		require.NoError(t, err, glob)
		assert.Equal(t, root, got, glob)
	}
	for _, glob := range []string{"./dist/**", "dist//x", "**/*.js", "../x"} {
		_, err := OutputRoot(glob)
		assert.Error(t, err, glob)
	}
}

func TestInputGlobsThatCanNeverMatchAreRejected(t *testing.T) {
	for _, glob := range []string{"../shared/**", "./src/**", "/abs/**", "src//x"} {
		_, failure := parseAndValidate(t, `{"tasks": {"build": {"inputs": ["`+glob+`"]}}}`)
		assert.NotNil(t, failure, glob)
	}
	_, failure := parseAndValidate(t, `{"tasks": {"build": {"inputs": ["$DEFAULT$", "!dist/**", ".env*"]}}}`)
	assert.Nil(t, failure)
}
