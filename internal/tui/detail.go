package tui

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/glamour/v2"
	glamourstyles "charm.land/glamour/v2/styles"

	"github.com/secondshift-labs/loupe/internal/diff"
	"github.com/secondshift-labs/loupe/internal/draft"
	"github.com/secondshift-labs/loupe/internal/refusal"
	"github.com/secondshift-labs/loupe/internal/render"
	"github.com/secondshift-labs/loupe/internal/style"
)

func (m *Model) openFinding(id string) error {
	m.view, m.openID, m.noting, m.editing, m.rewriting, m.settling = viewDetail, id, false, false, false, false
	m.picking, m.pickHeld, m.pickNote = false, "", ""
	m.body.SetYOffset(0)
	return m.refreshDetail()
}

func (m *Model) openedFinding() (draft.Finding, int) {
	i := orderedIndex(m.order, m.openID)
	if i < 0 {
		return draft.Finding{}, -1
	}
	return m.order[i], i
}

// findingRows is the detail pane's inner height under the finding's own footer. A composer or a notice comes and goes
// without a refresh, so the pinned head and the code pane's window are both measured without one, and keep their size.
func (m *Model) findingRows() int {
	_, rows := style.PaneInner(0, m.bodyRows(len(m.keys(groupHints(m.detailHints())...))))
	return rows
}

// refreshDetail rebuilds the finding's document from the current draft, so a reload shows the finding as it now is.
// The title and metadata are pinned above one viewport holding the rest: the nested location pane, the body, the fix,
// the notes. A window too short to spare them puts them back at the top of the viewport.
func (m *Model) refreshDetail() error {
	f, i := m.openedFinding()
	if i < 0 {
		return fmt.Errorf("finding %s is no longer in the draft", m.openID)
	}
	lines, err := hunkView(m.diff, f)
	if err != nil {
		return err
	}
	width, _ := style.PaneInner(m.width, 0)
	var head, doc []string
	for _, line := range strings.Split(m.styles.Wrap(render.ForDisplay(render.OneLine(f.Title)), width, ""), "\n") {
		head = append(head, m.styles.Emphasis(m.styles.Text()).Render(line))
	}
	head = append(head, m.metaLines(f, width)...)
	m.detailHead = head
	if len(head) > m.findingRows()/3 {
		doc, m.detailHead = head, nil
	}
	sections, err := m.findingSections(f, width)
	if err != nil {
		return err
	}
	// docs/tui-design.md fixes this order in both modes: state, location, the finding's case, the proposed change,
	// impact, references and lenses, then the conversation.
	block := func(lines []string) {
		if lines != nil {
			doc = append(append(doc, ""), lines...)
		}
	}
	block(sections.withdrawn)
	if draft.AgentChangedHumanText(f) {
		block([]string{m.styles.Note.Render(m.glyphs.Note + " the agent changed text you wrote")})
	}
	if f.Location != nil {
		block(m.codePane(locationText(f), f.Location.Heading, lines, width))
	}
	block(sections.why)
	block(sections.change)
	for _, option := range sections.options {
		block(option)
	}
	for _, s := range [][]string{sections.fix, sections.impact, sections.references, sections.lenses} {
		block(s)
	}
	for _, note := range sections.notes {
		block(note)
	}

	m.body.SetWidth(width)
	m.sizeDetail()
	fill(&m.body, strings.Join(doc, "\n"))
	return nil
}

// sizeDetail fits the document's viewport to the main pane, less an editor below it and a notice inside it.
func (m *Model) sizeDetail() {
	m.body.SetHeight(max(1, m.detailRows()))
}

// detailRows is the rows the document shows in, under the pinned head.
func (m *Model) detailRows() int {
	footer := m.detailFooter()
	_, rows := style.PaneInner(0, m.bodyRows(len(footer))-m.editorRows())
	inner, _ := style.PaneInner(m.width, 0)
	f, _ := m.openedFinding()
	title, _ := m.detailTitle(f)
	notice := len(m.noticeRows(inner, m.styles.NoticeRoom(style.Pane{Width: m.width, Titles: style.PaneTitles{TopLeft: title}})))
	return rows - len(m.pinnedHead(rows, notice)) - notice
}

// pinnedHead is the head shown above the document in rows of pane, unless a notice of that many rows needs them.
func (m *Model) pinnedHead(rows, notice int) []string {
	if notice > rows-len(m.detailHead) {
		return nil
	}
	return m.detailHead
}

// metaLines are the finding's attributes in reading order, broken only between them so a narrow window never clips
// one: severity, blocking, label, confidence, verification, and general for a finding with no location.
func (m *Model) metaLines(f draft.Finding, width int) []string {
	s := m.styles
	var parts []string
	if f.Severity != "" {
		parts = append(parts, s.SeverityPill(render.ForDisplay(render.OneLine(f.Severity)), 0))
	}
	if f.Blocking {
		parts = append(parts, s.Tag(m.glyphs.Blocking+" blocking", true))
	}
	if f.Label != "" {
		parts = append(parts, s.Tag(render.ForDisplay(render.OneLine(f.Label)), false))
	}
	if scale := s.ConfidenceScale(f.Confidence); scale != "" {
		parts = append(parts, s.Secondary().Render("confidence ")+scale)
	} else if f.Confidence != "" {
		parts = append(parts, s.Secondary().Render("confidence "+render.ForDisplay(f.Confidence)))
	}
	if f.Verified != "" {
		parts = append(parts, s.Verified(render.ForDisplay(f.Verified)))
	}
	if f.Location == nil {
		parts = append(parts, s.Tag("general", false))
	}
	return m.partLines(parts, 2, width)
}

