package tui

import (
	"fmt"
	"path"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/secondshift-labs/loupe/internal/draft"
	"github.com/secondshift-labs/loupe/internal/publish"
	"github.com/secondshift-labs/loupe/internal/refusal"
	"github.com/secondshift-labs/loupe/internal/render"
	"github.com/secondshift-labs/loupe/internal/severity"
	"github.com/secondshift-labs/loupe/internal/style"
)

func (m *Model) updateList(msg tea.KeyPressMsg) tea.Cmd {
	m.notice = ""
	switch msg.String() {
	case "j", "down":
		m.cursor = min(m.cursor+1, max(0, len(m.order)-1))
	case "k", "up":
		m.cursor = max(m.cursor-1, 0)
	case "tab":
		m.summaryCollapsed = !m.summaryCollapsed
	case "enter":
		if len(m.order) == 0 {
			return nil
		}
		return m.fail(m.openFinding(m.order[m.cursor].ID))
	case "ctrl+r":
		return m.checkDraft(true)
	case "r":
		return m.openRisk()
	default:
		cmd, _ := m.ui.listKey(m, msg.String())
		return cmd
	}
	return nil
}

// readyToEnd reloads the draft and reports whether the run can end as it now stands. Otherwise the notice says what
// changed, so the human sees it before being asked to end the run, or what is not ready, with the cursor moved to it.
func (m *Model) readyToEnd() (bool, error) {
	changed, err := m.reload()
	if err != nil {
		return false, err
	}
	if changed != "" {
		m.say(style.Note, m.changedNotice(changed))
		return false, nil
	}
	if err := draft.ReadinessRefusal(m.draft); err != nil {
		m.cursor = initialCursor(m.draft, m.order)
		m.say(style.Warn, refusalNotice(err))
		return false, nil
	}
	return true, nil
}

func refusalNotice(err error) string {
	if r, ok := refusal.As(err); ok {
		return fmt.Sprintf("%s; %s", r.Message, r.Fix)
	}
	return err.Error()
}

// actionRefusal uses the viewer and author recorded at capture; publish checks them again against GitHub.
func (m *Model) actionRefusal(action string) error {
	return publish.ActionRefusal(action, m.target.Viewer, m.target.Author, m.draft)
}

func (m *Model) updateAction(msg tea.KeyPressMsg) tea.Cmd {
	m.notice = ""
	switch msg.String() {
	case "j", "down":
		m.pick = min(m.pick+1, len(publish.Actions)-1)
	case "k", "up":
		m.pick = max(m.pick-1, 0)
	case "esc":
		m.view = viewList
	case "enter":
		action := publish.Actions[m.pick]
		if err := m.actionRefusal(action); err != nil {
			m.say(style.Warn, refusalNotice(err))
			return nil
		}
		m.action, m.view, m.pick = action, viewInline, slices.Index(publish.InlineModes, "none")
	}
	return nil
}

func (m *Model) updateInline(msg tea.KeyPressMsg) tea.Cmd {
	m.notice = ""
	switch msg.String() {
	case "j", "down":
		m.pick = min(m.pick+1, len(publish.InlineModes)-1)
	case "k", "up":
		m.pick = max(m.pick-1, 0)
	case "esc":
		m.view, m.pick = viewAction, slices.Index(publish.Actions, m.action)
	case "enter":
		return m.startPublish()
	}
	return nil
}

var actionDescriptions = map[string]string{
	"comment":         "post findings, no verdict",
	"approve":         "post findings and approve",
	"request-changes": "post findings and request changes",
}

func (m *Model) actionView() string {
	rows := make([]string, 0, len(publish.Actions))
	var picked [2]int
	for i, action := range publish.Actions {
		start := len(rows)
		unavailable := publish.Unavailable(action, m.target.Viewer, m.target.Author, m.draft)
		text := pickerText{text: actionDescriptions[action]}
		switch {
		case action == m.draft.Verdict && m.startWhy != "":
			// The agent's row says why the cursor is elsewhere, so the step needs no line of its own for it.
			text = pickerText{lead: "recommended", leadKind: style.Good, text: m.startWhy, textKind: style.Warn}
		case action == m.draft.Verdict:
			text.lead, text.leadKind = "recommended", style.Good
		case unavailable != "":
			text = pickerText{lead: "unavailable", text: unavailable}
		}
		rows = append(rows, m.pickerRow(i == m.pick && unavailable == "", unavailable != "", action, text, m.popupInner())...)
		if i == m.pick {
			picked = [2]int{start, len(rows)}
		}
	}
	return m.publishStep(0, rows, picked, actionEnter)
}

