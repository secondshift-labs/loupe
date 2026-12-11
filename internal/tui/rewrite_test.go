package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/secondshift-labs/loupe/internal/draft"
	"github.com/secondshift-labs/loupe/internal/style"
)

func typeText(m *Model, text string) {
	for _, r := range text {
		m.Update(runes(string(r)))
	}
}

func accepted(id string) func(*draft.Draft) error {
	return func(d *draft.Draft) error { _, err := draft.Accept(d, id, "", testNow); return err }
}

func unchanged(*draft.Draft) error { return draft.ErrNoChange }

func findingOf(t *testing.T, dir, id string) draft.Finding {
	t.Helper()
	for _, f := range loadDraft(t, dir).Findings {
		if f.ID == id {
			return f
		}
	}
	t.Fatalf("no finding %s", id)
	return draft.Finding{}
}

func screenText(m *Model) string { return ansi.Strip(m.View().Content) }

func TestRewriteOpensUnderTheFindingWithItsTitleAndBody(t *testing.T) {
	m, _ := editModel(t, "f-001", unchanged)
	m.Update(runes("w"))
	if !m.rewriting {
		t.Fatal("w did not open the editor")
	}
	pane := ansi.Strip(strings.Join(m.rewriteView(), "\n"))
	for _, want := range []string{"Rewrite f-001", "Title one", "Body one explains the rename.", "title"} {
		if !strings.Contains(pane, want) {
			t.Errorf("the pane lacks %q:\n%s", want, pane)
		}
	}
	// Everything the agent keeps stays out of the editor: impact, fix, location, label, blocking, severity, confidence.
	for _, absent := range []string{"issue", "blocking", "high", "multi.txt", "confidence"} {
		if strings.Contains(pane, absent) {
			t.Errorf("the pane holds %q:\n%s", absent, pane)
		}
	}
	footer := ansi.Strip(strings.Join(m.detailFooter(), "\n"))
	for _, want := range []string{"ctrl+s", "save", "tab", "esc"} {
		if !strings.Contains(footer, want) {
			t.Errorf("the footer lacks %q: %s", want, footer)
		}
	}
	if !strings.Contains(screenText(m), "Rewrite f-001") {
		t.Fatalf("the pane is not on screen:\n%s", screenText(m))
	}
}

func TestRewriteTabMovesBetweenTheInputs(t *testing.T) {
	m, _ := editModel(t, "f-001", unchanged)
	m.Update(runes("w"))
	m.Update(tabKey)
	typeText(m, " X")
	m.Update(shiftTab)
	typeText(m, " Y")
	m.Update(tabKey)
	m.Update(tabKey)
	if got := m.rewriteTitle.Value(); got != "Title one Y" {
		t.Fatalf("title %q", got)
	}
	if got := m.rewriteBody.Value(); got != "Body one explains the rename. X" {
		t.Fatalf("body %q", got)
	}
	if !strings.Contains(ansi.Strip(strings.Join(m.rewriteView(), "\n")), "title") {
		t.Fatal("the pane does not say the title has the keys")
	}
}

func TestRewriteTitleStaysOneLineAndTheBodyKeepsLineBreaks(t *testing.T) {
	m, _ := editModel(t, "f-001", unchanged)
	m.Update(runes("w"))
	m.Update(enterKey)
	if m.rewriteFocus != rewriteFocusBody || m.rewriteTitle.Value() != "Title one" {
		t.Fatalf("enter in the title: focus %v title %q", m.rewriteFocus, m.rewriteTitle.Value())
	}
	m.Update(shiftTab)
	m.Update(tea.PasteMsg{Content: " a\nb\r\nc"})
	if got := m.rewriteTitle.Value(); got != "Title one a b c" {
		t.Fatalf("pasted title %q", got)
	}
	m.Update(tabKey)
	m.Update(enterKey)
	m.Update(tea.PasteMsg{Content: "d\r\ne"})
	if got := m.rewriteBody.Value(); got != "Body one explains the rename.\nd\ne" {
		t.Fatalf("body %q", got)
	}
}

