package draft

import (
	"fmt"
	"regexp"
	"slices"

	"github.com/secondshift-labs/loupe/internal/refusal"
)

// LensPattern is the shape agreed with reviewers that file lenses. A slug renders without escaping anywhere loupe
// shows it.
const LensPattern = `^[a-z0-9][a-z0-9-]{0,39}$`

const maxLenses = 8

var lensRE = regexp.MustCompile(LensPattern)

// NormalizeLenses drops repeats, keeping each lens's first place, and returns nil for none, so an empty list is
// stored as absent. The limit counts the lenses left after the repeats are dropped. field names the list in a
// refusal, and fix names the command that repairs it.
func NormalizeLenses(lenses []string, field, fix string) ([]string, error) {
	var out []string
	for i, lens := range lenses {
		if !lensRE.MatchString(lens) {
			return nil, refusal.New(refusal.Input, fmt.Sprintf("%s[%d] %q must match %s", field, i, lens, LensPattern), fix)
		}
		if !slices.Contains(out, lens) {
			out = append(out, lens)
		}
	}
	if len(out) > maxLenses {
		return nil, refusal.New(refusal.Input, fmt.Sprintf("%s has %d distinct entries; at most %d are allowed", field, len(out), maxLenses), fix)
	}
	return out, nil
}
