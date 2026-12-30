package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/secondshift-labs/loupe/internal/draft"
	"github.com/secondshift-labs/loupe/internal/mode"
	"github.com/secondshift-labs/loupe/internal/publish"
	"github.com/secondshift-labs/loupe/internal/refusal"
	"github.com/secondshift-labs/loupe/internal/render"
	"github.com/secondshift-labs/loupe/internal/style"
)

// Carried is a carry's outcome: the new round's directory, and what the carry kept and dropped
// (specs/067-review-carry-prompt).
type Carried struct {
	Dir     string
	Carried draft.Carried
}

type carryDone struct {
	carried Carried
	err     error
}

// offerCarry opens the offer for a publish refusal that a carry answers, and reports whether it did.
func (m *Model) offerCarry(err error) bool {
	if m.cfg.Carry == nil {
		return false
	}
	head, ok := publish.CarryHead(m.target, err)
	if !ok {
		return false
	}
	m.carryHead, m.view = head, viewCarry
	return true
}

func (m *Model) updateCarry(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "y":
		done, result := make(chan struct{}), &carryDone{}
		ctx, cancel := context.WithCancel(context.Background())
		m.carrying, m.carryEnded, m.carryResult, m.carryCancel, m.carryCanceled, m.view = true, done, result, cancel, false, viewPublishing
		m.say(style.Dim, "carrying the draft to "+render.ShortSHA(m.carryHead)+"...")
		carry, head := m.cfg.Carry, m.carryHead
		return func() tea.Msg {
			defer cancel()
			result.carried, result.err = carry(ctx, head)
			close(done)
			return *result
		}
	case "n", "esc":
		m.view = viewList
		m.say(style.Dim, strings.TrimSpace(m.glyphs.Canceled+" carry canceled; nothing changed"))
	}
	return nil
}

// cancelCarry ends a carry stalled on the network. A carry that already created its round still ends as carried.
func (m *Model) cancelCarry() {
	if m.carryCancel != nil && !m.carryCanceled {
		m.carryCancel()
		m.carryCanceled = true
		m.say(style.Dim, "canceling the carry...")
	}
}

// carryFinished shows the carried round, or the refusal over the round review was on.
func (m *Model) carryFinished(msg carryDone) tea.Cmd {
	m.carrying, m.view = false, viewList
	// Only the cancel itself reads as one; any other failure after ctrl+c still ends review or shows its refusal.
	if errors.Is(msg.err, context.Canceled) {
		m.say(style.Dim, strings.TrimSpace(m.glyphs.Canceled+" carry canceled; nothing changed"))
		changed, err := m.reload()
		if changed != "" {
			m.notice += "; " + changed
		}
		return m.fail(err)
	}
	if msg.err != nil {
		var r *refusal.Error
		if !errors.As(msg.err, &r) {
			return m.fail(msg.err)
		}
		m.say(style.Warn, refusalNotice(r))
		changed, err := m.reload()
		if changed != "" {
			m.notice += "; " + changed
		}
		return m.fail(err)
	}
	was := m.target.PRState
	if err := m.enterRound(msg.carried.Dir); err != nil {
		return m.fail(err)
	}
	kind, text := carriedNotice(fmt.Sprintf("%s@%d", m.ref(), m.target.Round), m.target.HeadSHA, msg.carried.Carried)
	// publish.ClosedSince never warns about a round captured closed, so this is where the human learns of the close.
	if was != "closed" && m.target.PRState == "closed" {
		kind, text = style.Warn, text+"; the pull request is closed"
	}
	m.say(kind, text)
	return nil
}

// enterRound shows the round in dir in place of the one review opened on, at its first pending finding.
func (m *Model) enterRound(dir string) error {
	target, parsed, d, err := loadRun(dir)
	if err != nil {
		return err
	}
	m.cfg.Dir, m.target, m.diff = dir, target, parsed
	m.ui, m.rules = uiFor(target), mode.Of(target).Rules()
	m.setDraft(d)
	m.cursor = initialCursor(d, m.order)
	m.openID, m.tokensKey, m.tokens, m.fileLines = "", "", nil, nil
	// The last check read the old round's pull request state, so the next one decides the tag, and a later move is
	// news again.
	m.live, m.prPending = liveState{}, ""
	delete(m.prNoticed, "head moved")
	return m.layout()
}