var inlineDescriptions = map[string]string{
	"none":     "no inline comments",
	"blocking": "blocking located findings also become inline comments",
	"all":      "every located finding also becomes an inline comment",
}

func (m *Model) inlineView() string {
	rows := make([]string, 0, len(publish.InlineModes))
	var picked [2]int
	for i, mode := range publish.InlineModes {
		start := len(rows)
		rows = append(rows, m.pickerRow(i == m.pick, false, mode, pickerText{text: inlineDescriptions[mode]}, m.popupInner())...)
		if i == m.pick {
			picked = [2]int{start, len(rows)}
		}
	}
	return m.publishStep(1, rows, picked, inlineEnter)
}

// publishSteps are the tabs over every publish screen. They label where the flow is and add no key.
var publishSteps = []string{"Action", "Inline comments", "Message"}

// publishStep is one choice step, a popup over the dimmed list: the step tabs, then the choices, in a pane whose
// border says nothing has been sent. The footer says what enter does next. The step that writes the message and shows
// the whole review is a screen of its own, since it needs the room. picked is the selected choice's rows, which stay
// in view however short the window.
func (m *Model) publishStep(step int, rows []string, picked [2]int, enter string) string {
	footer := m.keys(groupHints(m.publishStepHints(enter))...)
	width, inner := m.popupWidth(), m.popupInner()
	room := noticeRoom(width, "")
	said := m.borderNotice(room)
	if m.notice == "" {
		said = m.styles.Secondary().Render("nothing sent yet")
	}
	// The popup is as tall as its rows, up to the body; the refusal is kept whole, and the rows above give way to it.
	maxRows := m.height - len(footer) - m.bodyTop() - style.PaneRows
	notice := m.noticeRows(inner, room)
	// Blank rows around the steps and above the border give them room. The current step's block marks the focus, so
	// the title stays plain rather than a second block on top of it.
	tabs := m.styles.Tabs(publishSteps, step)
	doc := slices.Concat([]string{"", tabs, ""}, rows, []string{""})
	if avail := maxRows - len(notice); len(doc) > avail {
		// Short of room the spacing goes first, then the choices furthest from the selected one.
		doc = slices.Concat([]string{tabs}, choiceWindow(rows, picked, max(1, avail-1)))
	}
	lines := m.withNotice(doc, notice, maxRows)
	pane := m.styles.Pane(style.Pane{Width: width, Height: len(lines) + style.PaneRows, Lines: lines,
		Titles: style.PaneTitles{TopLeft: "Publish review", BottomLeft: said}})
	// The list under the popup is drawn without the step's notice, which belongs to the popup.
	kept := m.notice
	m.notice = ""
	base := m.listView()
	m.notice = kept
	return m.overlay(base, len(m.keys(groupHints(m.listHints())...)), pane, footer)
}

// choiceWindow is at most n of rows, as close to the top as keeps the picked rows in view.
func choiceWindow(rows []string, picked [2]int, n int) []string {
	if len(rows) <= n {
		return rows
	}
	start := min(max(0, picked[1]-n), picked[0], len(rows)-n)
	return rows[start : start+n]
}

// popupInner is the content width of a popup pane.
func (m *Model) popupInner() int {
	inner, _ := style.PaneInner(m.popupWidth(), 0)
	return inner
}

// actionEnter and inlineEnter are what enter does on each publish step.
const (
	actionEnter = "next"
	inlineEnter = "compose the review"
)

func (m *Model) publishStepHints(enter string) []style.Hint {
	return []style.Hint{
		{Key: m.arrows(m.glyphs.Up, m.glyphs.Down), Verb: "move", Role: style.RoleNav},
		{Key: "enter", Verb: enter, Role: style.RoleNav},
		{Key: "esc", Verb: "back", Role: style.RoleNav},
		{Key: "?", Verb: "help", Role: style.RoleHelp},
	}
}