func TestRewriteSavedOnAPendingFindingStaysPendingUntilAccepted(t *testing.T) {
	m, dir := editModel(t, "f-001", unchanged)
	version := loadDraft(t, dir).Version
	m.Update(runes("w"))
	typeText(m, " fixed")
	m.Update(tabKey)
	typeText(m, " Really.")
	m.Update(ctrlS)

	d := loadDraft(t, dir)
	f := d.Findings[0]
	if m.rewriting || f.Title != "Title one fixed" || f.Body != "Body one explains the rename. Really." || f.Rev != 2 {
		t.Fatalf("rewriting %v finding %+v", m.rewriting, f)
	}
	if d.Version != version+1 || draft.Dispositions(d)["f-001"] != draft.DispositionPending {
		t.Fatalf("version %d, want %d; disposition %s", d.Version, version+1, draft.Dispositions(d)["f-001"])
	}
	last := f.History[len(f.History)-1]
	if last.By != draft.ByHuman || last.Changed["body"] != "Body one explains the rename." || last.Changed["title"] != "Title one" {
		t.Fatalf("history %+v", last)
	}
	if !strings.Contains(m.notice, "f-001 rewritten") || !strings.Contains(m.notice, "still pending") {
		t.Fatalf("notice %q", m.notice)
	}
	if view := screenText(m); !strings.Contains(view, "Title one fixed") || !strings.Contains(view, "Really.") {
		t.Fatalf("the detail does not show the new text:\n%s", view)
	}

	m.Update(runes("a"))
	d = loadDraft(t, dir)
	if got := d.Decisions["f-001"]; got.Decision != draft.DecisionAccepted || got.FindingRev != 2 {
		t.Fatalf("decision %+v", got)
	}
}

func TestRewriteSavedUnchangedRecordsNothing(t *testing.T) {
	m, dir := editModel(t, "f-001", unchanged)
	version := loadDraft(t, dir).Version
	m.Update(runes("w"))
	m.Update(ctrlS)
	if d := loadDraft(t, dir); d.Version != version || m.rewriting || m.notice != "" {
		t.Fatalf("version %d, want %d; rewriting %v notice %q", d.Version, version, m.rewriting, m.notice)
	}
}

// The editor shows a tab as spaces and a CRLF as two breaks, so text the human leaves alone is the agent's, byte for byte.
func TestRewriteLeavesUntouchedTabsAndCarriageReturnsAsTheAgentWrote(t *testing.T) {
	const title, body = "Title\tone", "Body one:\r\n\r\n```go\n\tx := 1\n```\n\nEnd."
	m, dir := editModel(t, "f-001", func(d *draft.Draft) error {
		d.Findings[0].Title, d.Findings[0].Body = title, body
		return nil
	})
	version := loadDraft(t, dir).Version
	m.Update(runes("w"))
	m.Update(ctrlS)
	if d := loadDraft(t, dir); d.Version != version || m.rewriting {
		t.Fatalf("an untouched save wrote the draft: version %d, want %d; rewriting %v", d.Version, version, m.rewriting)
	}
	m.Update(runes("w"))
	m.Update(escKey)
	if kept, ok := m.keptRewrites["f-001"]; ok {
		t.Fatalf("esc kept untouched text %+v", kept)
	}
	m.Update(runes("w"))
	m.Update(tabKey)
	typeText(m, " Mine.")
	m.Update(shiftTab)
	m.Update(ctrlS)
	if f := findingOf(t, dir, "f-001"); m.rewriting || f.Title != title || f.Body == body {
		t.Fatalf("rewriting %v; a body rewrite changed the title: %+v", m.rewriting, f)
	}
	m.Update(runes("w"))
	typeText(m, " fixed")
	m.Update(ctrlS)
	if f := findingOf(t, dir, "f-001"); f.Title == title || !strings.HasSuffix(f.Body, " Mine.") {
		t.Fatalf("a title rewrite changed the body: %+v", f)
	}
}

