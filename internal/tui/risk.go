package tui

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/secondshift-labs/loupe/internal/draft"
	"github.com/secondshift-labs/loupe/internal/refusal"
	"github.com/secondshift-labs/loupe/internal/style"
)

// riskChoices are the editor's tiers in order, then "" for none, which clears the risk.
var riskChoices = append(slices.Clone(draft.RiskTiers), "")

// riskShown is the risk and the human's reason as the editor opened on them. A save refuses once the stored ones
// differ, so the human never overwrites a risk they have not seen.
type riskShown struct {
	risk   *draft.Risk
	reason string
}

func riskShownOf(d *draft.Draft) riskShown {
	return riskShown{risk: d.Risk, reason: draft.HumanReason(d)}
}

func (a riskShown) same(b riskShown) bool {
	if (a.risk == nil) != (b.risk == nil) || a.reason != b.reason {
		return false
	}
	return a.risk == nil || (a.risk.Tier == b.risk.Tier && slices.Equal(a.risk.Reasons, b.risk.Reasons))
}

func riskChoiceText(tier string) string {
	if tier == "" {
		return "none"
	}
	return tier
}

// openRisk opens the risk editor on the draft's risk, with the tier picked and the human's own reason filled in.
func (m *Model) openRisk() tea.Cmd {
	m.riskEditing, m.notice = true, ""
	m.riskOpened = riskShownOf(m.draft)
	m.riskPick = len(riskChoices) - 1
	if m.draft.Risk != nil {
		m.riskPick = max(0, slices.Index(riskChoices, m.draft.Risk.Tier))
	}
	m.riskReason = newRewriteInput(false)
	// review drops the clipboard's answer to ctrl+v, so the key would only delete the selection.
	m.riskReason.KeyMap.Paste.SetEnabled(false)
	// Sized before the text goes in, which sets the height the text wraps to.
	m.sizeRisk()
	m.riskReason.SetValue(m.riskOpened.reason)
	m.placeRiskPrompt()
	return m.focusRisk(false)
}

func (m *Model) focusRisk(reason bool) tea.Cmd {
	m.riskOnReason = reason
	if reason {
		cmd := m.riskReason.Focus()
		m.sizeRisk()
		return cmd
	}
	m.riskReason.Blur()
	return nil
}

// closeRisk closes the editor and its notice: a refusal's fix speaks of the editor.
func (m *Model) closeRisk() {
	m.riskEditing, m.notice = false, ""
	m.riskReason.Blur()
}

// riskTyping reports whether keys go into the reason, which keeps what was typed.
func (m *Model) riskTyping() bool { return m.riskEditing && m.riskOnReason }

// updateRisk drives the editor. On the reason, every key it does not name types, so q and ? stay in the text.
func (m *Model) updateRisk(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		m.closeRisk()
		return nil
	case "enter":
		return m.saveRisk()
	case "tab", "shift+tab":
		return m.focusRisk(!m.riskOnReason)
	}
	if m.riskOnReason {
		return m.typeRisk(msg)
	}
	switch msg.String() {
	case "left", "h":
		m.riskPick = (m.riskPick + len(riskChoices) - 1) % len(riskChoices)
	case "right", "l":
		m.riskPick = (m.riskPick + 1) % len(riskChoices)
	}
	m.placeRiskPrompt()
	return nil
}

// placeRiskPrompt says in the empty reason whether the picked tier needs it: a new tier does, since the agent's
// reasons explain the agent's tier.
func (m *Model) placeRiskPrompt() {
	tier, opened := riskChoices[m.riskPick], m.riskOpened.risk
	m.riskReason.Placeholder = "your reason, if you like"
	if tier != "" && (opened == nil || opened.Tier != tier) {
		m.riskReason.Placeholder = "your reason, required for a new tier"
	}
}

// typeRisk routes a keystroke or a paste into the reason. A reason is one line, so a line break becomes a space.
func (m *Model) typeRisk(msg tea.Msg) tea.Cmd {
	msg, _ = normalizeInput(unicodeBreaks(msg), " ")
	var cmd tea.Cmd
	m.riskReason, cmd = m.riskReason.Update(msg)
	m.sizeRisk()
	return cmd
}

// unicodeBreaks turns the line breaks normalizeInput leaves, which a reason refuses, into spaces.
func unicodeBreaks(msg tea.Msg) tea.Msg {
	spaced := strings.NewReplacer("\u0085", " ", "\u2028", " ", "\u2029", " ")
	switch input := msg.(type) {
	case tea.KeyPressMsg:
		input.Text = spaced.Replace(input.Text)
		return input
	case tea.PasteMsg:
		input.Content = spaced.Replace(input.Content)
		return input
	}
	return msg
}