// pickerIndent is where a choice's description starts, and where its wrapped lines continue.
const pickerIndent = 19

// pickerText is a choice's description: an optional lead word in its own tone, the separator, then the text. A Plain
// kind draws its part in the secondary tone.
type pickerText struct {
	lead               string
	leadKind, textKind style.Kind
	text               string
}

// pickerRow is the cursor, the name and the description, wrapped under the description's column so a refusal reason
// is never clipped.
func (m *Model) pickerRow(selected, disabled bool, name string, desc pickerText, inner int) []string {
	cursor := " "
	nameStyle := m.styles.Text()
	switch {
	case disabled:
		nameStyle = m.styles.Overlay()
	case selected:
		cursor, nameStyle = m.styles.Emphasis(m.styles.Cursor).Render(m.styles.PickerCursor()), m.styles.Emphasis(m.styles.Accent)
	}
	tone := func(k style.Kind) lipgloss.Style {
		if k == style.Plain {
			return m.styles.Secondary()
		}
		return m.styles.Of(k)
	}
	lead := ""
	if desc.lead != "" {
		lead = desc.lead + " " + m.glyphs.Sep + " "
	}
	indent := strings.Repeat(" ", pickerIndent)
	lines := strings.Split(m.styles.Wrap(render.ForDisplay(lead+desc.text), inner, indent), "\n")
	for i, l := range lines {
		l = strings.TrimPrefix(l, indent)
		if i == 0 && lead != "" && strings.HasPrefix(l, lead) {
			l = tone(desc.leadKind).Render(desc.lead) + m.styles.Secondary().Render(" "+m.glyphs.Sep+" ") +
				tone(desc.textKind).Render(strings.TrimPrefix(l, lead))
		} else {
			l = tone(desc.textKind).Render(l)
		}
		lines[i] = indent + l
	}
	lines[0] = cursor + " " + nameStyle.Render(style.Pad(name, pickerIndent-3)) + " " + strings.TrimPrefix(lines[0], indent)
	return lines
}

// listColumns is the findings table for the current width. The location takes its natural width and the title the
// rest, until a title would be cut: then the location gives way, down to its tier's width. A long id takes its room
// from the title first, then the location, then the confidence.
type listColumns struct {
	id, title, location int
	confidence          bool
	// shortLocation prefers the filename and line range to the path.
	shortLocation bool
	// noteSlot reserves the note marker's cell before every title while any finding has an open note, so the titles
	// stay aligned. questionSlot does the same for the question marker.
	noteSlot, questionSlot bool
}

// listTitleFloor is the narrowest a title gets before an optional column gives way.
const listTitleFloor = 8

func (m *Model) listColumns() listColumns {
	inner, _ := style.PaneInner(m.width, 0)
	c := listColumns{id: 5, noteSlot: len(openNotes(m.draft)) > 0, questionSlot: m.anyQuestion()}
	for _, f := range m.order {
		c.id = max(c.id, style.Width(f.ID))
	}
	switch {
	case m.width >= wideWidth:
		c.location, c.confidence = 24, true
	case m.width >= midWidth:
		c.location, c.confidence, c.shortLocation = 18, true, true
	}
	tier := c.location
	fixed := func() int {
		n := 1 + 1 + 1 + 1 + c.id + 1 + style.PillWidth + 1
		if c.confidence {
			n += 5
		}
		if c.location > 0 {
			n += 1 + c.location
		}
		return n
	}
	if c.location > 0 {
		natural, short, titles := m.naturalWidths()
		// What the title and location share: the title's cell and the location's, less the gap between them.
		shared := inner - fixed() + tier
		if c.shortLocation && titles+natural > shared {
			// A path that does not fit is drawn as its filename, so the column takes the room the titles leave, down to
			// the widest filename it draws.
			natural = max(short, shared-titles)
		}
		c.location = natural
		if titles+natural > shared {
			c.location = min(natural, max(tier, shared-titles))
		}
	}
	c.title = inner - fixed()
	if c.title < listTitleFloor && c.location > 0 {
		take := min(c.location, listTitleFloor-c.title)
		if c.location -= take; c.location < 6 {
			c.location = 0
		}
		c.title = inner - fixed()
	}
	if c.title < listTitleFloor && c.confidence {
		c.confidence = false
		c.title = inner - fixed()
	}
	c.title = max(1, c.title)
	return c
}

