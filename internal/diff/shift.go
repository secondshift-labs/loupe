package diff

import "slices"

// Shift finds the hunk of old that holds line on side, then the one hunk of path in d with the same lines, and returns
// how far that hunk moved on side. ok is false when old has no such hunk, when either file holds those lines in more
// than one hunk, or when d holds them in none, since a finding re-anchored there could sit beside code the human never
// read (specs/065-carry-decisions).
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
	// A rename from another file holds other code on its old side, whatever the hunk looks like.
	if nf == nil || nf.OldName != of.OldName || nf.NewName != of.NewName || len(alike(of, oh)) != 1 {
		return 0, false
	}
	matches := alike(nf, oh)
	if len(matches) != 1 {
		return 0, false
	}
	match := matches[0]
	if side == "LEFT" {
		return match.OldStart - oh.OldStart, true
	}
	return match.NewStart - oh.NewStart, true
}

// SameChanges reports whether d and old change the same files with the same hunks, wherever those hunks sit. A binary
// file never counts as the same, since the diff holds none of its content.
func (d *Diff) SameChanges(old *Diff) bool {
	return slices.EqualFunc(d.Files, old.Files, func(a, b *File) bool {
		return !a.IsBinary && !b.IsBinary && a.OldName == b.OldName && a.NewName == b.NewName && a.IsNew == b.IsNew &&
			a.IsDelete == b.IsDelete && a.OldMode == b.OldMode && a.NewMode == b.NewMode && slices.EqualFunc(a.Hunks, b.Hunks, sameLines)
	})
}

func alike(f *File, h *Hunk) []*Hunk {
	var out []*Hunk
	for _, candidate := range f.Hunks {
		if sameLines(candidate, h) {
			out = append(out, candidate)
		}
	}
	return out
}

func sameLines(a, b *Hunk) bool {
	return slices.EqualFunc(a.Lines, b.Lines, func(x, y Line) bool {
		return x.Kind == y.Kind && x.Text == y.Text && x.NoNewline == y.NoNewline
	})
}
