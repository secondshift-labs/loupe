package tui

import (
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"

	"github.com/secondshift-labs/loupe/internal/draft"
)

// riskFixture is newFixture with the agent's risk: high, with two reasons.
func riskFixture(t *testing.T) string {
	t.Helper()
	dir := newFixture(t)
	outside(t, dir, func(d *draft.Draft) error {
		d.Verdict, d.Lenses = "request-changes", []string{"security"}
		d.Risk = &draft.Risk{Tier: draft.RiskHigh, Reasons: []string{"Changes how code is deployed", "Touches the signing token"}}
		return nil
	})
	return dir
}

func TestRiskEditorChangesTheTier(t *testing.T) {
	dir := riskFixture(t)
	m := newModel(t, dir)
	pressKeys(t, m, "r")
	if !m.riskEditing {
		t.Fatal("r did not open the risk editor")
	}
	pressKeys(t, m, "right", "tab")
	typeText(m, "Docs only")
	pressKeys(t, m, "enter")
	if m.riskEditing {
		t.Fatalf("the editor stayed open after a save: %q", m.notice)
	}
	d := loadDraft(t, dir)
	want := &draft.Risk{Tier: draft.RiskMedium, Reasons: []string{"Docs only", "Changes how code is deployed", "Touches the signing token"}}
	if !reflect.DeepEqual(d.Risk, want) || d.HumanRiskReason != "Docs only" {
		t.Fatalf("risk %#v mark %q", d.Risk, d.HumanRiskReason)
	}
	if d.Summary != "Two issues to look at." || d.Verdict != "request-changes" || !reflect.DeepEqual(d.Lenses, []string{"security"}) {
		t.Fatalf("the rest of the summary changed: %q %q %#v", d.Summary, d.Verdict, d.Lenses)
	}
	if !strings.Contains(m.notice, "risk is now medium") {
		t.Fatalf("notice %q", m.notice)
	}
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "risk    medium") {
		t.Fatalf("the summary pane does not show the new tier:\n%s", view)
	}
}

func TestRiskEditorAddsAVerdictWhereThereWasNone(t *testing.T) {
	dir := newFixture(t)
	m := newModel(t, dir)
	pressKeys(t, m, "r")
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "[none]") {
		t.Fatalf("the editor did not open on none:\n%s", view)
	}
	pressKeys(t, m, "left", "tab")
	typeText(m, "Not checked yet")
	pressKeys(t, m, "enter")
	if d := loadDraft(t, dir); !reflect.DeepEqual(d.Risk, &draft.Risk{Tier: draft.RiskUnknown, Reasons: []string{"Not checked yet"}}) {
		t.Fatalf("risk %#v", d.Risk)
	}
}

func TestRiskEditorClearsTheRisk(t *testing.T) {
	dir := riskFixture(t)
	m := newModel(t, dir)
	pressKeys(t, m, "r", "left", "enter")
	if d := loadDraft(t, dir); d.Risk != nil {
		t.Fatalf("risk %#v", d.Risk)
	}
	if !strings.Contains(m.notice, "risk cleared") {
		t.Fatalf("notice %q", m.notice)
	}
}

func TestRiskEditorEscWritesNothing(t *testing.T) {
	dir := riskFixture(t)
	m := newModel(t, dir)
	before := loadDraft(t, dir).Version
	pressKeys(t, m, "r", "right", "tab")
	typeText(m, "mine")
	pressKeys(t, m, "esc")
	if m.riskEditing || loadDraft(t, dir).Version != before {
		t.Fatalf("esc: editing %v, version %d from %d", m.riskEditing, loadDraft(t, dir).Version, before)
	}
	pressKeys(t, m, "r", "enter")
	if m.riskEditing || loadDraft(t, dir).Version != before {
		t.Fatalf("a save with no change wrote: editing %v, version %d from %d", m.riskEditing, loadDraft(t, dir).Version, before)
	}
}