// codePane is a location's lines in a nested pane: the path in its border, the filename bright, and what the
// displayed lines add and remove at its right. A heading the finding was anchored to heads the pane's body, wrapped
// rather than clipped, since the published comment shows only the range and a long heading is the part the human
// needs whole.
func (m *Model) codePane(location, heading string, lines []diff.ViewLine, width int) []string {
	inner, _ := style.PaneInner(width, 0)
	rows, added, removed := m.codeRows(location, lines, inner)
	var head []string
	if heading != "" {
		// Every tier's separator is one cell wide, so the hanging indent lines the wrapped rows up under the text.
		head = strings.Split(m.styles.Wrap(render.ForDisplay(render.OneLine(heading)), inner, "  "), "\n")
		head[0] = m.glyphs.Sep + " " + strings.TrimPrefix(head[0], "  ")
		for i, line := range head {
			head[i] = m.styles.Secondary().Render(line)
		}
	}
	// A --files run adds each file whole only because nothing was there before, so a line count says nothing.
	stat := ""
	if !m.ui.plainCode(m.target) {
		stat = m.styles.HintTitle(fmt.Sprintf("+%d %s%d", added, m.sign("\u2212", "-"), removed))
	}
	title := m.styles.LocationTitle(location, max(8, inner-style.Width(stat)-6), true)
	pane := style.Pane{Width: width, Titles: style.PaneTitles{TopLeft: title, TopRight: stat}}
	// A tall location would push the proposed change off screen, so the pane shows a window of its code opened on the
	// finding's first line, under the whole heading, and the whole-file view shows the rest.
	if limit := max(8, (m.findingRows()-len(m.detailHead))/3); len(rows) > limit {
		anchor := 0
		for i, l := range lines {
			if l.Anchored {
				anchor = i
				break
			}
		}
		top := min(max(0, anchor-2), len(rows)-limit)
		rows = rows[top : top+limit]
		pane.Scroll = style.Scroll{Offset: top, Visible: limit, Total: len(lines), Top: len(head)}
		pane.Titles.BottomLeft = m.styles.HintTitle(fmt.Sprintf("%d of %d lines %s f shows all", limit, len(lines), m.glyphs.Sep))
	}
	pane.Lines = append(head, rows...)
	pane.Height = len(pane.Lines) + style.PaneRows
	return m.styles.Pane(pane)
}

// codeRows draws diff lines through the shared code primitive, highlighted by the file's language when it has one,
// and counts what they add and remove.
func (m *Model) codeRows(location string, lines []diff.ViewLine, width int) (rows []string, added, removed int) {
	path := location
	if i := strings.LastIndex(path, ":"); i > 0 {
		path = path[:i]
	}
	tokens := m.highlight(path, lines)
	numWidth := 4
	for _, l := range lines {
		numWidth = max(numWidth, len(fmt.Sprint(max(l.NewNum, l.OldNum))))
	}
	for i, l := range lines {
		if l.Separator {
			rows = append(rows, m.styles.Overlay().Render(render.ForDisplay(l.Text)))
			continue
		}
		row := m.modeRow(l)
		row.Tokens = tokens[i]
		switch l.Kind {
		case diff.Add:
			added++
		case diff.Delete:
			removed++
		}
		rows = append(rows, m.styles.CodeLine(row, numWidth, width))
	}
	return rows, added, removed
}

// modeRow is l as the mode draws it: on a run with no diff to show, an added line is plain text.
func (m *Model) modeRow(l diff.ViewLine) style.CodeRow {
	row := codeRow(l)
	if row.Kind == style.CodeAdded && m.ui.plainCode(m.target) {
		row.Kind = style.CodeContext
	}
	return row
}

// codeRow is a parsed diff line as the code primitive takes it. A deleted line has no new-side number, so it keeps the
// old one.
func codeRow(l diff.ViewLine) style.CodeRow {
	num := l.NewNum
	if num == 0 {
		num = l.OldNum
	}
	kind := style.CodeContext
	switch l.Kind {
	case diff.Add:
		kind = style.CodeAdded
	case diff.Delete:
		kind = style.CodeDeleted
	}
	return style.CodeRow{Num: num, Kind: kind, Cited: l.Anchored || len(l.Markers) > 0, Text: codeText(l.Text)}
}

// codeText is a source line as displayed: sanitized, with each tab as four spaces, since a terminal would expand a
// tab past the pane's border and every width here counts it as nothing.
func codeText(text string) string {
	return strings.ReplaceAll(render.ForDisplay(text), "\t", "    ")
}

// highlightCode tokenizes source. Tests replace it with one that fails, which the real tokenizer does not on demand.
var highlightCode = style.Highlight

// highlight tokenizes the displayed lines, reusing the last result while they are the same lines: a key or a notice
// never tokenizes again. A tokenizer failure keeps the plain lines and says so on the notice line.
func (m *Model) highlight(path string, lines []diff.ViewLine) [][]style.CodeToken {
	texts := make([]string, 0, len(lines))
	index := make([]int, len(lines))
	for i, l := range lines {
		index[i] = -1
		if !l.Separator {
			index[i] = len(texts)
			texts = append(texts, codeText(l.Text))
		}
	}
	key := path + "\x00" + strings.Join(texts, "\n")
	if m.tokensKey != key {
		tokens, err := highlightCode(path, texts)
		if err != nil {
			m.say(style.Warn, "syntax highlighting is unavailable for "+render.ForDisplay(path)+": "+err.Error())
		}
		m.tokensKey, m.tokens = key, tokens
	}
	out := make([][]style.CodeToken, len(lines))
	for i, at := range index {
		if at >= 0 && at < len(m.tokens) {
			out[i] = m.tokens[at]
		}
	}
	return out
}

// partLines breaks lines only between parts, so a glyph never wraps away from its word.
func (m *Model) partLines(parts []string, gap, width int) []string {
	var lines []string
	line := ""
	for _, part := range parts {
		switch {
		case line == "":
			line = part
		case style.Width(line)+gap+style.Width(part) <= width:
			line += strings.Repeat(" ", gap) + part
		default:
			lines = append(lines, line)
			line = part
		}
	}
	return append(lines, line)
}

