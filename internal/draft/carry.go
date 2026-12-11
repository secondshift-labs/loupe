package draft

import (
	"slices"

	"github.com/secondshift-labs/loupe/internal/diff"
	"github.com/secondshift-labs/loupe/internal/findingid"
)

// Why a carried finding needs the human again (specs/065-carry-decisions).
const (
	// WhyChanged is a finding whose hunk changed, though its lines are still in the new diff.
	WhyChanged = "changed"
	// WhyGone is a finding whose lines are no longer in the new diff, carried as a general finding.
	WhyGone = "gone"
	// WhyDiffChanged is a general finding on a pull request whose changes are no longer the ones reviewed.
	WhyDiffChanged = "diff-changed"
)

type Carried struct {
	// Same is whether the whole diff is the one reviewed, positions aside.
	Same bool `json:"same"`
	// Recheck is the refs of the assessments kept across a changed diff, for the agent to assess again.
	Recheck []string `json:"recheck"`
	// Moved is the findings re-anchored to new lines, their code unchanged.
	Moved    []string   `json:"moved"`
	Redecide []Redecide `json:"redecide"`
}

type Redecide struct {
	ID  string `json:"id"`
	Why string `json:"why"`
	// Was is where the finding pointed in the source round: a gone finding's draft no longer says, and a changed
	// finding keeps that line number although its hunk changed, so the code there may not be what it was about.
	Was *Location `json:"was,omitempty"`
}

// Carry turns d, the draft of a round captured against oldDiff, into the draft of a new round against newDiff. A
// finding keeps its acceptance only where the hunk under it is the same code, since anything else would publish it
// beside code the human never read. An exclusion stays, because it publishes nothing. A moved finding keeps its rev,
// because the code it points at is the same.
func Carry(d *Draft, oldDiff, newDiff *diff.Diff) Carried {
	carried := Carried{Recheck: []string{}, Moved: []string{}, Redecide: []Redecide{}}
	same := newDiff.SameChanges(oldDiff)
	carried.Same = same
	if !same {
		// The verdict and the risk judged a change that is no longer the whole of this one, such as a file added since.
		// An assessment can still hold, so it stays, flagged, for the agent to check that the rewrite kept its fix.
		d.Verdict, d.Risk, d.HumanRiskReason = "", nil, ""
		for _, a := range d.Assessments {
			if !slices.Contains(d.Recheck, a.Ref) {
				d.Recheck = append(d.Recheck, a.Ref)
			}
		}
		slices.SortFunc(d.Recheck, findingid.Compare)
	}
	// A ref an earlier carry flagged and no assessment has cleared since is still to recheck.
	carried.Recheck = append(carried.Recheck, d.Recheck...)
	for i := range d.Findings {
		f := &d.Findings[i]
		why := ""
		loc := f.Location
		if loc == nil {
			if !same {
				why = WhyDiffChanged
			}
		} else {
			if offset, ok := newDiff.Shift(oldDiff, loc.Path, loc.Side, loc.Line); ok {
				if offset != 0 {
					loc.Line += offset
					if loc.StartLine != 0 {
						loc.StartLine += offset
					}
					carried.Moved = append(carried.Moved, f.ID)
				}
			} else if newDiff.Validate(loc.Path, loc.Side, loc.Line, loc.StartLine) == nil {
				why = WhyChanged
			} else {
				why = WhyGone
			}
		}
		switch {
		case why == WhyGone:
			// Lines outside the diff can be neither shown nor published, so the finding becomes general, a new rev
			// that no decision covers.
			was := loc.Published()
			f.Location, f.General = nil, true
			f.Rev++
			delete(d.Decisions, f.ID)
			if f.Included {
				carried.Redecide = append(carried.Redecide, Redecide{ID: f.ID, Why: why, Was: &was})
			}
		case why != "" && disposition(d, *f) == DispositionAccepted:
			delete(d.Decisions, f.ID)
			r := Redecide{ID: f.ID, Why: why}
			if why == WhyChanged {
				was := loc.Published()
				r.Was = &was
			}
			carried.Redecide = append(carried.Redecide, r)
		}
	}
	d.Schema = schemaVersion
	d.Version = 0
	d.ChangedIn = nil
	return carried
}
