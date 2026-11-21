package diag

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestErrorTextCarriesLocationCodeAndSuggestion(t *testing.T) {
	err := New(CodeConfigUnknownKey, "tasks.build.output").
		WithSuggestion(`did you mean "outputs"?`).
		At("ravel.json", 12)

	assert.Equal(t, `ravel.json:12: config.unknown_key: tasks.build.output — did you mean "outputs"?`, err.Error())
}

func TestExitCodeFollowsTheCodeFamily(t *testing.T) {
	cases := map[Code]ExitCode{
		CodeTaskFailed:       ExitTaskFailed,
		CodeConfigUnknownKey: ExitUsage,
		CodeFilterNoMatch:    ExitUsage,
		CodeLock:             ExitEnvironment,
		CodeInternal:         ExitEnvironment,
	}
	for code, expected := range cases {
		assert.Equal(t, expected, New(code, "x").Exit, code)
	}
}

func TestAsWrapsPlainErrorsAsInternal(t *testing.T) {
	plain := errors.New("boom")
	wrapped := As(plain)

	assert.Equal(t, CodeInternal, wrapped.Code)
	assert.ErrorIs(t, wrapped, plain)
}

func TestAsKeepsAnExistingError(t *testing.T) {
	original := New(CodeTaskNotFound, "biuld")
	assert.Same(t, original, As(original))
}

func TestBuildersDoNotMutateTheReceiver(t *testing.T) {
	original := New(CodeTaskNotFound, "biuld")
	_ = original.WithSuggestion("x").At("f", 1)

	assert.Empty(t, original.Suggestion)
	assert.Empty(t, original.File)
}

func TestSuggestFindsLikelyTypos(t *testing.T) {
	tasks := []string{"build", "build:no-check", "typecheck", "test", "dev"}

	assert.Equal(t, "build", Suggest("biuld", tasks))
	assert.Equal(t, "typecheck", Suggest("typechek", tasks))
	assert.Equal(t, "@social-square/core", Suggest("@social-square/cor", []string{"@social-square/core", "@social-square/maz"}))
	assert.Empty(t, Suggest("deploy-everything", tasks))
	assert.Empty(t, Suggest("x", nil))
}

func TestDidYouMean(t *testing.T) {
	assert.Equal(t, `did you mean "outputs"?`, DidYouMean("output", []string{"outputs", "inputs", "env"}))
	assert.Empty(t, DidYouMean("zzzzzzzz", []string{"outputs"}))
}