func TestRiskEditorSavesTheHumansReasonFirstAndMarksIt(t *testing.T) {
	dir := riskFixture(t)
	m := newModel(t, dir)
	pressKeys(t, m, "r", "right", "tab")
	// q and ? type into the reason rather than quit or open help.
	typeText(m, "Only docs? q")
	pressKeys(t, m, "enter")
	d := loadDraft(t, dir)
	if d.Risk.Tier != draft.RiskMedium || !reflect.DeepEqual(d.Risk.Reasons, []string{"Only docs? q", "Changes how code is deployed", "Touches the signing token"}) ||
		d.HumanRiskReason != "Only docs? q" {
		t.Fatalf("risk %#v mark %q", d.Risk, d.HumanRiskReason)
	}
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "| you     * Only docs? q") {
		t.Fatalf("the human's reason is not marked:\n%s", view)
	}
	if strings.Contains(view, "you     * Changes how code") {
		t.Fatalf("an agent's reason is marked:\n%s", view)
	}

	// Reopening fills in the human's reason, and emptying it takes it out.
	pressKeys(t, m, "r")
	if got := m.riskReason.Value(); got != "Only docs? q" {
		t.Fatalf("the reason field holds %q", got)
	}
	pressKeys(t, m, "tab")
	update(t, m, tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	pressKeys(t, m, "enter")
	d = loadDraft(t, dir)
	if !reflect.DeepEqual(d.Risk.Reasons, []string{"Changes how code is deployed", "Touches the signing token"}) || d.HumanRiskReason != "" {
		t.Fatalf("emptying: risk %#v mark %q", d.Risk, d.HumanRiskReason)
	}
}

func TestRiskEditorTurnsAPastedLineBreakIntoASpace(t *testing.T) {
	dir := riskFixture(t)
	m := newModel(t, dir)
	pressKeys(t, m, "r", "tab")
	update(t, m, tea.PasteMsg{Content: "one\ntwo"})
	pressKeys(t, m, "enter")
	if d := loadDraft(t, dir); d.HumanRiskReason != "one two" {
		t.Fatalf("mark %q", d.HumanRiskReason)
	}
}

// A refusal leaves the editor open with what the human picked and typed, so nothing is lost.
func TestRiskEditorKeepsTheTextOnARefusal(t *testing.T) {
	dir := riskFixture(t)
	m := newModel(t, dir)
	before := loadDraft(t, dir).Version
	pressKeys(t, m, "r", "tab")
	typeText(m, "see f-001")
	pressKeys(t, m, "enter")
	if !m.riskEditing || m.riskReason.Value() != "see f-001" || loadDraft(t, dir).Version != before {
		t.Fatalf("editing %v text %q version %d", m.riskEditing, m.riskReason.Value(), loadDraft(t, dir).Version)
	}
	if !strings.Contains(m.notice, "f-001") {
		t.Fatalf("notice %q", m.notice)
	}
	pressKeys(t, m, "tab", "left", "enter")
	if !m.riskEditing || !strings.Contains(m.notice, "needs a tier") {
		t.Fatalf("none with a reason: editing %v notice %q", m.riskEditing, m.notice)
	}
}

func TestRiskEditorRefusesWhenTheRiskChangedSinceItOpened(t *testing.T) {
	dir := riskFixture(t)
	m := newModel(t, dir)
	pressKeys(t, m, "r", "right", "tab")
	typeText(m, "mine")
	outside(t, dir, func(d *draft.Draft) error {
		d.Risk = &draft.Risk{Tier: draft.RiskUnknown}
		return nil
	})
	pressKeys(t, m, "enter")
	if d := loadDraft(t, dir); d.Risk.Tier != draft.RiskUnknown || d.HumanRiskReason != "" {
		t.Fatalf("the save overwrote the agent: %#v", d.Risk)
	}
	if !m.riskEditing || m.riskReason.Value() != "mine" || !strings.Contains(m.notice, "risk changed to unknown since it was displayed") {
		t.Fatalf("editing %v text %q notice %q", m.riskEditing, m.riskReason.Value(), m.notice)
	}
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "risk    unknown") {
		t.Fatalf("the overview does not show the risk as it now is:\n%s", view)
	}
	// The second save stands on the risk now shown.
	pressKeys(t, m, "enter")
	if d := loadDraft(t, dir); d.Risk.Tier != draft.RiskMedium || d.HumanRiskReason != "mine" {
		t.Fatalf("the second save: %#v mark %q", d.Risk, d.HumanRiskReason)
	}
}

