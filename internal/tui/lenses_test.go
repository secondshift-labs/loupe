package tui

import (
	"io"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/secondshift-labs/loupe/internal/draft"
)

// The lenses say how a finding was found, so they get a dimmed section after the references, not a place in the
// meta line beside the attributes that say what the finding is.
func TestDetailShowsTheLensesInASectionAfterTheReferences(t *testing.T) {
	dir := bigHunkRun(t)
	if _, err := draft.Mutate(dir, "review", nil, envOf(nil), func(d *draft.Draft) error {
		d.Findings[0].Verified, d.Findings[0].Lenses = "reproduced", []string{"security", "correctness"}
		d.Findings[0].References = []string{"https://github.com/o/r/issues/1"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	m, err := New(Config{Dir: dir, Getenv: envOf(testEnv), Now: func() time.Time { return testNow }, Output: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 60})
	if err := m.openFinding("f-001"); err != nil {
		t.Fatal(err)
	}
	view := m.View().Content
	if strings.Contains(view, "lenses ") {
		t.Fatalf("the meta line still names the lenses:\n%s", view)
	}
	refs, heading, body := strings.Index(view, "References"), strings.Index(view, "Lenses"), strings.Index(view, "security "+m.glyphs.Sep+" correctness")
	if refs < 0 || heading < refs || body < heading {
		t.Fatalf("no Lenses section after the references:\n%s", view)
	}
}

// Eight lenses of the longest kind outgrow an 80-column window, so the section wraps between lenses: none is clipped,
// and no line starts or ends on a separator.
func TestLensesSectionWrapsBetweenLenses(t *testing.T) {
	dir := bigHunkRun(t)
	var lenses []string
	for _, c := range "abcdefgh" {
		lenses = append(lenses, string(c)+strings.Repeat("x", 38)+string(c))
	}
	if _, err := draft.Mutate(dir, "review", nil, envOf(nil), func(d *draft.Draft) error {
		d.Findings[0].Lenses = lenses
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	m, err := New(Config{Dir: dir, Getenv: envOf(testEnv), Now: func() time.Time { return testNow }, Output: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 80})
	if err := m.openFinding("f-001"); err != nil {
		t.Fatal(err)
	}
	view := m.View().Content
	for _, lens := range lenses {
		if !strings.Contains(view, lens) {
			t.Fatalf("lens %s is clipped:\n%s", lens, view)
		}
	}
	for _, line := range strings.Split(view, "\n") {
		trimmed := strings.Trim(line, " |")
		if strings.HasPrefix(trimmed, m.glyphs.Sep+" ") || strings.HasSuffix(trimmed, " "+m.glyphs.Sep) {
			t.Fatalf("a line starts or ends on a separator: %q", line)
		}
	}
}

// The summary pane carries the risk, so the header stays as it was without one.
func TestHeaderLeavesTheRiskToTheSummaryPane(t *testing.T) {
	dir := bigHunkRun(t)
	if _, err := draft.Mutate(dir, "review", nil, envOf(nil), func(d *draft.Draft) error {
		d.Summary, d.Risk = "- One finding.", &draft.Risk{Tier: draft.RiskHigh}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	m, err := New(Config{Dir: dir, Getenv: envOf(testEnv), Now: func() time.Time { return testNow }, Output: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	m.Update(tea.WindowSizeMsg{Width: 124, Height: 30})
	view := m.View().Content
	if header := view[:strings.Index(view, "\n")]; strings.Contains(header, "risk") {
		t.Fatalf("the header names the risk: %q", header)
	}
	// Collapsed, the pane keeps one line, and it leads with the tier so the risk stays in sight.
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	view = m.View().Content
	pane := view[strings.Index(view, "Reviewer's summary"):]
	line := pane[:strings.Index(pane, "tab expands")]
	if i := strings.Index(line, "risk high "+m.glyphs.Sep+" "); i < 0 || !strings.Contains(line[i:], "One finding.") {
		t.Fatalf("the collapsed preview does not lead with the tier:\n%s", view)
	}
}

// The reasons publish under the human's name, so the summary pane shows them, with the tier and the lenses that ran,
// while the human decides, not first at the confirmation.
func TestSummaryPaneShowsTheReviewsContext(t *testing.T) {
	dir := bigHunkRun(t)
	if _, err := draft.Mutate(dir, "review", nil, envOf(nil), func(d *draft.Draft) error {
		d.Summary = "- One finding."
		d.Lenses = []string{"security", "correctness"}
		d.Risk = &draft.Risk{Tier: draft.RiskHigh, Reasons: []string{"Changes how code is deployed", "Touches the signing token"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	m, err := New(Config{Dir: dir, Getenv: envOf(testEnv), Now: func() time.Time { return testNow }, Output: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	view := m.View().Content
	view = view[strings.Index(view, "Reviewer's summary"):]
	if strings.Contains(view, "  lenses") {
		t.Fatalf("the lenses line is indented:\n%s", view)
	}
	// A blank line parts the context from the summary, and the context is a labeled block: the reasons hang under the
	// tier, and the lenses line up with them.
	if !regexp.MustCompile(`One finding\. *\|\n\| +\|\n\| risk    high`).MatchString(view) {
		t.Fatalf("the context is not parted from the summary by a blank line:\n%s", view)
	}
	if !strings.Contains(view, "|         * Changes how code is deployed") || !strings.Contains(view, "| lenses  security "+m.glyphs.Sep+" correctness") {
		t.Fatalf("the context's columns do not line up:\n%s", view)
	}
	order := []string{"One finding.", "risk    high", "Changes how code is deployed", "Touches the signing token", "lenses  security " + m.glyphs.Sep + " correctness"}
	last := -1
	for _, want := range order {
		i := strings.Index(view, want)
		if i < 0 || i < last {
			t.Fatalf("%q missing or out of order in the summary pane:\n%s", want, view)
		}
		last = i
	}
}

func TestSummaryPaneWithoutContextIsUnchanged(t *testing.T) {
	dir := bigHunkRun(t)
	m, err := New(Config{Dir: dir, Getenv: envOf(testEnv), Now: func() time.Time { return testNow }, Output: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	if view := m.View().Content; strings.Contains(view, "risk ") || strings.Contains(view, "lenses ") {
		t.Fatalf("a run without context shows some:\n%s", view)
	}
}