// detailSections are a finding's blocks, each one drawn as a section (docs/tui-design.md). A nil field is a block the
// finding does not have.
type detailSections struct {
	withdrawn, why, change, fix, impact, references, lenses []string
	// options are a choice finding's sections, one per option, in place of change.
	options [][]string
	notes   [][]string
}

// findingSections draws each of f's blocks in its tone. A withdrawn finding's blocks all recede to muted, so the human
// reads them as content the agent took back.
func (m *Model) findingSections(f draft.Finding, width int) (detailSections, error) {
	// The same test that draws the Withdrawn section, so a withdrawn finding the human then excludes stays muted.
	reason := draft.CurrentReason(f)
	withdrawn := reason != nil
	tone := func(t style.Tone) style.Tone {
		if withdrawn {
			return style.ToneMuted
		}
		return t
	}
	section := func(t style.Tone, heading string, body []string) []string {
		return m.styles.Section(tone(t), heading, "", body)
	}
	var out detailSections
	if withdrawn {
		var chip string
		if reason.Code != "" {
			chip = m.styles.Chip(render.ForDisplay(render.OneLine(reason.Code)), style.ToneMuted)
		}
		var lines []string
		for _, l := range m.threadBlock(reason.Text, max(1, width-2)) {
			lines = append(lines, m.styles.Secondary().Render(l))
		}
		out.withdrawn = m.styles.Section(style.ToneMuted, "Withdrawn", chip, lines)
	}
	body, err := m.markdownLines(f.Body)
	if err != nil {
		return out, err
	}
	if body != nil {
		out.why = section(style.ToneAccent, "Why", body)
	}
	if len(f.Options) > 0 {
		picked := m.pickedKey(f)
		good := tone(style.ToneGood)
		for i, o := range f.Options {
			lines, err := m.markdownLines(o.Proposal)
			if err != nil {
				return out, err
			}
			var tags []string
			if o.Recommended {
				tags = append(tags, m.styles.Chip("recommended", good))
			}
			if o.Key == picked {
				tags = append(tags, m.styles.Chip("picked", tone(style.ToneAccent)))
			}
			join := " "
			if !m.styles.Color {
				join = " " + m.glyphs.Sep + " "
			}
			option := m.styles.Section(good, render.ForDisplay(render.OneLine(o.Label)), strings.Join(tags, join), lines)
			// The key is a chip, the cue that its digit picks it. Without color it is the bare digit and a separator.
			key := o.Key + " " + m.glyphs.Sep + " "
			if m.styles.Color {
				key = m.styles.Chip(o.Key, good) + " "
			}
			option[0] = key + option[0]
			if i == 0 {
				option = append([]string{m.styles.Emphasis(m.styles.ToneStyle(good)).Render(m.applierTitle() + " will do one of these")}, option...)
			}
			out.options = append(out.options, option)
		}
	} else {
		change, err := m.proposedChange(f, width)
		if err != nil {
			return out, err
		}
		if change.heading != "" {
			out.change = section(change.tone, change.heading, change.body)
		}
	}
	// A fix beside a proposal or a question cannot take the slot, and is still the agent's to show.
	if f.SuggestedFix != "" && (f.Proposal != "" || m.ui.question(f)) {
		out.fix = section(style.ToneGood, "Suggested fix", m.fixLines(f, width))
	}
	impact, err := m.markdownLines(f.Impact)
	if err != nil {
		return out, err
	}
	if impact != nil {
		out.impact = section(style.ToneAccent, "Impact", impact)
	}
	if len(f.References) > 0 {
		var refs []string
		for _, ref := range f.References {
			// Wrapped, since the detail cannot scroll sideways and a URL clipped at the edge cannot be read or copied.
			for _, line := range strings.Split(m.styles.Wrap(render.ForDisplay(render.OneLine(ref)), max(1, width-2), ""), "\n") {
				refs = append(refs, m.styles.Dim.Render(line))
			}
		}
		out.references = section(style.ToneAccent, "References", refs)
	}
	if len(f.Lenses) > 0 {
		// Dimmed like the references, since the lenses say how the finding was found, not what it is. A long list
		// wraps between lenses, so a separator only ever sits between two lenses on one line.
		var lines []string
		line, sep := "", " "+m.glyphs.Sep+" "
		for _, lens := range f.Lenses {
			lens = render.ForDisplay(render.OneLine(lens))
			switch {
			case line == "":
				line = lens
			case style.Width(line+sep+lens) <= max(1, width-2):
				line += sep + lens
			default:
				lines = append(lines, m.styles.Dim.Render(line))
				line = lens
			}
		}
		out.lenses = section(style.ToneAccent, "Lenses", append(lines, m.styles.Dim.Render(line)))
	}
	out.notes = m.noteThreads(f, width, tone)
	return out, nil
}

// markdownLines is md rendered as the body is, one entry per row, or nil for no text.
func (m *Model) markdownLines(md string) ([]string, error) {
	if md == "" {
		return nil, nil
	}
	out, err := m.renderMarkdown(render.ForDisplay(md))
	if err != nil {
		return nil, err
	}
	return strings.Split(out, "\n"), nil
}

// proposal is the section in the proposed change's slot: its tone, heading and body.
type proposal struct {
	tone    style.Tone
	heading string
	body    []string
}

// proposedChange is what the agent will do if the human accepts. On a local run it is the proposal, rendered as the
// body is, or, with none, a question in the conversation's tone. On a pull request run the suggested fix takes the
// slot, shown as written so a fix that is not code cannot close a fence. One renderer draws both, so the two modes
// read alike.
func (m *Model) proposedChange(f draft.Finding, width int) (proposal, error) {
	who := m.applier()
	switch {
	case f.Proposal != "":
		body, err := m.markdownLines(f.Proposal)
		if err != nil {
			return proposal{}, err
		}
		return proposal{style.ToneGood, m.applierTitle() + " will", body}, nil
	case m.ui.question(f):
		return proposal{style.ToneNote, "A question for " + who, []string{m.styles.Text().Render("No change is proposed. Your note tells " + who + " what to do.")}}, nil
	case f.SuggestedFix != "":
		return proposal{style.ToneGood, "Suggested fix", m.fixLines(f, width)}, nil
	}
	return proposal{}, nil
}