func TestRiskEditorIgnoresAChangeElsewhere(t *testing.T) {
	dir := riskFixture(t)
	m := newModel(t, dir)
	pressKeys(t, m, "r", "right", "tab")
	typeText(m, "why")
	outside(t, dir, func(d *draft.Draft) error {
		d.Summary = "Reworded by the agent."
		return nil
	})
	pressKeys(t, m, "enter")
	if d := loadDraft(t, dir); d.Risk.Tier != draft.RiskMedium || d.Summary != "Reworded by the agent." {
		t.Fatalf("risk %#v summary %q", d.Risk, d.Summary)
	}
}

// The picked tier is bracketed, so it reads without color, and the pane names the field with the keys.
func TestRiskEditorReadsWithoutColor(t *testing.T) {
	m := modelOf(t, riskFixture(t), utf8Env, 100, 40)
	pressKeys(t, m, "r")
	view := m.View().Content
	if view != ansi.Strip(view) {
		t.Fatal("NO_COLOR output carries escape sequences")
	}
	for _, want := range []string{"Risk", "[high]", " medium ", " low ", " unknown ", " none ", "tier", "enter save", "esc cancel"} {
		if !strings.Contains(view, want) {
			t.Fatalf("%q missing:\n%s", want, view)
		}
	}
	pressKeys(t, m, "tab")
	if view := m.View().Content; !strings.Contains(view, "reason") {
		t.Fatalf("the pane does not name the reason field:\n%s", view)
	}
}

// At the smallest window review draws, the editor still shows both fields.
func TestRiskEditorFitsTheSmallestWindow(t *testing.T) {
	m := modelOf(t, riskFixture(t), utf8Env, minWidth, minHeight)
	pressKeys(t, m, "r")
	view := m.View().Content
	lines := strings.Split(view, "\n")
	if len(lines) > minHeight {
		t.Fatalf("%d rows, want at most %d:\n%s", len(lines), minHeight, view)
	}
	for _, l := range lines {
		if w := ansi.StringWidth(l); w > minWidth {
			t.Fatalf("a row is %d wide:\n%s", w, view)
		}
	}
	if !strings.Contains(view, "[high]") || !strings.Contains(view, "Risk") {
		t.Fatalf("the editor is not drawn:\n%s", view)
	}
}

func TestRiskKeyIsInTheOverviewHelpOfBothModes(t *testing.T) {
	for name, m := range map[string]*Model{"pr": newModel(t, riskFixture(t))} {
		pressKeys(t, m, "?")
		if help := ansi.Strip(m.View().Content); !strings.Contains(help, "edit the risk verdict") {
			t.Fatalf("%s: help lacks r:\n%s", name, help)
		}
	}
	m, _ := applyModel(t, "Claude")
	pressKeys(t, m, "?")
	if help := ansi.Strip(m.View().Content); !strings.Contains(help, "edit the risk verdict") {
		t.Fatalf("local: help lacks r:\n%s", help)
	}
}

// A local run shows the risk too, so it gets the editor.
func TestRiskEditorWorksOnALocalRun(t *testing.T) {
	m, dir := applyModel(t, "Claude")
	m.view = viewList
	pressKeys(t, m, "r", "right", "right", "tab")
	typeText(m, "why")
	pressKeys(t, m, "enter")
	if d := loadDraft(t, dir); d.Risk == nil || d.Risk.Tier != draft.RiskMedium {
		t.Fatalf("risk %#v", d.Risk)
	}
}

// The finding detail keeps r for resolving a note.
func TestRiskKeyDoesNotOpenTheEditorInTheDetail(t *testing.T) {
	m := newModel(t, riskFixture(t))
	mustOpenFinding(t, m, "f-001")
	pressKeys(t, m, "r")
	if m.riskEditing {
		t.Fatal("r opened the risk editor in the detail")
	}
}

// In color the human's reason leads with the author chip a note thread gives them, not the bare word.
func TestRiskReasonCarriesTheYouChipInColor(t *testing.T) {
	dir := riskFixture(t)
	outside(t, dir, func(d *draft.Draft) error { return draft.SetHumanRisk(d, draft.RiskLow, "Only docs", "fix") })
	m := modelOf(t, dir, utf8Env, 100, 40)
	m.styles.Color = true
	view := m.View().Content
	if !strings.Contains(view, m.styles.Speaker("you", true)) {
		t.Fatalf("the reason does not carry the you chip:\n%s", view)
	}
	if !strings.Contains(ansi.Strip(view), " you    • Only docs") {
		t.Fatalf("the chip is not in the label column:\n%s", ansi.Strip(view))
	}
}