// saveRisk records the tier and the reason as the human's. A refusal leaves the editor open with what they picked
// and typed, over the draft as it now is.
func (m *Model) saveRisk() tea.Cmd {
	tier, reason, opened := riskChoices[m.riskPick], m.riskReason.Value(), m.riskOpened
	changed := false
	d, err := draft.Mutate(m.cfg.Dir, "review", nil, m.cfg.Getenv, func(d *draft.Draft) error {
		if now := riskShownOf(d); !opened.same(now) {
			// The tier is named because a small window gives the notice the summary's rows, which would show it.
			tier := ""
			if now.risk != nil {
				tier = now.risk.Tier
			}
			return refusal.New(refusal.Version, fmt.Sprintf("the risk changed to %s since it was displayed; nothing was saved", riskChoiceText(tier)),
				"your pick and text are kept; save again to replace it")
		}
		err := draft.SetHumanRisk(d, tier, reason, "loupe summary --run "+m.runRef()+" --by human --from -")
		changed = err == nil
		return err
	})
	if err != nil {
		r, ok := refusal.As(err)
		if !ok {
			return m.fail(err)
		}
		reloaded, loadErr := draft.Load(m.cfg.Dir)
		if loadErr != nil {
			return m.fail(loadErr)
		}
		// The editor holds the poll, so what the agent wrote meanwhile is named here or nowhere.
		elsewhere := elsewhereNotice(m.draft, reloaded, "")
		m.setDraftKeepingCursor(reloaded)
		m.riskOpened = riskShownOf(reloaded)
		m.placeRiskPrompt()
		m.say(style.Warn, joinNotice(refusalNotice(r), elsewhere))
		return m.fail(m.layout())
	}
	elsewhere := elsewhereNotice(m.draft, d, "")
	m.setDraftKeepingCursor(d)
	m.closeRisk()
	text := ""
	switch {
	case !changed:
	case d.Risk == nil:
		text = "risk cleared"
	default:
		text = fmt.Sprintf("risk is now %s", d.Risk.Tier)
	}
	if text == "" {
		text, elsewhere = elsewhere, ""
	}
	if text != "" {
		m.say(style.Good, joinNotice(text, elsewhere))
	}
	return m.fail(m.layout())
}

func (m *Model) sizeRisk() {
	width, _ := style.PaneInner(m.width, 0)
	m.riskReason.SetWidth(max(1, width))
	m.riskReason.MaxHeight = 1
	m.riskReason.SetHeight(1)
	// The input fills its viewport only in Update, and scrolls to the caret's row against that content.
	if m.riskReason.Focused() {
		m.riskReason, _ = m.riskReason.Update(nil)
	}
}

// riskView is the editor's pane under the findings. The picked tier is bracketed as well as colored, and the top
// right names the field with the keys, so both read without color.
func (m *Model) riskView() []string {
	width, _ := style.PaneInner(m.width, 0)
	parts := []string{m.styles.Secondary().Render("Tier:")}
	for i, tier := range riskChoices {
		// Each tier takes its gauge's color, as the summary pane draws it; the pick is bold as well as bracketed.
		tone := m.styles.RiskTone(tier).Bold(false)
		if i == m.riskPick {
			parts = append(parts, m.styles.Emphasis(tone).Render("["+riskChoiceText(tier)+"]"))
			continue
		}
		parts = append(parts, tone.Render(" "+riskChoiceText(tier)+" "))
	}
	rows := m.partLines(parts, 1, width)
	rows = append(rows, m.styles.Dim.Render(strings.Repeat(m.glyphs.HRule, max(1, width))))
	field := strings.Split(m.styles.Render(m.riskReason.View()), "\n")
	if m.riskOnReason {
		markCaret(field, m.riskReason.Cursor())
	}
	rows = append(rows, field...)
	focus := "tier"
	if m.riskOnReason {
		focus = "reason"
	}
	return m.styles.Pane(style.Pane{Width: m.width, Height: len(rows) + style.PaneRows, Lines: rows,
		Titles: style.PaneTitles{TopLeft: "Risk", TopRight: m.styles.InputTitle(focus)}, Tone: style.ToneNote, Focus: true})
}

// overviewNav is the overview footer's move group in both modes. r joins it from 80 columns up: narrower, it would add
// a footer row, which the smallest window cannot spare, and ? help still lists it.
func (m *Model) overviewNav() []style.Hint {
	hints := []style.Hint{
		{Key: m.arrows(m.glyphs.Up, m.glyphs.Down), Verb: "move", Role: style.RoleNav},
		{Key: "enter", Verb: "open", Role: style.RoleNav},
		{Key: "tab", Verb: "summary", Role: style.RoleNav},
	}
	if m.width >= midWidth {
		hints = append(hints, style.Hint{Key: "r", Verb: "risk", Role: style.RoleNav})
	}
	return hints
}

func (m *Model) riskFooter() []string {
	return m.keys(style.KeyGroup{{Key: "enter", Verb: "save"}, {Key: "tab", Verb: "tier/reason"},
		{Key: m.arrows(m.glyphs.Left, m.glyphs.Right), Verb: "tier"}, {Key: "esc", Verb: "cancel"}})
}