// fixLines is the suggested fix as written, wrapped inside a section's bar.
func (m *Model) fixLines(f draft.Finding, width int) []string {
	return strings.Split(m.styles.Wrap(render.ForDisplay(f.SuggestedFix), max(1, width-2), ""), "\n")
}

// noteThreads draws each of the finding's notes as a conversation: the note's id and status, then the note and each
// reply under its author's chip, indented, as written. An open note is amber; a closed one recedes to muted.
func (m *Model) noteThreads(f draft.Finding, width int, tone func(style.Tone) style.Tone) [][]string {
	inner := max(1, width-4)
	var out [][]string
	sep := m.styles.Dim.Render(" " + m.glyphs.Sep + " ")
	for _, n := range m.draft.Notes {
		if n.FindingID != f.ID {
			continue
		}
		open := n.Status == draft.NoteOpen
		t, body := style.ToneMuted, m.styles.Secondary()
		if open {
			t, body = style.ToneNote, m.styles.Text()
		}
		var lines []string
		author := func(who, id string) {
			name := m.styles.Speaker(who, who == "You")
			if id != "" {
				name += sep + m.styles.Dim.Render(render.ForDisplay(id))
			}
			lines = append(lines, name)
		}
		block := func(text string) {
			for _, l := range m.threadBlock(text, inner) {
				if l == "" {
					lines = append(lines, "")
					continue
				}
				lines = append(lines, "  "+body.Render(l))
			}
		}
		author("You", "")
		block(n.Body)
		for _, r := range m.draft.Replies {
			if r.NoteID != n.ID {
				continue
			}
			who := render.ForDisplay(r.By)
			if r.By == draft.ByHuman {
				who = "you"
			}
			first, size := utf8.DecodeRuneInString(who)
			if size > 0 {
				who = string(unicode.ToUpper(first)) + who[size:]
			}
			author(who, r.ID)
			block(r.Body)
		}
		out = append(out, m.styles.Section(tone(t), "Note "+render.ForDisplay(n.ID), m.noteStatusChip(n.Status), lines))
	}
	return out
}

// noteStatusChip is a note's status as a chip: open in the note color, resolved in good, dismissed in overlay.
func (m *Model) noteStatusChip(status string) string {
	tone := style.ToneNote
	switch status {
	case draft.NoteResolved:
		tone = style.ToneGood
	case draft.NoteDismissed:
		tone = style.ToneMuted
	}
	return m.styles.Chip(noteStatus(m.glyphs, status), tone)
}

// threadBlock is one note or reply body. The author's line breaks are kept; only the ends are trimmed, so a block
// never opens or closes on an empty row.
func (m *Model) threadBlock(body string, width int) []string {
	// Only spaces count as blank: TrimSpace would also take a form feed or U+0085, which ForDisplay shows escaped.
	blank := func(line string) bool { return strings.Trim(line, " ") == "" }
	lines := strings.Split(strings.NewReplacer("\r\n", "\n", "\t", " ").Replace(body), "\n")
	for len(lines) > 0 && blank(lines[0]) {
		lines = lines[1:]
	}
	for len(lines) > 0 && blank(lines[len(lines)-1]) {
		lines = lines[:len(lines)-1]
	}
	var out []string
	for _, line := range lines {
		if blank(line) {
			out = append(out, "")
			continue
		}
		out = append(out, strings.Split(m.styles.Wrap(render.ForDisplay(line), width, ""), "\n")...)
	}
	return out
}

// noteStatus is the status word behind the glyph of how the note closed; an open note has only the word.
// findingTone is the detail border's color for a finding's decision. An open note colors only its own pane and the
// title's "open note", so the two never stack.
func findingTone(disposition string) style.Tone {
	switch disposition {
	case draft.DispositionAccepted:
		return style.ToneGood
	case draft.DispositionExcluded, draft.DispositionWithdrawn:
		return style.ToneMuted
	}
	return style.ToneAccent
}

func noteStatus(g GlyphSet, status string) string {
	switch status {
	case draft.NoteResolved:
		return g.Accepted + " " + status
	case draft.NoteDismissed:
		return g.Excluded + " " + status
	}
	return status
}

func (m *Model) renderMarkdown(md string) (string, error) {
	// Every Markdown block sits behind a section's bar, which takes two columns.
	wrap := max(20, m.width-style.PaneCols-2)
	if m.glamour == nil || m.wrapWidth != wrap {
		theme := glamourstyles.NoTTYStyleConfig
		if m.styles.Color {
			theme = glamourstyles.LightStyleConfig
			if m.styles.Dark {
				theme = glamourstyles.DarkStyleConfig
			}
		}
		// The pane already pads the body.
		margin := uint(0)
		theme.Document.Margin = &margin
		r, err := glamour.NewTermRenderer(glamour.WithStyles(theme), glamour.WithWordWrap(wrap))
		if err != nil {
			return "", fmt.Errorf("create Markdown renderer: %w", err)
		}
		m.glamour, m.wrapWidth = r, wrap
	}
	out, err := m.glamour.Render(render.ForDisplayMarkdown(md))
	if err != nil {
		return "", fmt.Errorf("render finding body: %w", err)
	}
	return strings.Trim(render.ForDisplayANSI(hyperlink.ReplaceAllString(out, "")), "\n"), nil
}

// hyperlink matches the OSC 8 sequences glamour wraps links in. ForDisplayANSI would show them as text, and a terminal
// would open a target the reader cannot see; the URL glamour prints beside the link stays. Every escape in glamour's
// output is its own, since ForDisplayMarkdown already escaped any in the body.
var hyperlink = regexp.MustCompile("\x1b\\]8;[^\x07\x1b]*(?:\x07|\x1b\\\\)")