func TestRiskEditorRefusesWhenTheAgentAddedARiskSinceItOpened(t *testing.T) {
	dir := newFixture(t)
	m := newModel(t, dir)
	pressKeys(t, m, "r", "right")
	outside(t, dir, func(d *draft.Draft) error {
		d.Risk = &draft.Risk{Tier: draft.RiskUnknown}
		return nil
	})
	pressKeys(t, m, "enter")
	if d := loadDraft(t, dir); d.Risk.Tier != draft.RiskUnknown || !m.riskEditing {
		t.Fatalf("risk %#v editing %v", d.Risk, m.riskEditing)
	}
}

func TestRiskEditorEndsReviewOnALockFailure(t *testing.T) {
	dir := riskFixture(t)
	m := newModel(t, dir)
	pressKeys(t, m, "r", "right")
	breakLock(t, dir)
	_, cmd := m.Update(keyOf("enter"))
	wantLockFailure(t, m, cmd)
}

// An agent write between opening and saving can reorder the list. The selection stays on the finding it was on, and a
// save that changes nothing says nothing.
func TestRiskEditorKeepsTheSelectionAndSaysNothingForNoChange(t *testing.T) {
	dir := riskFixture(t)
	m := newModel(t, dir)
	pressKeys(t, m, "down")
	selected := m.order[m.cursor].ID
	pressKeys(t, m, "r")
	outside(t, dir, func(d *draft.Draft) error {
		_, err := draft.Add(d, []draft.FindingInput{{Title: "New blocker", Body: "b", General: true, Label: "issue", Blocking: true}}, m.diff, draft.Rules{}, draft.ByAgent, testNow)
		return err
	})
	pressKeys(t, m, "enter")
	if got := m.order[m.cursor].ID; got != selected {
		t.Fatalf("the selection moved from %s to %s", selected, got)
	}
	if strings.Contains(m.notice, "risk is now") {
		t.Fatalf("a save with no change says %q", m.notice)
	}
	// The editor holds the poll, so the save is where the human learns what the agent did meanwhile.
	if !strings.Contains(m.notice, "f-004 filed") {
		t.Fatalf("the save does not name the finding the agent filed: %q", m.notice)
	}
}

func TestRiskEditorNamesTheAgentsOtherWritesOnASaveAndARefusal(t *testing.T) {
	dir := riskFixture(t)
	m := newModel(t, dir)
	pressKeys(t, m, "r", "right", "tab")
	typeText(m, "why")
	outside(t, dir, func(d *draft.Draft) error {
		d.Summary = "Reworded by the agent."
		return nil
	})
	pressKeys(t, m, "enter")
	if !strings.Contains(m.notice, "risk is now not-high; summary changed") {
		t.Fatalf("save notice %q", m.notice)
	}
	pressKeys(t, m, "r", "right")
	outside(t, dir, func(d *draft.Draft) error {
		d.Risk.Tier, d.Summary = draft.RiskUnknown, "Reworded again."
		return nil
	})
	pressKeys(t, m, "enter")
	if !strings.Contains(m.notice, "risk changed to unknown") || !strings.Contains(m.notice, "summary changed") {
		t.Fatalf("refusal notice %q", m.notice)
	}
}

// The reason is one row however long the text, and follows the window's width.
func TestRiskReasonStaysOneRowAndFollowsTheWidth(t *testing.T) {
	dir := riskFixture(t)
	outside(t, dir, func(d *draft.Draft) error {
		return draft.SetHumanRisk(d, draft.RiskHigh, strings.Repeat("long reason ", 12), "fix")
	})
	m := modelOf(t, dir, utf8Env, 60, 30)
	pressKeys(t, m, "r")
	if h := m.riskReason.Height(); h != 1 {
		t.Fatalf("the reason is %d rows", h)
	}
	update(t, m, tea.WindowSizeMsg{Width: 100, Height: 30})
	if w, want := m.riskReason.Width(), 100-4; w != want {
		t.Fatalf("the reason is %d wide after the resize, want %d", w, want)
	}
}