// A field the human types in saves what the input holds, so the input MUST hold a CRLF as one break, not two.
func TestRewriteTypedFieldKeepsACarriageReturnLineFeedAsOneBreak(t *testing.T) {
	const body, want = "Body one:\r\n```\na\r\nb\r\n```\r\nEnd.", "Body one:\n```\na\nb\n```\nEnd. Mine."
	t.Run("opened", func(t *testing.T) {
		m, dir := editModel(t, "f-001", func(d *draft.Draft) error {
			d.Findings[0].Body = body
			return nil
		})
		m.Update(runes("w"))
		m.Update(tabKey)
		typeText(m, " Mine.")
		m.Update(ctrlS)
		if f := findingOf(t, dir, "f-001"); m.rewriting || f.Body != want {
			t.Fatalf("rewriting %v body %q, want %q", m.rewriting, f.Body, want)
		}
	})
	t.Run("rebased", func(t *testing.T) {
		m, dir := editModel(t, "f-001", unchanged)
		m.Update(runes("w"))
		typeText(m, " fixed")
		outside(t, dir, func(d *draft.Draft) error {
			d.Findings[0].Body = body
			d.Findings[0].Rev++
			return nil
		})
		m.Update(ctrlS)
		if !m.rewriting {
			t.Fatal("a stale save closed the editor")
		}
		m.Update(tabKey)
		typeText(m, " Mine.")
		m.Update(ctrlS)
		if f := findingOf(t, dir, "f-001"); m.rewriting || f.Body != want {
			t.Fatalf("rewriting %v body %q, want %q", m.rewriting, f.Body, want)
		}
	})
}

func TestRewriteRefusedKeepsTheEditorAndTheText(t *testing.T) {
	for _, c := range []struct {
		name, says string
		edit       func(m *Model)
	}{
		{"empty title", "title must not be empty", func(m *Model) { m.rewriteTitle.SetValue(" ") }},
		{"empty body", "body must not be empty", func(m *Model) { m.rewriteBody.SetValue("\n") }},
		{"raw html", "line 3", func(m *Model) { m.rewriteBody.SetValue("Fine.\n\n<div>no</div>") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, dir := editModel(t, "f-001", unchanged)
			version := loadDraft(t, dir).Version
			m.Update(runes("w"))
			c.edit(m)
			title, body := m.rewriteTitle.Value(), m.rewriteBody.Value()
			m.Update(ctrlS)
			if !m.rewriting || m.rewriteTitle.Value() != title || m.rewriteBody.Value() != body {
				t.Fatalf("rewriting %v title %q body %q", m.rewriting, m.rewriteTitle.Value(), m.rewriteBody.Value())
			}
			if !strings.Contains(m.notice, c.says) || !strings.Contains(m.notice, "ctrl+s") {
				t.Fatalf("notice %q", m.notice)
			}
			if d := loadDraft(t, dir); d.Version != version {
				t.Fatalf("a refused save wrote the draft")
			}
		})
	}
}

func TestRewriteEscKeepsTheTextForThatFinding(t *testing.T) {
	m, dir := editModel(t, "f-001", unchanged)
	version := loadDraft(t, dir).Version
	m.Update(runes("w"))
	typeText(m, " kept")
	m.Update(escKey)
	if m.rewriting || loadDraft(t, dir).Version != version {
		t.Fatalf("esc recorded or left the editor open")
	}
	m.Update(runes("n"))
	m.Update(runes("w"))
	if got := m.rewriteTitle.Value(); got != "Title two" {
		t.Fatalf("another finding opened on %q", got)
	}
	m.Update(escKey)
	m.Update(runes("["))
	m.Update(runes("w"))
	if got := m.rewriteTitle.Value(); got != "Title one kept" {
		t.Fatalf("reopened on %q", got)
	}
}

