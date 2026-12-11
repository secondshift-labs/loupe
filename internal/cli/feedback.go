package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/secondshift-labs/loupe/internal/draft"
	"github.com/secondshift-labs/loupe/internal/mode"
	"github.com/secondshift-labs/loupe/internal/style"
)

const feedbackHelp = `Read what the human sent back: notes with their replies, dispositions and readiness.

A finding the human sent back has an open note and is pending. Revise it with loupe edit or
withdraw it with loupe edit <id> --exclude --reason <text> --reason-code conceded, then answer
with loupe reply <note-id>. Only the human resolves or dismisses a note, in loupe review.

A finding that is not included carries withdrawReason, the reason it was last withdrawn with,
when it has one.

Result (--json):
  {"loupe": 1, "ok": true, "command": "feedback", "run": "owner/repo#123@1",
   "dir": "/path/to/run", "version": 6,
   "readiness": {"ready": false, "accepted": ["f-001"], "pending": ["f-002"], "excluded": [],
                 "withdrawn": ["f-003"], "openNotes": ["n-001"]},
   "notes": [{"id": "n-001", "findingId": "f-002", "status": "open", "body": "Show the evidence.",
              "at": "2026-09-13T12:00:00Z", "replies": [{"id": "r-001", "noteId": "n-001",
              "body": "Added.", "by": "agent", "at": "2026-09-13T12:05:00Z"}]}],
   "findings": [{"id": "f-001", "title": "Retry loop can double-publish", "disposition": "accepted", "rev": 1},
                {"id": "f-003", "title": "Rename the helper", "disposition": "withdrawn", "rev": 2,
                 "withdrawReason": {"text": "Naming only.", "code": "no-runtime-effect"}}]}

On a local run the result adds "returned", true once the human returned the decisions, and
"groups", the decided findings sorted by what the agent does with each:
  "groups": {"apply": [...], "applyWithChanges": [...], "excluded": [...], "withdrawn": [...]}
Each entry is {"id", "title", "body", "proposal"?, "choice"?: {"key", "label"}, "label"?, "severity"?, "general", "path"?,
"location"?: {"path", "line", "startLine"?, "heading"?}, "thread": [{"id", "body", "at", "status",
"replies": [{"id", "body", "by", "at"}]}]}, where path is the absolute file to edit. apply holds
accepted findings to apply as proposed. For a finding with options, "proposal" is the option
the human picked and "choice" names it. applyWithChanges holds accepted findings the human
rewrote, or accepted with a note, carried as "suggestion", which wins over the proposal.
excluded holds what the human rejected, with "reason" when one was given: change nothing.
withdrawn holds what the agent withdrew, with "withdrawReason": nothing to do.`

func newFeedbackCmd(deps Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "feedback",
		Short:   "Read the human's notes, dispositions and readiness",
		Long:    feedbackHelp,
		Example: "  loupe feedback --run owner/repo#123 --json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runFeedback(cmd, deps)
		},
	}
	cmd.Flags().String("run", "", "run reference, owner/repo#123 or owner/repo#123@2")
	return cmd
}

func runFeedback(cmd *cobra.Command, deps Deps) error {
	dir, ref, err := resolveRun(cmd, deps, "")
	if err != nil {
		return err
	}
	d, err := draft.Load(dir)
	if err != nil {
		return err
	}
	m, err := runMode(dir)
	if err != nil {
		return err
	}
	if !wantJSON(cmd) {
		return printFeedback(deps, ref.String(), m.End(), d)
	}
	payload, err := m.Feedback(d, dir)
	if err != nil {
		return err
	}
	return writeSuccess(deps.Stdout, commandName(cmd), *invocationOf(cmd), &d.Version, payload)
}