// The reason is one line, so every kind of pasted line break becomes a space, as FR-003 says.
func TestRiskReasonTurnsUnicodeLineBreaksIntoSpaces(t *testing.T) {
	dir := riskFixture(t)
	m := newModel(t, dir)
	pressKeys(t, m, "r", "tab")
	update(t, m, tea.PasteMsg{Content: "one\u2028two\u0085three\u2029four"})
	pressKeys(t, m, "enter")
	if d := loadDraft(t, dir); d.HumanRiskReason != "one two three four" {
		t.Fatalf("mark %q, notice %q", d.HumanRiskReason, m.notice)
	}
}

// review never routes the clipboard's answer back to the input, so ctrl+v would only delete the selection. The
// terminal's own paste still works.
func TestRiskReasonCtrlVDeletesNothing(t *testing.T) {
	m := newModel(t, riskFixture(t))
	pressKeys(t, m, "r", "tab")
	typeText(m, "abc")
	update(t, m, tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift})
	update(t, m, tea.KeyPressMsg{Code: 'v', Mod: tea.ModCtrl})
	if got := m.riskReason.Value(); got != "abc" {
		t.Fatalf("the reason is %q", got)
	}
}

// A stored reason wider than the field shows the row its caret is on once the reason has the keys.
func TestRiskReasonShowsItsCaretRow(t *testing.T) {
	dir := riskFixture(t)
	outside(t, dir, func(d *draft.Draft) error {
		return draft.SetHumanRisk(d, draft.RiskHigh, strings.Repeat("word ", 20)+"tail", "fix")
	})
	m := modelOf(t, dir, utf8Env, 60, 30)
	pressKeys(t, m, "r", "tab")
	view := m.View().Content
	if editor := view[strings.Index(view, "─ Risk "):]; !strings.Contains(editor, "tail") {
		t.Fatalf("the caret's row is not shown:\n%s", view)
	}
}

func TestRiskEditorEscClearsItsRefusal(t *testing.T) {
	m := newModel(t, riskFixture(t))
	pressKeys(t, m, "r", "tab")
	typeText(m, "see f-001")
	pressKeys(t, m, "enter", "esc")
	if m.notice != "" {
		t.Fatalf("notice %q", m.notice)
	}
}

// An unchanged save after a stale one closes the editor, and the stale notice, whose fix speaks of it, goes with it.
func TestRiskEditorUnchangedSaveClearsAStaleNotice(t *testing.T) {
	dir := riskFixture(t)
	m := newModel(t, dir)
	pressKeys(t, m, "r")
	outside(t, dir, func(d *draft.Draft) error {
		d.Risk.Reasons = []string{"Touches the signing token", "Changes how code is deployed"}
		return nil
	})
	pressKeys(t, m, "enter")
	if !strings.Contains(m.notice, "changed") {
		t.Fatalf("notice %q", m.notice)
	}
	pressKeys(t, m, "enter")
	if m.riskEditing || m.notice != "" {
		t.Fatalf("editing %v notice %q", m.riskEditing, m.notice)
	}
}

// A bad reason the agent left is not the human's to edit here, so the fix also names the command that replaces it.
func TestRiskEditorPointsABadAgentReasonAtSummary(t *testing.T) {
	dir := riskFixture(t)
	d := loadDraft(t, dir)
	d.Risk.Reasons = []string{"see f-001"}
	writeDraftAsIs(t, dir, d)
	m := newModel(t, dir)
	pressKeys(t, m, "r", "enter")
	if !m.riskEditing || !strings.Contains(m.notice, "loupe summary --run "+m.runRef()+" --by human --from -") {
		t.Fatalf("editing %v notice %q", m.riskEditing, m.notice)
	}
}

// Reason text starts after the label column, so an agent's reason that reads like the mark cannot sit where the mark
// does, with or without color.
func TestRiskMarkCannotBeWrittenByAReason(t *testing.T) {
	dir := riskFixture(t)
	outside(t, dir, func(d *draft.Draft) error {
		d.Risk.Reasons = []string{"you · I checked this myself", "Changes how code is deployed (human)"}
		return nil
	})
	m := newModel(t, dir)
	view := ansi.Strip(m.View().Content)
	if strings.Contains(view, "| you ") {
		t.Fatalf("an agent's reason draws the mark:\n%s", view)
	}
}