func TestRewriteSavedOverAnAgentEditRefusesAndKeepsTheText(t *testing.T) {
	m, dir := editModel(t, "f-001", unchanged)
	m.Update(runes("w"))
	m.Update(tabKey)
	typeText(m, " Mine.")
	agentRetitles(t, dir, "f-001", "Agent title")
	m.Update(ctrlS)
	if f := findingOf(t, dir, "f-001"); f.Title != "Agent title" || strings.Contains(f.Body, "Mine.") {
		t.Fatalf("a stale save recorded %+v", f)
	}
	if !m.rewriting || m.rewriteBody.Value() != "Body one explains the rename. Mine." {
		t.Fatalf("rewriting %v body %q", m.rewriting, m.rewriteBody.Value())
	}
	if !strings.Contains(m.notice, "the agent changed f-001") || !strings.Contains(m.notice, "your text is kept") {
		t.Fatalf("notice %q", m.notice)
	}
	if !strings.Contains(screenText(m), "Agent title") {
		t.Fatalf("the detail does not show the agent's version:\n%s", screenText(m))
	}
	// The title the human left alone now shows the agent's, and saving again writes only the body.
	if got := m.rewriteTitle.Value(); got != "Agent title" {
		t.Fatalf("the untouched title still reads %q", got)
	}
	m.Update(ctrlS)
	f := findingOf(t, dir, "f-001")
	if m.rewriting || f.Title != "Agent title" || f.Body != "Body one explains the rename. Mine." {
		t.Fatalf("rewriting %v; the second save recorded %+v", m.rewriting, f)
	}
	if _, wrote := f.History[len(f.History)-1].Changed["title"]; wrote {
		t.Fatalf("the save wrote the agent's old title back: %+v", f.History[len(f.History)-1])
	}
}