func (m *Model) updateDetail(msg tea.KeyPressMsg) tea.Cmd {
	f, i := m.openedFinding()
	if m.settling && strings.Contains(m.ui.settleKeys(), msg.String()) && len(msg.String()) == 1 {
		// The finding under this key was never on screen: it arrived through typeahead or key repeat right after a
		// decision moved the view. Per-finding sign-off is the product, so the key is dropped, not applied.
		return nil
	}
	if cmd, ok := m.ui.detailKey(m, f, msg.String()); ok {
		return cmd
	}
	switch msg.String() {
	case "a":
		if len(f.Options) > 0 {
			// Said before the picker opens, since the draft would refuse the accept only after the pick.
			if draft.Dispositions(m.draft)[f.ID] == draft.DispositionWithdrawn {
				m.say(style.Warn, fmt.Sprintf("%s is withdrawn; u reinstates it", f.ID))
				return nil
			}
			return m.openPick(pickAccept)
		}
		var closed []string
		decide := func(d *draft.Draft) (err error) {
			closed, err = draft.Accept(d, f.ID, "", m.cfg.Now())
			return err
		}
		return m.decideAndShow(decide, func() string {
			return decidedNotice(m.glyphs.Sep, m.glyphs.Accepted, f.ID, "accepted", closed, draft.NoteResolved)
		})
	case "x":
		var closed []string
		decide := func(d *draft.Draft) (err error) {
			closed, err = draft.Exclude(d, f.ID, m.cfg.Now())
			return err
		}
		return m.decideAndShow(decide, func() string {
			return decidedNotice(m.glyphs.Sep, m.glyphs.Excluded, f.ID, m.ui.word(m, "excluded"), closed, draft.NoteDismissed)
		})
	case "u":
		if draft.Dispositions(m.draft)[f.ID] == draft.DispositionWithdrawn {
			if len(f.Options) > 0 {
				return m.openPick(pickReinstate)
			}
			var closed []string
			decide := func(d *draft.Draft) (err error) {
				closed, err = draft.Reinstate(d, f.ID, "", m.rules, m.cfg.Now())
				return err
			}
			return m.decideAndShow(decide, func() string {
				return decidedNotice(m.glyphs.Sep, m.glyphs.Accepted, f.ID, "reinstated and accepted", closed, draft.NoteResolved)
			})
		}
		return m.decideAndStay(func(d *draft.Draft) error { return draft.Restore(d, f.ID) }, func() string { return fmt.Sprintf("%s %s restored to pending", m.glyphs.Pending, f.ID) })
	case "r", "d":
		n, ok := firstOpenNote(m.draft, f.ID)
		if !ok {
			m.say(style.Warn, fmt.Sprintf("%s has no open note", f.ID))
			return nil
		}
		if msg.String() == "r" {
			return m.decideAndStay(func(d *draft.Draft) error { return draft.ResolveNote(d, n.ID, m.cfg.Now()) }, func() string { return fmt.Sprintf("%s %s resolved", m.glyphs.Accepted, n.ID) })
		}
		return m.decideAndStay(func(d *draft.Draft) error { return draft.DismissNote(d, n.ID, m.cfg.Now()) }, func() string { return fmt.Sprintf("%s %s dismissed", m.glyphs.Excluded, n.ID) })
	case "s":
		return m.openNote(noteSend, m.keptNotes[f.ID])
	case "w":
		return m.openRewrite(f)
	case "f":
		if f.Location == nil {
			m.say(style.Warn, "a general finding has no file diff")
			return nil
		}
		m.notice = ""
		m.openFileDiff(f)
		return nil
	case "right", "]", "n":
		if i+1 < len(m.order) {
			m.notice = ""
			return m.fail(m.openFinding(m.order[i+1].ID))
		}
	case "left", "[":
		if i > 0 {
			m.notice = ""
			return m.fail(m.openFinding(m.order[i-1].ID))
		}
	case "j", "down":
		m.body.ScrollDown(1)
	case "k", "up":
		m.body.ScrollUp(1)
	case "pgdown", "space":
		m.body.PageDown()
	case "pgup":
		m.body.PageUp()
	case "ctrl+r":
		return m.checkDraft(true)
	case "esc":
		return m.backToList()
	}
	return nil
}

// backToList leaves the detail for the list, with the draft as it now is and the cursor on the finding left.
func (m *Model) backToList() tea.Cmd {
	m.view, m.notice = viewList, ""
	changed, err := m.reload()
	if changed != "" {
		m.say(style.Note, m.changedNotice(changed))
	}
	cmd := m.fail(err)
	// The cursor is found again after the reload, not before it: a finding the agent filed meanwhile can sort
	// above the open one, which would leave the cursor on its neighbor.
	if j := orderedIndex(m.order, m.openID); j >= 0 {
		m.cursor = j
	}
	return cmd
}

// openEdit opens the label and blocking editor on f.
func (m *Model) openEdit(f draft.Finding) {
	if err := draft.Recalibratable(f); err != nil {
		m.say(style.Warn, refusalNotice(err))
		return
	}
	m.editing, m.notice = true, ""
	m.editLabels, m.editBlocking = editLabels(f.Label), f.Blocking
	m.editPick = slices.Index(m.editLabels, f.Label)
}

// openNote opens the note input for kind, holding text.
func (m *Model) openNote(kind noteKind, text string) tea.Cmd {
	m.noting, m.noteKind, m.notice = true, kind, ""
	m.note.SetPromptFunc(0, func(textarea.PromptInfo) string { return "" })
	m.note.Reset()
	m.note.SetValue(text)

	cmd := m.note.Focus()
	m.sizeNote(0)
	return cmd
}

