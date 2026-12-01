package tui

import (
	"io"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/secondshift-labs/loupe/internal/draft"
)

func TestDetailMetaNamesTheLensesAfterVerified(t *testing.T) {
	dir := bigHunkRun(t)
	if _, err := draft.Mutate(dir, "review", nil, envOf(nil), func(d *draft.Draft) error {
		d.Findings[0].Verified, d.Findings[0].Lenses = "reproduced", []string{"security", "correctness"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	m, err := New(Config{Dir: dir, Getenv: envOf(testEnv), Now: func() time.Time { return testNow }, Output: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	if err := m.openFinding("f-001"); err != nil {
		t.Fatal(err)
	}
	view := m.View().Content
	verified, lenses := strings.Index(view, "+ reproduced"), strings.Index(view, "lenses security "+m.glyphs.Sep+" correctness")
	if verified < 0 || lenses < verified {
		t.Fatalf("lenses missing or before verified:\n%s", view)
	}
}
