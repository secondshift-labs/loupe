package tui

import (
	"io"
	"strings"
	"testing"
	"time"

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
	both, err := New(Config{Dir: dir, Getenv: envOf(testEnv), Now: func() time.Time { return testNow }, Output: io.Discard, UpdateNotice: "loupe 9.9.9 is out"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(both.notice, "need a recheck") || !strings.Contains(both.notice, "loupe 9.9.9 is out") {
		t.Fatalf("notice %q; want the recheck and the update both", both.notice)
	}
}