func (m *Model) updateNote(msg tea.KeyPressMsg) tea.Cmd {
	if m.noteKind == noteReturn {
		if cmd, ok := m.updateReturn(msg); ok {
			return cmd
		}
		return m.typeNote(msg)
	}
	switch msg.Code {
	case tea.KeyEsc:
		m.noting = false
		m.note.Blur()
		m.pickHeld = ""
		if m.noteKind == noteSend {
			m.keepNote(m.openID, m.note.Value())
		}
		return nil
	case tea.KeyEnter:
		m.noting = false
		m.note.Blur()
		if m.noteKind != noteSend {
			return m.decideWithNote(m.noteKind, m.note.Value())
		}
		id, body := m.openID, m.note.Value()
		// Kept until the note is recorded, so a refusal hands the text back for correction rather than losing it.
		m.keepNote(id, body)
		var noteID string
		return m.decideAndShow(func(d *draft.Draft) error {
			n, err := draft.SendBack(d, id, body, m.cfg.Now())
			noteID = n.ID
			return err
		}, func() string {
			delete(m.keptNotes, id)
			return fmt.Sprintf("%s %s %s as %s; %s has it", m.glyphs.Note, id, m.ui.word(m, "sent back"), noteID, m.ui.word(m, "the agent"))
		})
	}
	return m.typeNote(msg)
}

// decideWithNote accepts or excludes the open finding with text as its note or reason. A refusal hands the text back
// in the input, since nothing else keeps it.
func (m *Model) decideWithNote(kind noteKind, text string) tea.Cmd {
	id, key := m.openID, m.pickHeld
	var closed []string
	decide := func(d *draft.Draft) (err error) {
		closed, err = draft.AcceptWithNote(d, id, key, text, m.cfg.Now())
		return err
	}
	notice := func() string {
		word := "accepted"
		if key != "" {
			word += " with " + key
		}
		return decidedNotice(m.glyphs.Sep, m.glyphs.Accepted, id, word, closed, draft.NoteResolved)
	}
	if kind == noteExclude {
		decide = func(d *draft.Draft) (err error) {
			closed, err = draft.ExcludeWithReason(d, id, text, m.cfg.Now())
			return err
		}
		notice = func() string {
			return decidedNotice(m.glyphs.Sep, m.glyphs.Excluded, id, m.ui.word(m, "excluded"), closed, draft.NoteDismissed)
		}
	}
	cmd, recorded := m.decideAndMove(decide, notice)
	if recorded {
		m.pickHeld = ""
	}
	if recorded || m.err != nil || m.openID != id {
		return cmd
	}
	refused, refusedKind := m.notice, m.noticeKind
	var open tea.Cmd
	if f, _ := m.openedFinding(); kind == noteAccept && len(f.Options) > 0 && m.refused == refusal.Version {
		// The finding changed while the note was typed: a held pick named an option as it was shown, and a finding that
		// gained options needs a pick, so the human picks from the options as they are now. Any other refusal is about
		// the note's words, so the note opens again with its pick.
		m.noting, m.pickHeld, m.pickNote = false, "", text
		m.note.Blur()
		open = m.openPick(pickAcceptNote)
	} else {
		if len(f.Options) == 0 {
			m.pickHeld = ""
		}
		open = m.openNote(kind, text)
	}
	m.notice, m.noticeKind = refused, refusedKind
	return tea.Batch(cmd, open)
}

func (m *Model) typeNote(msg tea.Msg) tea.Cmd {
	// The footer offers ctrl+u as clear, where the input's own binding deletes only what is before the cursor.
	if isClearKey(msg) {
		m.note.Reset()
		m.sizeNote(0)
		return nil
	}
	// A note is one line, and a reason refuses a Unicode line break, so each reads as a space, as in the risk reason.
	msg, count := normalizeInput(unicodeBreaks(msg), " ")
	m.sizeNote(count + 1)
	var cmd tea.Cmd
	m.note, cmd = m.note.Update(msg)
	m.sizeNote(0)
	return cmd
}

// normalizeInput preserves paste events so pasted key names remain literal text.
func normalizeInput(msg tea.Msg, newline string) (tea.Msg, int) {
	normalize := strings.NewReplacer("\r\n", newline, "\r", newline, "\n", newline, "\t", " ")
	switch input := msg.(type) {
	case tea.KeyPressMsg:
		input.Text = normalize.Replace(input.Text)
		return input, len([]rune(input.Text))
	case tea.PasteMsg:
		input.Content = normalize.Replace(input.Content)
		return input, len([]rune(input.Content))
	}
	return msg, 0
}

// keepNote holds text left in the note box for its finding, and forgets a box left empty.
func (m *Model) keepNote(id, text string) {
	if strings.TrimSpace(text) == "" {
		delete(m.keptNotes, id)
		return
	}
	m.keptNotes[id] = text
}

// updateEdit drives the editor row. Arrows move the label rather than the finding, so the row cannot outlive the
// finding it was opened on.
func (m *Model) updateEdit(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		m.editing = false
	case "left", "h":
		m.editPick = (m.editPick + len(m.editLabels) - 1) % len(m.editLabels)
	case "right", "l":
		m.editPick = (m.editPick + 1) % len(m.editLabels)
	case "space":
		m.editBlocking = !m.editBlocking
	case "enter":
		m.editing = false
		id, label, blocking := m.openID, m.editLabels[m.editPick], m.editBlocking
		changed, disposition := false, ""
		return m.decideAndStay(func(d *draft.Draft) error {
			_, err := draft.Recalibrate(d, id, label, blocking, m.diff, m.rules, m.cfg.Now())
			if err == nil {
				changed, disposition = true, draft.Dispositions(d)[id]
			}
			return err
		}, func() string {
			if !changed {
				return ""
			}
			return editedNotice(m.glyphs, id, label, blocking, disposition)
		})
	}
	return nil
}

// editLabels are the documented labels, then the finding's own when it is none of them, so cycling never loses a
// custom label or the absence of one.
func editLabels(current string) []string {
	labels := []string{"issue", "suggestion", "question"}
	if !slices.Contains(labels, current) {
		labels = append(labels, current)
	}
	return labels
}

func labelText(label string) string {
	if label == "" {
		return "no label"
	}
	return render.ForDisplay(label)
}

func blockingText(blocking bool) string {
	if blocking {
		return "blocking"
	}
	return "not blocking"
}

