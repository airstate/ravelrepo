package runner

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/social-square/ravel/internal/inputs"
)

// A coarse file system clock gives an edit in the stamp's own tick the
// stamp's time, so equal must count as newer, or the edit is skipped.
func TestAnInputChangedInTheStampsTickIsNewer(t *testing.T) {
	selection := func(changedNs int64) inputs.Selection {
		return inputs.Selection{Files: []inputs.File{{Rel: "src/a.ts", Stat: inputs.Stat{MtimeNs: changedNs, CtimeNs: changedNs}}}}
	}
	assert.Equal(t, "src/a.ts", newerThan(selection(100), 100), "same tick")
	assert.Equal(t, "src/a.ts", newerThan(selection(101), 100))
	assert.Empty(t, newerThan(selection(99), 100), "older than the stamp")
}