// printFeedback is the text form; end is the verb the run ends with, as the mode names it.
func printFeedback(deps Deps, ref, end string, d *draft.Draft) error {
	s, width := deps.outStyle(), deps.width()
	readiness := draft.ReadinessOf(d)
	var b strings.Builder
	line := header(s, width, ref, "") + "  " + s.Dim.Render(fmt.Sprintf("draft version %d", d.Version))
	state := s.ReadyTo(end, readiness.Ready, len(readiness.Pending), len(readiness.OpenNotes))
	// The readiness takes a line of its own rather than wrap the header.
	sep := "  "
	if style.Width(line)+2+style.Width(state) > width {
		sep = "\n"
	}
	fmt.Fprintf(&b, "%s%s%s\n", line, sep, state)
	if len(d.Notes) == 0 {
		fmt.Fprintf(&b, "\n%s\n%s\n", s.Heading("notes"), s.Dim.Render("  (none)"))
	}
	for _, open := range []bool{true, false} {
		writeNotes(&b, s, width, d, open)
	}
	fmt.Fprintf(&b, "\n%s\n", s.Heading("findings"))
	dispositions := draft.Dispositions(d)
	for _, f := range d.Findings {
		glyph, word, kind := s.Disposition(dispositions[f.ID])
		meta := s.Dim.Render(fmt.Sprintf("%s rev %d", style.Pad(word, 10), f.Rev))
		if kind == style.Warn {
			meta = s.Warn.Render(style.Pad(word, 10)) + " " + s.Dim.Render(fmt.Sprintf("rev %d", f.Rev))
		}
		title := oneLine(f.Title)
		if f.Blocking {
			title = s.Bad.Render(s.Glyphs.Blocking) + " " + title
		}
		line := fmt.Sprintf("%s %s  %s  %s", s.Of(kind).Render(glyph), s.Accent.Render(oneLine(f.ID)), meta, title)
		if kind == style.Dim {
			line = s.Dim.Render(fmt.Sprintf("%s %s  %s rev %d  %s", glyph, oneLine(f.ID), style.Pad(word, 10), f.Rev, oneLine(f.Title)))
		}
		fmt.Fprintf(&b, "%s\n", s.TruncRight(line, width))
	}
	fmt.Fprintf(&b, "\n%s\n", next(s, width, "Replies never resolve a note or accept a finding; the human decides in", "loupe review "+oneLine(ref)))
	_, err := io.WriteString(deps.Stdout, b.String())
	return err
}

// writeNotes puts open notes before closed ones because an open note is what the agent has to act on.
func writeNotes(b *strings.Builder, s style.Style, width int, d *draft.Draft, open bool) {
	heading := "open notes"
	if !open {
		heading = "closed notes"
	}
	wroteHeading := false
	for _, n := range d.Notes {
		if (n.Status == draft.NoteOpen) != open {
			continue
		}
		if !wroteHeading {
			fmt.Fprintf(b, "\n%s\n", s.Heading(heading))
			wroteHeading = true
		}
		id := fmt.Sprintf("%s %s", s.Glyphs.Note, oneLine(n.ID))
		if !open {
			fmt.Fprintf(b, "%s\n", s.Dim.Render(fmt.Sprintf("%s on %s  %s  %s", id, oneLine(n.FindingID), noteStatusCell(s, n.Status), oneLine(n.Body))))
			continue
		}
		fmt.Fprintf(b, "%s on %s  %s\n", s.Note.Render(id), s.Accent.Render(oneLine(n.FindingID)), s.Dim.Render(oneLine(n.Status)))
		fmt.Fprintf(b, "%s\n", s.Wrap(text(n.Body), width, "  "))
		for _, r := range mode.RepliesTo(d, n.ID) {
			id, by := oneLine(r.ID), oneLine(r.By)
			lead := fmt.Sprintf("  %s %s by %s  ", s.Glyphs.Reply, id, by)
			painted := "  " + s.Note.Render(s.Glyphs.Reply+" "+id) + " " + s.Dim.Render("by "+by) + "  "
			fmt.Fprintf(b, "%s%s\n", painted, strings.TrimLeft(s.Wrap(text(r.Body), width, strings.Repeat(" ", style.Width(lead))), " "))
		}
	}
}

// noteStatusCell is how a note closed, behind the glyph of the decision that closed it.
func noteStatusCell(s style.Style, status string) string {
	switch status {
	case draft.NoteResolved:
		return s.Glyphs.Accepted + " " + status
	case draft.NoteDismissed:
		return s.Glyphs.Excluded + " " + status
	}
	return oneLine(status)
}