// naturalWidths are the widest location in the list and the widest in its filename form, neither narrower than the
// heading, and the widest title cell: the title with the note marker's slot and, for a finding not included, the
// separator and its reason.
func (m *Model) naturalWidths() (location, short, title int) {
	location = style.Width("location")
	short = location
	notes, questions := openNotes(m.draft), m.anyQuestion()
	for _, f := range m.order {
		location = max(location, style.Width(locationText(f)))
		short = max(short, style.Width(shortLocationText(f)))
		need := style.Width(render.ForDisplay(render.OneLine(f.Title)))
		if len(notes) > 0 {
			need += style.Width(m.glyphs.Note) + 1
		}
		if questions {
			need += style.Width(m.glyphs.Question) + 1
		}
		if reason := draft.CurrentReason(f); reason != nil {
			need += style.Width(" "+m.glyphs.Sep+" ") + style.Width(render.ForDisplay(render.OneLine(reason.Text)))
		}
		title = max(title, need)
	}
	return location, short, title
}

// listCounts are the findings pane's top-border counts: blocking findings that will publish, every open note record,
// and the pending findings.
func (m *Model) listCounts() string {
	blocking := 0
	dispositions := draft.Dispositions(m.draft)
	for _, f := range m.order {
		if d := dispositions[f.ID]; f.Blocking && (d == draft.DispositionAccepted || d == draft.DispositionPending) {
			blocking++
		}
	}
	r := draft.ReadinessOf(m.draft)
	notes := fmt.Sprintf("%d open %s", len(r.OpenNotes), plural(len(r.OpenNotes), "note"))
	if m.width < midWidth {
		notes = fmt.Sprintf("%d %s", len(r.OpenNotes), plural(len(r.OpenNotes), "note"))
	}
	sep := " " + m.glyphs.Sep + " "
	return m.styles.HintTitle(fmt.Sprintf("%d blocking", blocking) + sep + notes + sep + fmt.Sprintf("%d pending", len(r.Pending)))
}

// listLayout is the list's row budget, in the order the layout contract gives way: the gap between the panes, then
// the summary collapses on its own, then the column headings, before the findings drop below what fits.
type listLayout struct {
	summary          []string
	summaryClipped   bool
	collapsed        bool
	gap, heads, rows int
	// command is the full-summary command on the rows under a clipped summary, in place of the gap, when the border
	// cannot hold it whole.
	command []string
}

// layoutList sizes the list around noticeRows, the wrapped notice the findings pane reserves before anything else.
func (m *Model) layoutList(footerRows, noticeRows int) listLayout {
	body := m.bodyRows(footerRows) - noticeRows
	inner, _ := style.PaneInner(m.width, 0)
	full := m.summaryLines(inner)
	_, below := m.summaryCommand()
	l := listLayout{gap: 1, heads: 1, collapsed: m.summaryCollapsed}
	fit := func() {
		l.command = nil
		if l.collapsed {
			l.summary, l.summaryClipped = m.collapsedSummary(full, inner), false
		} else {
			limit := max(1, body-l.gap-style.PaneRows-l.heads-3-style.PaneRows)
			l.summary, l.summaryClipped = full, false
			if len(full) > limit {
				if below != nil {
					l.command = below
					limit = max(1, limit+l.gap-len(below))
				}
				l.summary = append(append([]string(nil), full[:limit-1]...), m.styles.Overlay().Render(fmt.Sprintf("%s %d more %s", m.glyphs.Ellipsis, len(full)-limit+1, plural(len(full)-limit+1, "line"))))
				l.summaryClipped = true
			}
		}
		l.rows = body - len(l.summary) - style.PaneRows - l.separation() - style.PaneRows - l.heads
	}
	fit()
	if l.rows < 3 {
		l.gap = 0
		fit()
	}
	// A summary with room for nothing but its clipping line says less than its collapsed first line does.
	if !l.collapsed && (l.rows < 3 || (l.summaryClipped && len(l.summary) < 2)) {
		l.collapsed = true
		fit()
	}
	if l.rows < 1 {
		l.heads = 0
		fit()
	}
	l.rows = max(1, l.rows)
	return l
}