// editedNotice says what was saved and which decision survived it, since an accepted finding publishes with the edit.
func editedNotice(g GlyphSet, id, label string, blocking bool, disposition string) string {
	out := fmt.Sprintf("%s %s is now %s, %s", g.Note, id, labelText(label), blockingText(blocking))
	if disposition == draft.DispositionAccepted || disposition == draft.DispositionExcluded {
		out += " " + g.Sep + " still " + disposition
	}
	return out
}

// editView is the metadata editor in its own pane under the finding. The chosen label is bracketed as well as
// colored, so it reads under NO_COLOR.
func (m *Model) editView() []string {
	parts := []string{m.styles.Secondary().Render("Label:")}
	for i, l := range m.editLabels {
		if i == m.editPick {
			parts = append(parts, m.styles.Emphasis(m.styles.Accent).Render("["+labelText(l)+"]"))
			continue
		}
		parts = append(parts, m.styles.Text().Render(" "+labelText(l)+" "))
	}
	box := m.styles.Checkbox(m.editBlocking)
	blocking := m.styles.Text().Render(box + " blocking")
	if m.editBlocking {
		blocking = m.styles.BlockingMark().Render(box + " " + m.glyphs.Blocking + " blocking")
	}
	width, _ := style.PaneInner(m.width, 0)
	lines := append(m.partLines(parts, 1, width), blocking)
	return m.styles.Pane(style.Pane{Width: m.width, Height: len(lines) + style.PaneRows, Lines: lines,
		Titles: style.PaneTitles{TopLeft: "Edit " + m.openID}, Tone: style.ToneNote, Focus: true})
}

// sizeNote fits the note input inside its pane, as tall as its wrapped text plus extra rows.
func (m *Model) sizeNote(extra int) {
	width, _ := style.PaneInner(m.width, 0)
	m.note.SetWidth(max(1, width))
	m.note.SetHeight(m.note.LineInfo().Height + extra)
}

// noteRowsShown is the note's text rows on screen: capped at a third of the window, so a long note shows the rows
// ending at the cursor's.
func (m *Model) noteRowsShown() []string {
	rows := strings.Split(m.styles.Render(m.note.View()), "\n")
	markCaret(rows, m.note.Cursor())
	if limit := max(1, m.height/3); len(rows) > limit {
		start := min(max(0, m.note.LineInfo().RowOffset-limit+1), len(rows)-limit)
		rows = rows[start : start+limit]
	}
	return rows
}

// noteView is the note composer, a pane under the finding: a send-back note, an accept note or an exclude reason.
func (m *Model) noteView() []string {
	rows := m.noteRowsShown()
	title, enter := m.ui.word(m, "Send back")+" "+m.openID, "enter sends"
	switch m.noteKind {
	case noteAccept:
		title, enter = "Tweak "+m.openID+": accept with a note", "enter accepts"
		if m.pickHeld != "" {
			title = "Tweak " + m.openID + ": accept " + m.pickHeld + " with a note"
		}
	case noteExclude:
		title, enter = "Reject "+m.openID+", with a reason if you like", "enter rejects"
	case noteReturn:
		title, enter = "Return to "+m.applier()+", with a closing note if you like", "enter returns"
	}
	way := m.styles.HintTitle(enter + " " + m.glyphs.Sep + " esc cancels")
	return m.styles.Pane(style.Pane{Width: m.width, Height: len(rows) + style.PaneRows, Lines: rows,
		Titles: style.PaneTitles{TopLeft: title, BottomRight: way}, Tone: style.ToneNote, Focus: true})
}

// noteVerb is what enter does in the note input.
func (m *Model) noteVerb() string {
	switch m.noteKind {
	case noteAccept:
		return "accept"
	case noteExclude:
		return "reject"
	case noteReturn:
		return "return to " + m.applier()
	}
	return "send"
}

// editorRows is the height of the editor pane open under the finding, if any.
func (m *Model) editorRows() int {
	switch {
	case m.noting:
		return len(m.noteRowsShown()) + style.PaneRows
	case m.picking:
		return len(m.pickView())
	case m.editing:
		return len(m.editView())
	case m.rewriting:
		return len(m.rewriteView())
	case m.riskEditing:
		return len(m.riskView())
	}
	return 0
}

// decideAndStay records a change that does not settle the finding (a restore, a note resolved or dismissed, an
// edit), so the view stays where the result can be seen. success builds the notice after fn has run, so it can name
// what fn created.
func (m *Model) decideAndStay(fn func(*draft.Draft) error, success func() string) tea.Cmd {
	recorded, err := m.Decide(m.openID, fn)
	if err != nil {
		return m.fail(err)
	}
	if recorded {
		m.sayDecided(success())
	}
	return m.fail(m.refreshDetail())
}

// settleAfterDecision is how long decision keys are dropped after the view moves to the next finding: longer than a
// key-repeat interval, shorter than reading a title. Tests set it to zero.
var settleAfterDecision = 250 * time.Millisecond

type settledMsg struct{}

// decideAndShow records a decision that settles the finding and opens the next one, the way n does, so a run of
// decisions needs no key between them; after the last finding it returns to the list. success builds the notice after fn has
// run, so it can name what fn created.
func (m *Model) decideAndShow(fn func(*draft.Draft) error, success func() string) tea.Cmd {
	cmd, _ := m.decideAndMove(fn, success)
	return cmd
}

// decideAndMove is decideAndShow, and reports whether the decision was recorded.
func (m *Model) decideAndMove(fn func(*draft.Draft) error, success func() string) (tea.Cmd, bool) {
	recorded, err := m.Decide(m.openID, fn)
	if err != nil {
		return m.fail(err), false
	}
	if !recorded {
		return m.fail(m.refreshDetail()), false
	}
	m.sayDecided(success())
	flash := m.flash(findingTone(draft.Dispositions(m.draft)[m.openID]))
	i := orderedIndex(m.order, m.openID)
	next := -1
	if i >= 0 {
		next = m.ui.nextAfter(m, i)
	}
	if next < 0 {
		m.listAfterLast(i)
		return tea.Batch(flash, m.ui.atList(m)), true
	}
	notice, kind := m.notice, m.noticeKind
	cmd := m.fail(m.openFinding(m.order[next].ID))
	// The notice names what was just recorded, so it survives the move to the finding after it.
	m.notice, m.noticeKind = notice, kind
	if m.cfg.Screen != nil {
		return tea.Batch(cmd, flash), true
	}
	m.settling = true
	return tea.Batch(cmd, flash, tea.Tick(settleAfterDecision, func(time.Time) tea.Msg { return settledMsg{} })), true
}

