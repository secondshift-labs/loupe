package tui

import (
	"testing"

	"github.com/secondshift-labs/loupe/internal/draft"
	"github.com/secondshift-labs/loupe/internal/style"
)

func TestReviewOpensOnAssessmentsToRecheck(t *testing.T) {
	dir := newFixture(t)
	if m := newModel(t, dir); m.notice != "" {
		t.Fatalf("notice %q with nothing to recheck; want none", m.notice)
	}
	outside(t, dir, func(d *draft.Draft) error { d.Recheck = []string{"e-1", "e-2"}; return nil })
	m := newModel(t, dir)
	if want := "2 carried assessments need a recheck: loupe assess"; m.notice != want || m.noticeKind != style.Warn {
		t.Fatalf("notice %q (%v); want %q as a warning", m.notice, m.noticeKind, want)
	}
}