// separation is the rows between the summary and findings panes: the command when it sits there, or else the gap.
func (l listLayout) separation() int {
	if l.command != nil {
		return len(l.command)
	}
	return l.gap
}

// summaryCommand is the command that shows a clipped summary whole: in the bottom border beside the tab hint when it
// fits there, or else as rows for under the pane, broken only where a backslash keeps it whole when pasted.
func (m *Model) summaryCommand() (border string, below []string) {
	label, command := "full summary:", "loupe show --run "+m.runRef()
	paint := func(text string) string { return m.styles.Overlay().Render(text) }
	if text := label + " " + command; style.Width(text) <= noticeRoom(m.width, "tab collapses") {
		return paint(text), nil
	}
	const indent = "  "
	if text := indent + label + " " + command; style.Width(text) <= m.width {
		return "", []string{paint(text)}
	}
	below = []string{paint(indent + label)}
	for _, row := range commandRows(indent, "loupe show --run", m.runRef(), m.width) {
		below = append(below, paint(row))
	}
	return "", below
}

// commandRows is "head arg" in rows of at most width cells that paste back into a shell as the same command. Each row
// but the last ends in a backslash, which the shell drops together with the line break: first after head, then, for
// an arg wider than a row, inside it, where the next row starts unindented so no space enters the word.
func commandRows(indent, head, arg string, width int) []string {
	if text := indent + head + " " + arg; style.Width(text) <= width {
		return []string{text}
	}
	rows := []string{indent + head + " \\"}
	rest, lead := arg, indent
	for len(lead)+len(rest) > width {
		n := max(1, width-len(lead)-1)
		rows = append(rows, lead+rest[:n]+"\\")
		rest, lead = rest[n:], ""
	}
	return append(rows, lead+rest)
}

