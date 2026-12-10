package diff

import "slices"

// Shift finds the hunk of old that holds line on side, then the one hunk of path in d with the same lines, and returns
// how far that hunk moved on side. ok is false when old has no such hunk, or d holds its lines in no hunk or in more
// than one, since a finding re-anchored there could sit beside code the human never read (specs/065-carry-decisions).
func (d *Diff) Shift(old *Diff, path, side string, line int) (offset int, ok bool) {
	of := old.fileOn(path, side)
	if of == nil {
		return 0, false
	}
	oh, _, found := of.LineAt(side, line)
	if !found {
		return 0, false
	}
	nf := d.fileOn(path, side)
	if nf == nil {
		return 0, false
	}
	var match *Hunk
	for _, h := range nf.Hunks {
		if sameLines(h, oh) {
			if match != nil {
				return 0, false
			}
			match = h
		}
	}
	if match == nil {
		return 0, false
	}
	if side == "LEFT" {
		return match.OldStart - oh.OldStart, true
	}
	return match.NewStart - oh.NewStart, true
}

// SameChanges reports whether d and old change the same files with the same hunks, wherever those hunks sit.
func (d *Diff) SameChanges(old *Diff) bool {
	return slices.EqualFunc(d.Files, old.Files, func(a, b *File) bool {
		return a.path() == b.path() && a.IsNew == b.IsNew && a.IsDelete == b.IsDelete && a.IsBinary == b.IsBinary &&
			slices.EqualFunc(a.Hunks, b.Hunks, sameLines)
	})
}

func sameLines(a, b *Hunk) bool {
	return slices.EqualFunc(a.Lines, b.Lines, func(x, y Line) bool { return x.Kind == y.Kind && x.Text == y.Text })
}