// The overview's footer names r, so the human learns the risk can be edited without opening help.
func TestRiskKeyIsInTheOverviewFooterOfBothModes(t *testing.T) {
	pr := modelOf(t, riskFixture(t), utf8Env, 80, 30)
	local := modelOf(t, func() string { _, dir := applyModel(t, "Claude"); return dir }(), utf8Env, 80, 30)
	local.view = viewList
	for name, m := range map[string]*Model{"pr": pr, "local": local} {
		if footer := ansi.Strip(strings.Join(m.listFooter(), "\n")); !strings.Contains(footer, "r risk") {
			t.Fatalf("%s: the footer lacks r:\n%s", name, footer)
		}
	}
}

// Below 80 columns r would add a footer row, which the smallest window cannot spare, so only help lists it there.
func TestRiskKeyLeavesTheNarrowFooter(t *testing.T) {
	m := modelOf(t, riskFixture(t), utf8Env, 79, 30)
	if footer := ansi.Strip(strings.Join(m.listFooter(), "\n")); strings.Contains(footer, "r risk") {
		t.Fatalf("the footer names r at 79 columns:\n%s", footer)
	}
}

// Each tier is drawn in its gauge's color, so the editor teaches what the published gauge shows; the pick is bold.
func TestRiskEditorDrawsEachTierInItsGaugeColor(t *testing.T) {
	m := modelOf(t, riskFixture(t), map[string]string{"LANG": "en_US.UTF-8"}, 100, 40)
	m.styles.SetColorProfile(colorprofile.TrueColor)
	m.styles.Color = true
	pressKeys(t, m, "r")
	view := m.View().Content
	if m.styles.Good.Render("x") == m.styles.Bad.Render("x") {
		t.Fatal("the palette draws good and bad alike")
	}
	for _, want := range []string{
		m.styles.Emphasis(m.styles.Bad).Render("[high]"),
		m.styles.Warn.Render(" medium "),
		m.styles.Good.Render(" low "),
		m.styles.Overlay().Render(" unknown "),
		m.styles.Overlay().Render(" none "),
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("%q is not drawn in its color:\n%q", ansi.Strip(want), view)
		}
	}
	pressKeys(t, m, "right")
	if view := m.View().Content; !strings.Contains(view, m.styles.Emphasis(m.styles.Warn).Render("[medium]")) || !strings.Contains(view, m.styles.Bad.Render(" high ")) {
		t.Fatalf("the pick did not move its color:\n%q", view)
	}
}

func TestRiskEditorRefusesANewTierWithoutAReason(t *testing.T) {
	for tier, moves := range map[string][]string{"medium": {"right"}, "low": {"right", "right"}} {
		t.Run(tier, func(t *testing.T) {
			dir := riskFixture(t)
			m := newModel(t, dir)
			before := loadDraft(t, dir).Version
			pressKeys(t, m, "r")
			pressKeys(t, m, moves...)
			pressKeys(t, m, "enter")
			if !m.riskEditing || loadDraft(t, dir).Version != before || !strings.Contains(m.notice, "reason") {
				t.Fatalf("editing %v version %d notice %q", m.riskEditing, loadDraft(t, dir).Version, m.notice)
			}
			if view := ansi.Strip(m.View().Content); !strings.Contains(view, "["+tier+"]") {
				t.Fatalf("the refusal moved the pick off %s:\n%s", tier, view)
			}
		})
	}
}

// The reason's placeholder says when the picked tier needs it, so the refusal is no surprise.
func TestRiskReasonPlaceholderSaysWhenItIsRequired(t *testing.T) {
	m := newModel(t, riskFixture(t))
	pressKeys(t, m, "r")
	if view := ansi.Strip(m.View().Content); strings.Contains(view, "required") {
		t.Fatalf("the stored tier asks for a reason:\n%s", view)
	}
	pressKeys(t, m, "right")
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "your reason, required for a new tier") {
		t.Fatalf("a new tier does not ask for a reason:\n%s", view)
	}
}

// low replaces not-high, so the editor offers the three tiers in order and no not-high.
func TestRiskEditorOffersThreeTiers(t *testing.T) {
	m := modelOf(t, riskFixture(t), utf8Env, 100, 40)
	pressKeys(t, m, "r")
	view := m.View().Content
	if !strings.Contains(view, "[high]  medium   low   unknown   none") || strings.Contains(view, "not-high") {
		t.Fatalf("the tiers are not high, medium, low, unknown and none:\n%s", view)
	}
}
