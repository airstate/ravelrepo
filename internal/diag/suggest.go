package diag

import (
	"fmt"

	"github.com/agnivade/levenshtein"
)

// Suggest returns the candidate closest to name, or "" when none is close
// enough to be a likely typo.
func Suggest(name string, candidates []string) string {
	best := ""
	bestDistance := -1
	for _, candidate := range candidates {
		distance := levenshtein.ComputeDistance(name, candidate)
		if bestDistance == -1 || distance < bestDistance {
			best, bestDistance = candidate, distance
		}
	}
	if best == "" || bestDistance > max(2, len([]rune(name))/3) {
		return ""
	}
	return best
}

// DidYouMean returns `did you mean "x"?` for the closest candidate, or "".
func DidYouMean(name string, candidates []string) string {
	suggestion := Suggest(name, candidates)
	if suggestion == "" {
		return ""
	}
	return fmt.Sprintf("did you mean %q?", suggestion)
}