// listAfterLast returns to the list once the last finding is decided, since publishing and anything skipped both
// start there. The cursor lands on the first finding still pending, or stays on the last one, at index last, when
// none is. The decision's notice stays, so the list says what just happened.
func (m *Model) listAfterLast(last int) {
	m.view, m.cursor = viewList, max(0, last)
	dispositions := draft.Dispositions(m.draft)
	for j, f := range m.order {
		if dispositions[f.ID] == draft.DispositionPending {
			m.cursor = j
			break
		}
	}
}

// flashFor is how long a decision's notice shows as a solid tab before it reads as plain text: long enough to catch
// the eye, short enough to be over before the next key.
var flashFor = 400 * time.Millisecond

// flashEnded ends the flash of the notice generation it was scheduled for, and nothing newer.
type flashEnded struct{ gen int }

// flash makes the current notice a solid tab in tone until its timer ends it.
func (m *Model) flash(tone style.Tone) tea.Cmd {
	m.flashGen, m.flashTone = m.noticeGen, tone
	gen := m.noticeGen
	return tea.Tick(flashFor, func(time.Time) tea.Msg { return flashEnded{gen} })
}

func (m *Model) detailView() string {
	f, _ := m.openedFinding()
	footer := m.detailFooter()
	m.sizeDetail()
	width, _ := style.PaneInner(m.width, 0)
	title, tone := m.detailTitle(f)
	pane := style.Pane{Width: m.width, Height: m.bodyRows(len(footer)) - m.editorRows(), Tone: tone,
		Titles: style.PaneTitles{TopLeft: title, BottomRight: m.detailPosition()}}
	room := m.withBorderNotice(&pane)
	notice := m.noticeRows(width, room)
	lines := strings.Split(m.body.View(), "\n")
	_, inner := style.PaneInner(0, pane.Height)
	head := m.pinnedHead(inner, len(notice))
	pane.Lines = append(slices.Clip(head), m.withNotice(lines[:min(len(lines), m.body.Height())], notice, inner-len(head))...)
	pane.Scroll = style.Scroll{Offset: m.body.YOffset(), Visible: m.body.Height(), Total: m.body.TotalLineCount(), Top: len(head)}
	body := m.styles.Pane(pane)
	switch {
	case m.noting:
		body = append(body, m.noteView()...)
	case m.picking:
		body = append(body, m.pickView()...)
	case m.editing:
		body = append(body, m.editView()...)
	case m.rewriting:
		body = append(body, m.rewriteView()...)
	}
	return m.shell(body, footer)
}

// detailTitle leads with the list's glyph and says the disposition, and an open note, in their status colors; the
// border and the id take the finding's tone, which it returns.
func (m *Model) detailTitle(f draft.Finding) (string, style.Tone) {
	disposition := draft.Dispositions(m.draft)[f.ID]
	_, open := firstOpenNote(m.draft, f.ID)
	tone := findingTone(disposition)
	edge := m.styles.ToneStyle(tone)
	glyph, mark, _ := m.styles.ReviewDisposition(disposition)
	// The statuses are chips; a chip's own padding separates it, so the separator is only for monochrome.
	sep := edge.Render(" " + m.glyphs.Sep + " ")
	if m.styles.Color {
		sep = " "
	}
	// The finding's id is the pane's name, a solid tab while the finding has the keys rather than a composer.
	id := m.styles.Emphasis(edge).Render(render.ForDisplay(f.ID))
	if !m.noting && !m.picking && !m.editing && !m.rewriting && m.styles.Color {
		id = m.styles.TitleTab(render.ForDisplay(f.ID), tone)
	}
	status := disposition
	if key := m.pickedKey(f); key != "" {
		status += " " + m.glyphs.Sep + " " + key
	}
	title := mark.Render(glyph) + " " + id + sep + m.styles.Chip(status, tone)
	if open {
		title += sep + m.styles.Chip("open note", style.ToneNote)
	}
	return title, tone
}

func (m *Model) detailPosition() string {
	_, i := m.openedFinding()
	return m.styles.HintTitle(position(i, len(m.order)))
}

// detailFooter is the footer on screen: the note or edit row's keys while one is open, the finding's otherwise.
func (m *Model) detailFooter() []string {
	switch {
	case m.noting:
		return m.keys(style.KeyGroup{{Key: "enter", Verb: m.noteVerb()}, {Key: "esc", Verb: "cancel"}, {Key: "ctrl+u", Verb: "clear"}})
	case m.picking:
		return m.pickFooter()
	case m.editing:
		return m.keys(style.KeyGroup{{Key: "enter", Verb: "save"}, {Key: m.arrows(m.glyphs.Left, m.glyphs.Right), Verb: "label"},
			{Key: "space", Verb: "blocking"}, {Key: "esc", Verb: "cancel"}})
	case m.rewriting:
		return m.keys(style.KeyGroup{{Key: "ctrl+s", Verb: "save"}, {Key: "tab", Verb: strings.Join(rewriteFields, "/")}, {Key: "esc", Verb: "cancel"}})
	}
	return m.keys(groupHints(m.detailHints())...)
}

func (m *Model) detailHints() []style.Hint {
	f, _ := m.openedFinding()
	return m.ui.detailHints(m, f)
}

// applierTitle is the applier as the subject that starts a heading.
func (m *Model) applierTitle() string {
	if who := m.applier(); who != "the agent" {
		return who
	}
	return "The agent"
}