// summaryLines is the summary wrapped to width with its bullets kept: a Markdown list item becomes a bullet whose
// wrapped lines hang under its text. Other lines wrap as prose; blank lines are dropped.
func (m *Model) summaryLines(width int) []string {
	if strings.TrimSpace(m.draft.Summary) == "" {
		return append([]string{m.styles.Overlay().Render("No summary")}, m.contextLines(width)...)
	}
	bullet := m.styles.Bullet()
	var out []string
	for _, raw := range strings.Split(strings.ReplaceAll(m.draft.Summary, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		indent := ""
		for _, mark := range []string{"- ", "* ", "+ "} {
			if rest, ok := strings.CutPrefix(line, mark); ok {
				line, indent = bullet+" "+strings.TrimSpace(rest), "  "
				break
			}
		}
		wrapped := strings.Split(m.styles.Wrap(render.ForDisplay(line), width, indent), "\n")
		wrapped[0] = strings.TrimPrefix(wrapped[0], indent)
		for _, w := range wrapped {
			out = append(out, m.styles.Text().Render(w))
		}
	}
	return append(out, m.contextLines(width)...)
}

// contextLines are the review's context under the summary, parted from it by a blank line, as the review window parts
// its sections, so it does not read as more summary: a labeled block whose reasons hang under the risk tier, in the gauge's color, and whose lenses line up with
// them. The reasons publish under the human's name, so they are read here while the human decides, not first at the
// confirmation.
func (m *Model) contextLines(width int) []string {
	s, d := m.styles, m.draft
	if d.Risk == nil && len(d.Lenses) == 0 {
		return nil
	}
	const label = 8
	pad := strings.Repeat(" ", label)
	room := max(1, width-label)
	head := func(name string) string { return s.Overlay().Render(name + strings.Repeat(" ", label-len(name))) }
	out := []string{""}
	if r := d.Risk; r != nil {
		out = append(out, head("risk")+s.RiskTone(r.Tier).Render(render.ForDisplay(render.OneLine(r.Tier))))
		mine := draft.HumanReason(d)
		for _, reason := range r.Reasons {
			// The human's author chip, as in a note thread, wraps as a placeholder word of its width so the wrap counts
			// its cells, and is drawn in after.
			mark, stand := "", ""
			if mine != "" && reason == mine {
				mark, mine = m.youMark(), ""
				stand = strings.Repeat("y", style.Width(mark)-1) + " "
			}
			wrapped := strings.Split(s.Wrap(render.ForDisplay(s.Bullet()+" "+stand+render.OneLine(reason)), room, "  "), "\n")
			wrapped[0] = strings.TrimPrefix(wrapped[0], "  ")
			for n, w := range wrapped {
				if before, after, ok := strings.Cut(w, strings.TrimSpace(stand)); n == 0 && stand != "" && ok {
					out = append(out, pad+s.Text().Render(before)+strings.TrimSuffix(mark, " ")+s.Text().Render(after))
					continue
				}
				out = append(out, pad+s.Text().Render(w))
			}
		}
	}
	if len(d.Lenses) > 0 {
		names := make([]string, len(d.Lenses))
		for i, lens := range d.Lenses {
			names[i] = render.ForDisplay(render.OneLine(lens))
		}
		for n, w := range strings.Split(s.Wrap(strings.Join(names, " "+m.glyphs.Sep+" "), room, ""), "\n") {
			lead := pad
			if n == 0 {
				lead = head("lenses")
			}
			out = append(out, lead+s.Secondary().Render(w))
		}
	}
	return out
}

// youMark is the human's author chip and the space after it. Without color the chip is a bare word, so the separator
// stands after it.
func (m *Model) youMark() string {
	if m.styles.Color {
		return m.styles.Speaker("you", true) + " "
	}
	return "you " + m.glyphs.Sep + " "
}

// collapsedSummary is the summary's first line, marked when more follows. A run with a risk leads with its tier, the
// one part of the context that must stay in sight while the pane is collapsed.
func (m *Model) collapsedSummary(full []string, width int) []string {
	first := full[0]
	if r := m.draft.Risk; r != nil {
		first = m.styles.Overlay().Render("risk ") + m.styles.RiskTone(r.Tier).Render(render.ForDisplay(render.OneLine(r.Tier))) +
			m.styles.Overlay().Render(" "+m.glyphs.Sep+" ") + first
	}
	if len(full) > 1 {
		first = m.styles.TruncRight(first+" "+m.glyphs.Ellipsis, width)
	}
	return []string{first}
}

// listFooter is the list's keys, or the return step's while it is open.
func (m *Model) listFooter() []string {
	if m.noting {
		return m.detailFooter()
	}
	if m.riskEditing {
		return m.riskFooter()
	}
	return m.keys(groupHints(m.listHints())...)
}

func (m *Model) listView() string {
	footer := m.listFooter()
	inner, _ := style.PaneInner(m.width, 0)
	position := m.styles.HintTitle(position(m.cursor, len(m.order)))
	findings := style.Pane{Width: m.width, Titles: style.PaneTitles{TopLeft: "Findings", TopRight: m.listCounts()}, Focus: true}
	room := m.withBorderNotice(&findings)
	notice := m.noticeRows(inner, room)
	editor := m.editorRows()
	l := m.layoutList(len(footer), len(notice)+editor)
	if len(m.order) <= l.rows {
		// The selection marker already shows the place in a list that fits; the position is kept for one that scrolls.
		position = ""
	}
	hint := "tab collapses"
	switch {
	case l.collapsed && !m.summaryCollapsed:
		// The window, not the human, collapsed it; tab cannot expand it until the window grows.
		hint = "collapsed to fit"
	case l.collapsed:
		hint = "tab expands"
	}
	clipped := ""
	if l.summaryClipped {
		clipped, _ = m.summaryCommand()
	}
	body := m.styles.Pane(style.Pane{Width: m.width, Height: len(l.summary) + style.PaneRows, Lines: l.summary,
		Titles: style.PaneTitles{TopLeft: "Reviewer's summary", BottomLeft: clipped, BottomRight: m.styles.HintTitle(hint)}})
	if l.command != nil {
		body = append(body, l.command...)
	} else {
		for range l.gap {
			body = append(body, "")
		}
	}
	cols := m.listColumns()
	rows := l.rows
	offset := max(0, m.cursor-rows+1)
	var lines []string
	if l.heads > 0 {
		lines = append(lines, m.columnHeads(cols))
	}
	dispositions, notes := draft.Dispositions(m.draft), openNotes(m.draft)
	if len(m.order) == 0 {
		lines = append(lines, m.styles.Overlay().Render("No findings"))
	}
	for i := offset; i < len(m.order) && i < offset+rows; i++ {
		f := m.order[i]
		lines = append(lines, m.row(f, dispositions[f.ID], notes, i == m.cursor, cols))
	}
	for len(lines) < l.heads+rows {
		lines = append(lines, "")
	}
	findingsHeight := m.bodyRows(len(footer)) - len(body) - editor
	if len(notice) > findingsHeight-style.PaneRows {
		// A refusal taller than the findings pane takes the summary's rows too, so none of it is cut.
		body, findingsHeight = nil, m.bodyRows(len(footer))-editor
	}
	findings.Height, findings.Lines = findingsHeight, m.withNotice(lines, notice, findingsHeight-style.PaneRows)
	findings.Titles.BottomRight = position
	findings.Scroll = style.Scroll{Offset: offset, Visible: rows, Total: len(m.order)}
	body = append(body, m.styles.Pane(findings)...)
	if m.noting {
		body = append(body, m.noteView()...)
	}
	if m.riskEditing {
		body = append(body, m.riskView()...)
	}
	return m.shell(body, footer)
}

// runRef is the run as loupe's commands name it.
func (m *Model) runRef() string { return m.ui.runRef(m) }

func (m *Model) listHints() []style.Hint { return m.ui.listHints(m) }

// endHint stays on the footer while the draft is not ready, so the human knows p exists. The counts already say
// what blocks it; under NO_COLOR, where the dim cannot show, the hint says not ready.
func (m *Model) endHint(verb string) style.Hint {
	h := style.Hint{Key: "p", Verb: verb, Role: style.RoleHelp}
	if !draft.ReadinessOf(m.draft).Ready {
		h.Unavailable = "not ready"
	}
	return h
}

func (m *Model) columnHeads(cols listColumns) string {
	head := "    " + style.Pad("id", cols.id+1) + style.Pad("severity", style.PillWidth+1)
	if cols.confidence {
		head += "conf "
	}
	title := cols.title
	if cols.noteSlot {
		slot := style.Width(m.glyphs.Note) + 1
		head += strings.Repeat(" ", slot)
		title -= slot
	}
	if cols.questionSlot {
		slot := style.Width(m.glyphs.Question) + 1
		head += strings.Repeat(" ", slot)
		title -= slot
	}
	head += style.Pad("finding", title+1)
	if cols.location > 0 {
		head += "location"
	}
	return m.styles.ColumnHead().Render(strings.TrimRight(head, " "))
}

// row is one finding: the selection bar, the state glyph, the quiet id, the severity pill with the blocking mark inside
// it, the confidence scale, the note marker before the title, and the location. Decided rows recede; the selected row is a band.
func (m *Model) row(f draft.Finding, disposition string, notes map[string]bool, selected bool, cols listColumns) string {
	s := m.styles
	glyph, mark, text := s.ReviewDisposition(disposition)
	cursor := " "
	if selected {
		cursor = s.Selection()
		text = s.Emphasis(text)
	}
	var b strings.Builder
	b.WriteString(cursor + " " + mark.Render(glyph) + " ")
	b.WriteString(s.Overlay().Render(style.Pad(render.ForDisplay(f.ID), cols.id)) + " ")
	word := ""
	if severity.Rated(f.Severity) {
		word = f.Severity
	}
	b.WriteString(s.SeverityCell(word, f.Blocking, style.PillWidth) + " ")
	if cols.confidence {
		b.WriteString(style.Pad(s.ConfidenceScale(f.Confidence), 4) + " ")
	}
	titleWidth := cols.title
	if cols.noteSlot {
		mark := strings.Repeat(" ", style.Width(m.glyphs.Note))
		if replied, open := notes[f.ID]; open {
			mark = s.NoteMark(replied).Render(m.glyphs.Note)
		}
		b.WriteString(mark + " ")
		titleWidth -= style.Width(m.glyphs.Note) + 1
	}
	if cols.questionSlot {
		mark := strings.Repeat(" ", style.Width(m.glyphs.Question))
		if m.ui.question(f) {
			mark = s.Secondary().Render(m.glyphs.Question)
		}
		b.WriteString(mark + " ")
		titleWidth -= style.Width(m.glyphs.Question) + 1
	}
	tag := ""
	if key := m.pickedKey(f); key != "" {
		tag = "accepted " + m.glyphs.Sep + " " + key
		if room := titleWidth - style.Width(tag) - 1; room >= reasonFloor {
			titleWidth = room
		} else {
			tag = ""
		}
	}
	b.WriteString(m.titleCell(f, text.Render, max(0, titleWidth)))
	if tag != "" {
		b.WriteString(" " + s.Overlay().Render(tag))
	}
	if cols.location > 0 {
		b.WriteString(" " + m.locationColumn(f, cols))
	}
	inner, _ := style.PaneInner(m.width, 0)
	line := style.Pad(b.String(), inner)
	if selected {
		return s.OnSurface(style.SurfaceSelected, line)
	}
	return line
}

// reasonFloor is the narrowest title cell that still splits with a reason; below it each part would be one cell.
const reasonFloor = 5

// titleCell is the title, and for a finding not included its current withdrawal reason after a dim separator, padded
// to width. When both overflow they split the cell evenly, and a part shorter than its half gives the other the slack.
func (m *Model) titleCell(f draft.Finding, paint func(...string) string, width int) string {
	s := m.styles
	title := render.ForDisplay(render.OneLine(f.Title))
	reason := draft.CurrentReason(f)
	if reason == nil || width < reasonFloor {
		title = s.TruncRight(title, width)
		return paint(title) + strings.Repeat(" ", max(0, width-style.Width(title)))
	}
	why := render.ForDisplay(render.OneLine(reason.Text))
	sep := " " + m.glyphs.Sep + " "
	rest := width - style.Width(sep)
	titleRoom, whyRoom := rest-rest/2, rest/2
	switch {
	case style.Width(title)+style.Width(why) <= rest:
		titleRoom, whyRoom = style.Width(title), style.Width(why)
	case style.Width(title) < titleRoom:
		titleRoom, whyRoom = style.Width(title), rest-style.Width(title)
	case style.Width(why) < whyRoom:
		titleRoom, whyRoom = rest-style.Width(why), style.Width(why)
	}
	title, why = s.TruncRight(title, titleRoom), s.TruncRight(why, whyRoom)
	cell := paint(title) + s.Dim.Italic(s.Color).Render(sep+why)
	return cell + strings.Repeat(" ", max(0, width-style.Width(title)-style.Width(sep)-style.Width(why)))
}

// anyQuestion reports whether the list marks any finding as a question, which reserves the marker's slot.
func (m *Model) anyQuestion() bool {
	return slices.ContainsFunc(m.order, m.ui.question)
}

// openNotes maps each finding with an open note to whether the agent has replied to one, which makes it the human's
// move.
func openNotes(d *draft.Draft) map[string]bool {
	replied := map[string]bool{}
	for _, r := range d.Replies {
		replied[r.NoteID] = true
	}
	out := map[string]bool{}
	for _, n := range d.Notes {
		if n.Status == draft.NoteOpen {
			out[n.FindingID] = out[n.FindingID] || replied[n.ID]
		}
	}
	return out
}

// shortLocationText is the location as its filename and line range, which the 80–99 tier prefers to a cut path.
func shortLocationText(f draft.Finding) string {
	if f.Location == nil {
		return locationText(f)
	}
	return render.ForDisplay(formatLocation(path.Base(f.Location.Path), f.Location.Line, f.Location.StartLine, f.Location.Side))
}

// locationColumn keeps the end of the path, which is the part that identifies the file.
func (m *Model) locationColumn(f draft.Finding, cols listColumns) string {
	if f.Location == nil {
		return m.styles.Overlay().Render("general")
	}
	text := locationText(f)
	if cols.shortLocation && style.Width(text) > cols.location {
		text = shortLocationText(f)
	}
	return m.styles.LocationTitle(text, cols.location, false)
}
