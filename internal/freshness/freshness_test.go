package freshness

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func fresh() Facts {
	return Facts{
		OutputsOK: true,
		HasStamp:  true,
		StampHash: "h1",
		StampDeps: map[string]string{"@x/p#build": "d1"},
		OwnersOK:  true,
		DepHashes: map[string]string{"@x/p#build": "d1"},
	}
}

func TestStatPathSkipsWhenNothingChanged(t *testing.T) {
	decision, ok := StatPath(fresh())
	assert.True(t, ok)
	assert.Equal(t, StatSkip, decision.Kind)
}

func TestStatPathRunsOrDefers(t *testing.T) {
	cases := map[string]struct {
		change   func(*Facts)
		decided  bool
		kind     Kind
		contains string
	}{
		"cache off always runs":                {func(f *Facts) { f.CacheOff = true }, true, Run, "cache: false"},
		"force runs":                           {func(f *Facts) { f.Forced = true }, true, Run, "--force"},
		"a missing output defers to the cache": {func(f *Facts) { f.OutputsOK = false; f.MissingOutput = "dist/**" }, false, "", ""},
		"no stamp defers to the hash":          {func(f *Facts) { f.HasStamp = false }, false, "", ""},
		"a foreign owner defers":               {func(f *Facts) { f.OwnersOK = false }, false, "", ""},
		"a newer input defers":                 {func(f *Facts) { f.NewerInput = "src/a.ts" }, false, "", ""},
		"a dependency rebuilt earlier":         {func(f *Facts) { f.DepHashes = map[string]string{"@x/p#build": "d2"} }, false, "", ""},
		"a new dependency":                     {func(f *Facts) { f.DepHashes["@x/q#build"] = "e" }, false, "", ""},
		"a dropped dependency":                 {func(f *Facts) { f.DepHashes = map[string]string{} }, false, "", ""},
		"an always-run dependency":             {func(f *Facts) { f.DepsAlwaysRun = []string{"@x/gen#codegen"} }, false, "", ""},
		"a watch event skips the stat path":    {func(f *Facts) { f.WatchDirty = true }, false, "", ""},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			facts := fresh()
			testCase.change(&facts)
			decision, decided := StatPath(facts)
			assert.Equal(t, testCase.decided, decided)
			if decided {
				assert.Equal(t, testCase.kind, decision.Kind)
				assert.Contains(t, decision.Cause, testCase.contains)
			}
		})
	}
}

func TestOutputCheckGuardsEverySkip(t *testing.T) {
	facts := fresh()
	facts.OutputsOK = false
	facts.MissingOutput = "dist/**"
	_, decided := StatPath(facts)
	assert.False(t, decided)

	sameHash := HashPath(HashFacts{Facts: facts, Hash: "h1", CacheAllowed: true})
	assert.Equal(t, Run, sameHash.Kind, "an equal hash never skips over a missing output")
	assert.Equal(t, "output dist/** is missing", sameHash.Cause)

	cached := HashPath(HashFacts{Facts: facts, Hash: "h1", CacheAllowed: true, CacheHasEntry: true})
	assert.Equal(t, Restore, cached.Kind, "a fresh worktree restores its missing dist/ from the shared cache")
}

func TestHashPath(t *testing.T) {
	touched := fresh()
	touched.NewerInput = "src/a.ts"

	same := HashFacts{Facts: touched, Hash: "h1", CacheAllowed: true}
	assert.Equal(t, HashSkip, HashPath(same).Kind, "touched but unchanged content skips")

	changed := HashFacts{Facts: touched, Hash: "h2", CacheAllowed: true}
	decision := HashPath(changed)
	assert.Equal(t, Run, decision.Kind)
	assert.Equal(t, "input src/a.ts changed", decision.Cause)

	cached := HashFacts{Facts: touched, Hash: "h2", CacheAllowed: true, CacheHasEntry: true}
	assert.Equal(t, Restore, HashPath(cached).Kind)

	local := HashFacts{Facts: touched, Hash: "h2", CacheAllowed: false, CacheHasEntry: true}
	assert.Equal(t, Run, HashPath(local).Kind, `cache: "local" never restores`)
}

func TestHashPathNeedsAValidOwnerToSkip(t *testing.T) {
	facts := fresh()
	facts.OwnersOK = false
	decision := HashPath(HashFacts{Facts: facts, Hash: "h1"})
	assert.Equal(t, Run, decision.Kind, "build:no-check overwrote dist, so an equal hash proves nothing about dist")
	assert.Equal(t, "another task wrote its outputs", decision.Cause)
}

func TestHashPathCausesNameTheDependency(t *testing.T) {
	facts := fresh()
	facts.DepHashes = map[string]string{"@x/p#build": "d2"}
	decision := HashPath(HashFacts{Facts: facts, Hash: "h2"})
	assert.Equal(t, "dependency @x/p#build changed", decision.Cause)
}
