package filter

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/social-square/ravel/internal/diag"
	"github.com/social-square/ravel/internal/fixture"
	"github.com/social-square/ravel/internal/workspace"
)

// persistence <- core <- {app, companion-server}; contracts <- companion-server
func sample(t *testing.T) *workspace.Workspace {
	root := fixture.Write(t, fixture.Workspace{
		Globs: []string{"apps/*", "packages/*", "quick/apps/*"},
		Packages: []fixture.Package{
			{Name: "@x/persistence", Dir: "packages/persistence"},
			{Name: "@x/contracts", Dir: "packages/contracts"},
			{Name: "@x/core", Dir: "apps/core", Deps: []string{"@x/persistence"}},
			{Name: "@x/app", Dir: "apps/app", DevDeps: []string{"@x/core"}},
			{Name: "@x/companion-server", Dir: "quick/apps/companion-server", Deps: []string{"@x/core", "@x/contracts"}},
		},
	})
	ws, err := workspace.Load(root)
	require.NoError(t, err)
	return ws
}

func TestSelect(t *testing.T) {
	everything := []string{"@x/app", "@x/companion-server", "@x/contracts", "@x/core", "@x/persistence"}
	cases := []struct {
		name     string
		filters  []string
		expected []string
	}{
		{"no filter selects everything", nil, everything},
		{"exact name", []string{"@x/core"}, []string{"@x/core"}},
		{"with dependencies", []string{"@x/core..."}, []string{"@x/core", "@x/persistence"}},
		{"with dependents", []string{"...@x/core"}, []string{"@x/app", "@x/companion-server", "@x/core"}},
		{"both directions", []string{"...@x/core..."}, []string{"@x/app", "@x/companion-server", "@x/core", "@x/persistence"}},
		{"union of positives", []string{"@x/app", "@x/contracts"}, []string{"@x/app", "@x/contracts"}},
		{"path glob", []string{"./quick/apps/*"}, []string{"@x/companion-server"}},
		{"name glob", []string{"@x/co*"}, []string{"@x/companion-server", "@x/contracts", "@x/core"}},
		{"exclusions only start from everything", []string{"!@x/app", "!@x/persistence"}, []string{"@x/companion-server", "@x/contracts", "@x/core"}},
		{"exclusion after a positive", []string{"...@x/core", "!@x/app"}, []string{"@x/companion-server", "@x/core"}},
		{"exclusion with dependencies", []string{"!@x/core..."}, []string{"@x/app", "@x/companion-server", "@x/contracts"}},
		{"exclusion order does not matter", []string{"!@x/app", "...@x/core"}, []string{"@x/companion-server", "@x/core"}},
		{"path glob matching nothing is fine", []string{"!./scratch/*"}, everything},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			selected, err := Select(sample(t), testCase.filters)
			require.NoError(t, err)
			assert.Equal(t, testCase.expected, selected)
		})
	}
}

func TestUnknownNameSuggestsTheClosest(t *testing.T) {
	_, err := Select(sample(t), []string{"@x/cor..."})
	require.Error(t, err)

	failure := diag.As(err)
	assert.Equal(t, diag.CodeFilterNoMatch, failure.Code)
	assert.Equal(t, `did you mean "@x/core"?`, failure.Suggestion)
}

func TestUnsupportedSyntaxIsRejected(t *testing.T) {
	for _, raw := range []string{"...^@x/core", "{./apps/*}", "[main]", "!", ""} {
		_, err := Select(sample(t), []string{raw})
		assert.Error(t, err, raw)
	}
}