// carriedNotice names the new round by the reference a waiting agent needs, and counts what the human has to look at
// again. It warns while anything does.
func carriedNotice(ref, head string, c draft.Carried) (style.Kind, string) {
	var counts []string
	if n := len(c.Redecide); n > 0 {
		counts = append(counts, fmt.Sprintf("%d to decide again", n))
	}
	if n := len(c.Moved); n > 0 {
		counts = append(counts, fmt.Sprintf("%d moved", n))
	}
	if !c.Same {
		counts = append(counts, "verdict and risk cleared")
	}
	if n := len(c.Recheck); n > 0 {
		counts = append(counts, fmt.Sprintf("%d %s to recheck: loupe assess", n, plural(n, "assessment")))
	}
	text := fmt.Sprintf("carried to %s at %s", ref, render.ShortSHA(head))
	if len(counts) > 0 {
		text += ": " + strings.Join(counts, ", ")
	}
	kind := style.Good
	if len(c.Redecide) > 0 || len(c.Recheck) > 0 || !c.Same {
		kind = style.Warn
	}
	return kind, text
}

func (m *Model) carryKeys() []string {
	return m.keys(
		style.KeyGroup{{Key: "y", Verb: "carry", Role: style.RoleRequired}, {Key: "n/esc", Verb: "keep this round"}},
		style.KeyGroup{{Key: "ctrl+c", Verb: "quit", Role: style.RoleHelp}},
	)
}

// carryView is the offer: why this round cannot be published, and what y does instead. It is a box, since the human
// chooses in it.
func (m *Model) carryView() string {
	footer := m.carryKeys()
	height := m.bodyRows(len(footer))
	inner, rows := style.PaneInner(m.width, height)
	from, to, round := render.ShortSHA(m.target.HeadSHA), render.ShortSHA(m.carryHead), m.target.Round
	full := []carryPara{
		{m.styles.Warn.Render, fmt.Sprintf("The pull request's head moved from %s to %s, and %s is no longer in its history, so round %d cannot be published.", from, to, from, round)},
		{m.styles.Text().Render, fmt.Sprintf("y carries this draft to %s as the next round. A decision stays where the code under it is the same, and moves with it. An accepted finding whose code changed, and any finding whose lines left the diff, comes back to decide again. Nothing is sent until you publish again.", to)},
		{m.styles.Secondary().Render, fmt.Sprintf("n keeps round %d as it is.", round)},
	}
	// A short window drops the n line first, which the footer also names, then the blank rows, then shortens the rest.
	short := []carryPara{
		{m.styles.Warn.Render, fmt.Sprintf("Head moved from %s to %s. Round %d cannot be published.", from, to, round)},
		{m.styles.Text().Render, fmt.Sprintf("y carries the draft to %s as a new round and sends nothing. Decisions on unchanged code stay. Accepted findings on changed code, and any whose lines left, come back.", to)},
	}
	lines := m.carryLines(full, inner, true)
	if len(lines) > rows {
		lines = m.carryLines(full[:2], inner, true)
	}
	if len(lines) > rows {
		lines = m.carryLines(full[:2], inner, false)
	}
	if len(lines) > rows {
		lines = m.carryLines(short, inner, false)
	}
	if len(lines) > rows {
		lines = lines[:rows]
	}
	body := m.styles.Pane(style.Pane{Width: m.width, Height: min(height, len(lines)+style.PaneRows), Lines: lines,
		Titles: style.PaneTitles{TopLeft: "Head moved"}, Focus: true})
	return m.shell(body, footer)
}

type carryPara struct {
	render func(...string) string
	text   string
}

// carryLines wraps the offer's paragraphs to width, with a blank row between them when spaced.
func (m *Model) carryLines(paras []carryPara, width int, spaced bool) []string {
	var lines []string
	for i, p := range paras {
		if spaced && i > 0 {
			lines = append(lines, "")
		}
		for _, l := range strings.Split(m.styles.Wrap(render.ForDisplay(p.text), width, ""), "\n") {
			lines = append(lines, p.render(l))
		}
	}
	return lines
}