// The human fixes the title and leaves with esc; the agent then corrects the body. The reopened editor shows the
// agent's body, and the save leaves it as the agent wrote it.
func TestRewriteKeptTextTakesTheAgentsNewerUntouchedField(t *testing.T) {
	m, dir := editModel(t, "f-001", unchanged)
	m.Update(runes("w"))
	typeText(m, " fixed")
	m.Update(escKey)
	outside(t, dir, func(d *draft.Draft) error {
		d.Findings[0].Body = "The agent's corrected body."
		d.Findings[0].Rev++
		return nil
	})
	m.Update(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	m.Update(runes("w"))
	if m.rewriteTitle.Value() != "Title one fixed" || m.rewriteBody.Value() != "The agent's corrected body." {
		t.Fatalf("reopened on title %q body %q", m.rewriteTitle.Value(), m.rewriteBody.Value())
	}
	m.Update(ctrlS)
	f := findingOf(t, dir, "f-001")
	if m.rewriting || f.Title != "Title one fixed" || f.Body != "The agent's corrected body." {
		t.Fatalf("rewriting %v finding %+v", m.rewriting, f)
	}
	if _, wrote := f.History[len(f.History)-1].Changed["body"]; wrote {
		t.Fatalf("the save wrote the agent's old body back: %+v", f.History[len(f.History)-1])
	}
}

func TestRewritePollChangesNothingWhileTheEditorIsOpen(t *testing.T) {
	m, dir := editModel(t, "f-001", unchanged)
	m.Update(runes("w"))
	typeText(m, " typed")
	agentRetitles(t, dir, "f-002", "Agent title two")
	m.Update(pollMsg{})
	if !m.rewriting || m.rewriteTitle.Value() != "Title one typed" || m.version == loadDraft(t, dir).Version {
		t.Fatalf("rewriting %v title %q; the poll reloaded %v", m.rewriting, m.rewriteTitle.Value(), m.version == loadDraft(t, dir).Version)
	}
}

func TestRewriteKeptTextOnAChangedFindingSaysSo(t *testing.T) {
	m, dir := editModel(t, "f-001", unchanged)
	m.Update(runes("w"))
	typeText(m, " kept")
	m.Update(escKey)
	agentRetitles(t, dir, "f-001", "Agent title")
	m.Update(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	m.Update(runes("w"))
	if got := m.rewriteTitle.Value(); got != "Title one kept" {
		t.Fatalf("reopened on %q", got)
	}
	if !strings.Contains(m.notice, "f-001 changed since the rewrite began") {
		t.Fatalf("notice %q", m.notice)
	}
}

func TestRewriteFitsTheSmallestWindow(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"ascii":   testEnv,
		"unicode": {"NO_COLOR": "1", "LANG": "en_US.UTF-8"},
	} {
		t.Run(name, func(t *testing.T) {
			m := modelOf(t, newFixture(t), env, 60, 12)
			if err := m.openFinding("f-001"); err != nil {
				t.Fatal(err)
			}
			m.Update(runes("w"))
			m.Update(tabKey)
			typeText(m, strings.Repeat(" more words", 30))
			lines := strings.Split(screenText(m), "\n")
			if len(lines) != 12 {
				t.Fatalf("%d rows:\n%s", len(lines), strings.Join(lines, "\n"))
			}
			for _, l := range lines {
				if w := style.Width(l); w > 60 {
					t.Errorf("row is %d cells: %q", w, l)
				}
			}
			view := strings.Join(lines, "\n")
			for _, want := range []string{"Rewrite f-001", "f-001", "ctrl+s", "esc"} {
				if !strings.Contains(view, want) {
					t.Errorf("60x12 lacks %q:\n%s", want, view)
				}
			}
			if !strings.Contains(view, "words") {
				t.Errorf("the body's cursor row is not on screen:\n%s", view)
			}
		})
	}
}

func TestRewriteSurvivesTheTooSmallWindow(t *testing.T) {
	m, _ := editModel(t, "f-001", unchanged)
	m.Update(runes("w"))
	typeText(m, " one")
	m.Update(tabKey)
	typeText(m, " two")
	m.Update(tea.WindowSizeMsg{Width: 59, Height: 24})
	typeText(m, "x")
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	if !m.rewriting || m.rewriteTitle.Value() != "Title one one" || m.rewriteBody.Value() != "Body one explains the rename. two" {
		t.Fatalf("rewriting %v title %q body %q", m.rewriting, m.rewriteTitle.Value(), m.rewriteBody.Value())
	}
}

func TestRewriteKeepsADecisionTheFindingHad(t *testing.T) {
	for _, c := range []struct {
		name, disposition string
		decide            func(*draft.Draft) error
	}{
		{"accepted", draft.DispositionAccepted, accepted("f-001")},
		{"excluded", draft.DispositionExcluded, func(d *draft.Draft) error { _, err := draft.Exclude(d, "f-001", testNow); return err }},
		{"stale", draft.DispositionPending, func(d *draft.Draft) error {
			if _, err := draft.Accept(d, "f-001", "", testNow); err != nil {
				return err
			}
			d.Findings[0].Rev++
			return nil
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, dir := editModel(t, "f-001", c.decide)
			m.Update(runes("w"))
			typeText(m, " fixed")
			m.Update(ctrlS)
			if got := draft.Dispositions(loadDraft(t, dir))["f-001"]; got != c.disposition {
				t.Fatalf("disposition %s, want %s", got, c.disposition)
			}
			if !strings.Contains(m.notice, "still "+c.disposition) {
				t.Fatalf("notice %q", m.notice)
			}
		})
	}
}

func TestRewriteLeavesAnOpenNoteOpen(t *testing.T) {
	m, dir := editModel(t, "f-001", func(d *draft.Draft) error { _, err := draft.SendBack(d, "f-001", "Plainer?", testNow); return err })
	m.Update(runes("w"))
	typeText(m, " plainer")
	m.Update(ctrlS)
	if got := noteStatuses(loadDraft(t, dir)); len(got) != 1 || got[0] != "n-001 open" {
		t.Fatalf("notes %v", got)
	}
}

func TestDetailSaysTheAgentChangedTheHumansText(t *testing.T) {
	m, dir := editModel(t, "f-003", unchanged)
	m.Update(runes("w"))
	typeText(m, " mine")
	m.Update(ctrlS)
	if strings.Contains(screenText(m), "the agent changed text you wrote") {
		t.Fatal("the line shows before the agent changed anything")
	}
	outside(t, dir, func(d *draft.Draft) error {
		_, _, err := draft.Edit(d, "f-003", draft.EditInput{Title: []byte(`"The agent's title"`)}, nil, nil, draft.ByAgent, draft.Rules{}, testNow)
		return err
	})
	m.Update(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	if !strings.Contains(screenText(m), "the agent changed text you wrote") {
		t.Fatalf("no line after the agent's edit:\n%s", screenText(m))
	}
}

// A rewrite cannot land on a withdrawn finding, but the agent can edit the human's text and then withdraw the finding.
// The detail then says both, the notice under the finding's meta and the reason below it.
func TestDetailSaysTheAgentChangedTheHumansTextAndWhyItWithdrew(t *testing.T) {
	m, dir := editModel(t, "f-003", unchanged)
	m.Update(runes("w"))
	typeText(m, " mine")
	m.Update(ctrlS)
	outside(t, dir, func(d *draft.Draft) error {
		withdraw := false
		_, _, err := draft.Edit(d, "f-003", draft.EditInput{Title: []byte(`"The agent's title"`), WithdrawReason: []byte(`{"text": "Naming only."}`)}, &withdraw, nil, draft.ByAgent, draft.Rules{}, testNow)
		return err
	})
	m.Update(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	view := screenText(m)
	notice, reason := strings.Index(view, "the agent changed text you wrote"), strings.Index(view, "Naming only.")
	// Withdrawn is the finding's state, so it comes first, and the notice follows it above the evidence.
	if notice < 0 || reason < 0 || reason > notice || notice > strings.Index(view, "Why") {
		t.Fatalf("notice at %d, reason at %d:\n%s", notice, reason, view)
	}
}

// rewritePane is the editor's pane as plain text.
func rewritePane(m *Model) string { return ansi.Strip(strings.Join(m.rewriteView(), "\n")) }

// A pull request run has no proposal, so its editor keeps two fields.
func TestRewriteOnAPullRequestRunKeepsTwoFields(t *testing.T) {
	m, _ := editModel(t, "f-001", unchanged)
	m.Update(runes("w"))
	if n := len(m.rewriteInputs()); n != 2 {
		t.Fatalf("%d fields", n)
	}
	if footer := footerText(m); !strings.Contains(footer, "title/body") || strings.Contains(footer, "proposal") {
		t.Errorf("footer %q", footer)
	}
	if pane := rewritePane(m); strings.Count(pane, "proposal") != 0 {
		t.Errorf("the pane names a proposal:\n%s", pane)
	}
}

// A rewrite that cannot be written ends the review.
func TestARewriteThatCannotBeWrittenEndsTheReview(t *testing.T) {
	m, dir := editModel(t, "f-001", unchanged)
	m.Update(runes("w"))
	typeText(m, " typed")
	breakLock(t, dir)
	_, cmd := m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	wantLockFailure(t, m, cmd)
}

// review drops the clipboard's answer to ctrl+v, so the key would only delete the selection: every input turns it
// off, the rewrite editor's fields as the risk reason does.
func TestInputsTurnOffThePasteKey(t *testing.T) {
	m := newModel(t, newFixture(t))
	for name, on := range map[string]bool{
		"rewrite title": newRewriteInput(false).KeyMap.Paste.Enabled(),
		"rewrite body":  newRewriteInput(true).KeyMap.Paste.Enabled(),
		"note":          m.note.KeyMap.Paste.Enabled(),
		"message":       newConfirmation(confirmPreview(), ConfirmHeading{}, "").message.KeyMap.Paste.Enabled(),
	} {
		if on {
			t.Errorf("the %s input keeps the paste key", name)
		}
	}
}

// A pasted U+2028 or U+2029 reads as a space in a note, as in the risk reason, since a one-line reason refuses both.
func TestNoteTurnsUnicodeLineBreaksIntoSpaces(t *testing.T) {
	m := modelOf(t, newFixture(t), utf8Env, 100, 30)
	noteBox(t, m, "f-001", "")
	m.Update(tea.PasteMsg{Content: "one\u2028two\u2029three\u0085four"})
	if got := m.note.Value(); got != "one two three four" {
		t.Errorf("the note holds %q", got)
	}
}
