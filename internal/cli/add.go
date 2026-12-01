package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/spf13/cobra"

	"github.com/secondshift-labs/loupe/internal/diff"
	"github.com/secondshift-labs/loupe/internal/draft"
	"github.com/secondshift-labs/loupe/internal/mode"
	"github.com/secondshift-labs/loupe/internal/refusal"
	"github.com/secondshift-labs/loupe/internal/run"
)

const addHelp = `File one finding or a batch of findings into the run's draft.

Input (--from <file>, or --from - for stdin): one finding object or an array of them.

  {
    "title": "Retry loop can double-publish",
    "body": "Markdown. Evidence, impact, correction.",
    "location": {"path": "src/publish.go", "line": 88, "side": "RIGHT", "startLine": 80},
    "general": false,
    "label": "issue",
    "blocking": true,
    "confidence": "high",
    "severity": "major",
    "verified": "reproduced",
    "impact": "Markdown. A 502 on the first send leaves two reviews on the pull request.",
    "references": ["https://github.com/o/r/issues/12"],
    "suggestedFix": "Return the original error.",
    "lenses": ["security", "correctness"]
  }

On a local run, "options" takes the place of "proposal" when the human has to pick one of 2 or 3
real choices: [{"label": "Key the cache by head SHA", "proposal": "Markdown.", "recommended": true}, ...].
Exactly one entry is recommended, a label is at most 120 characters, and a key in an entry is
refused, since loupe numbers the entries. A finding has options or a proposal, not both. A pull
request run refuses options with input.

title and body are required. Exactly one of location or "general": true is required.
location must be in the captured diff: side RIGHT (the default) is the new file, LEFT the old
file, and startLine and line must be in the same hunk.
location may instead name a Markdown heading, {"path": "docs/plan.md", "heading": "Rollout"},
on a .md, .markdown or .mdx file: the heading's text as the file writes it, without its # marks,
matched exactly once whitespace is trimmed and collapsed. Only a top-level ATX heading counts,
and its section runs to the next heading of the same or a higher level. add stores the lines of
the one hunk that changes the section, with side RIGHT and the heading's text, from the run
alone. A heading with a line, startLine or LEFT side is refused with input. It is refused with
location when the file is not Markdown, deleted or binary, or the run was captured before
heading anchors (the fix names a line location or a general finding), no heading matches or the
section holds no change (the fix lists the headings whose section changes in exactly one hunk),
the heading appears twice (the fix gives the line ranges), or more than one hunk changes the
section (the fix says file one line-anchored finding per hunk, with each range).
label is issue, suggestion, question or any other word of letters, digits, _, . or -, at most 40
characters, kept verbatim. blocking defaults to false. confidence is high, medium or low;
severity is how bad the consequence is if it ships, highest that fits: critical (data loss, a
security hole, an outage), major (a real defect on a normal path), minor (an edge case, or a
cost paid later) or trivial (cosmetic: naming, style, a preference); verified is reproduced (you
ran or observed the failure) or plausible (you reasoned to it). body, impact and suggestedFix
must pass the Markdown allowlist, and code in a suggestedFix belongs in a fence, since the fix
is published as Markdown. references holds at most six http or https URLs with a host and no
userinfo, each at most 200 bytes with no whitespace, control or format characters, <, > or
backticks; an empty list is stored as absent; they are never fetched.
lenses names the ways of reviewing that found the finding, as the reviewer calls them: at most 8
entries, each matching ^[a-z0-9][a-z0-9-]{0,39}$. A repeated lens is dropped and the order kept;
an empty list is stored as absent. loupe gives a lens no meaning, and the published finding
names the lenses on its meta lines.
title, body, impact and suggestedFix refuse a finding id, f- and three or more digits such as
f-002, with markdown and details.rule finding-id. Ids restart at f-001 every round and the review
shows none, so name an earlier finding by its subject. A fence or an http or https URL is exempt;
a code span is not, so a codebase's own f-123 goes in a fence and the title is worded around it.
A batch is stored entirely or not at all. A refused batch checks every entry: code, message, fix
and details describe the first invalid one, whose zero-based position is details.entry, and
details.entries lists each invalid entry as {entry, code, message, fix, details?}. Each entry
reports its first defect only. Input MUST NOT carry included, decision, status or findingRev.

The flags build a single finding instead and cannot be combined with --from; --heading with
--path is the heading form.

Result (--json):
  {"loupe": 1, "ok": true, "command": "add", "run": "owner/repo#123@1",
   "dir": "/path/to/run", "version": 4,
   "findings": [{"id": "f-001", "rev": 1}]}`

var addContentFlags = []string{"title", "body", "path", "line", "start-line", "side", "heading", "general", "label", "blocking", "confidence", "severity", "verified", "impact", "reference", "suggested-fix", "proposal"}

func newAddCmd(deps Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "add",
		Short:   "File findings into the draft",
		Long:    addHelp,
		Example: "  loupe add --run owner/repo#123 --from findings.json --json\n  loupe add --title \"Typo\" --body \"Fix the spelling.\" --path README.md --line 3 --label suggestion",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runAdd(cmd, deps)
		},
	}
	f := cmd.Flags()
	f.String("from", "", "read JSON input from a file, or from stdin with -")
	f.String("title", "", "finding title")
	f.String("body", "", "finding body (Markdown)")
	f.String("path", "", "file path in the diff")
	f.Int("line", 0, "line number on --side")
	f.Int("start-line", 0, "first line of a multi-line range")
	f.String("side", "", "RIGHT (new file, default) or LEFT (old file)")
	f.String("heading", "", "a Markdown heading's text, with --path and instead of --line: the section's changed lines")
	f.Bool("general", false, "a general finding with no location")
	f.String("label", "", "issue, suggestion, question or any other word of letters, digits, _, . or -")
	f.Bool("blocking", false, "the finding blocks approval")
	f.String("confidence", "", "high, medium or low")
	f.String("severity", "", "critical, major, minor or trivial")
	f.String("verified", "", "reproduced or plausible")
	f.String("impact", "", "Markdown: what goes wrong and under what input")
	f.StringArray("reference", nil, "an http or https URL the finding rests on; repeatable, at most six")
	f.String("suggested-fix", "", "the correction, as Markdown; fence any code")
	f.String("proposal", "", "local runs only: the change the agent will make if accepted, as Markdown")
	addMutationFlags(cmd)
	return cmd
}

// addMutationFlags registers the flags every draft-changing command shares.
func addMutationFlags(cmd *cobra.Command) {
	cmd.Flags().String("by", draft.ByAgent, "who makes the change: agent or human")
	cmd.Flags().Int("expect-version", 0, "refuse unless the draft is at this version")
	cmd.Flags().String("run", "", "run reference, owner/repo#123 or owner/repo#123@2")
}

func mutationOptions(cmd *cobra.Command) (by string, expectVersion *int, err error) {
	by, _ = cmd.Flags().GetString("by")
	if by != draft.ByAgent && by != draft.ByHuman {
		return "", nil, refusal.New(refusal.Usage, fmt.Sprintf("--by must be agent or human, not %q", by), "pass --by agent or --by human")
	}
	if cmd.Flags().Changed("expect-version") {
		v, _ := cmd.Flags().GetInt("expect-version")
		expectVersion = &v
	}
	return by, expectVersion, nil
}

func runAdd(cmd *cobra.Command, deps Deps) error {
	if err := ConflictsWithFrom(cmd, addContentFlags...); err != nil {
		return err
	}
	by, expectVersion, err := mutationOptions(cmd)
	if err != nil {
		return err
	}
	dir, ref, err := resolveRun(cmd, deps, "")
	if err != nil {
		return err
	}
	target, err := run.LoadTarget(dir)
	if err != nil {
		return err
	}
	m := mode.Of(target)
	if err := checkModeFlags(cmd, m); err != nil {
		return err
	}
	inputs, failures, err := addInputs(cmd, deps, m)
	if err != nil {
		return err
	}
	dif, err := loadDiff(dir, target, slices.ContainsFunc(inputs, func(in draft.FindingInput) bool { return in.Location != nil && in.Location.Heading != nil }))
	if err != nil {
		return err
	}
	var added []draft.Finding
	d, err := draft.Mutate(dir, "add", expectVersion, deps.Getenv, func(d *draft.Draft) error {
		// Inside Mutate so a stale --expect-version is refused first, as it is for entries that fail validation.
		if len(failures) > 0 {
			return draft.CheckBatch(inputs, failures, dif, m.Rules())
		}
		var addErr error
		added, addErr = draft.Add(d, inputs, dif, m.Rules(), by, deps.Now().UTC())
		return addErr
	})
	if err != nil {
		return err
	}
	results := make([]map[string]any, 0, len(added))
	ordered := make([]string, 0, len(added))
	for _, f := range added {
		results = append(results, map[string]any{"id": f.ID, "rev": f.Rev})
		ordered = append(ordered, f.ID)
	}
	if wantJSON(cmd) {
		return writeSuccess(deps.Stdout, commandName(cmd), *invocationOf(cmd), &d.Version, map[string]any{"findings": results})
	}
	s := deps.outStyle()
	return printDone(deps, fmt.Sprintf("Added %s to %s", ids(s, ordered...), s.Accent.Render(ref.String())), d.Version)
}

// addInputs returns the entries of a batch that could not be read as findings alongside the ones that could, so the
// refusal can also name the entries that are invalid for other reasons.
func addInputs(cmd *cobra.Command, deps Deps, m mode.Mode) ([]draft.FindingInput, []draft.EntryFailure, error) {
	f := cmd.Flags()
	if f.Changed("from") {
		from, _ := f.GetString("from")
		raw, err := readInput("add", from, deps.Stdin)
		if err != nil {
			return nil, nil, err
		}
		if err := checkModeKeys(raw, m); err != nil {
			return nil, nil, err
		}
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) > 0 && trimmed[0] == '[' {
			var entries []json.RawMessage
			if err := json.Unmarshal(trimmed, &entries); err != nil {
				return nil, nil, malformed(err, len(trimmed), inputFix("add"))
			}
			if len(entries) == 0 {
				return nil, nil, refusal.New(refusal.Input, "input is an empty array; it holds no findings", "see loupe add --help for the input shape")
			}
			// Each entry decodes on its own so a forbidden field, unknown field or wrong type names the entry it is in, and
			// every invalid entry is collected rather than only the first.
			inputs := make([]draft.FindingInput, len(entries))
			var failures []draft.EntryFailure
			for i, entry := range entries {
				if err := DecodeInput("add", "-", bytes.NewReader(entry), &inputs[i]); err != nil {
					failures = append(failures, draft.EntryFailure{Entry: i, Err: err, Decoding: true})
				}
			}
			return inputs, failures, nil
		}
		var input draft.FindingInput
		if err := DecodeInput("add", "-", bytes.NewReader(trimmed), &input); err != nil {
			return nil, nil, err
		}
		return []draft.FindingInput{input}, nil, nil
	}

	in := draft.FindingInput{}
	in.Title, _ = f.GetString("title")
	in.Body, _ = f.GetString("body")
	in.General, _ = f.GetBool("general")
	in.Label, _ = f.GetString("label")
	in.Blocking, _ = f.GetBool("blocking")
	in.Confidence, _ = f.GetString("confidence")
	in.Severity, _ = f.GetString("severity")
	in.Verified, _ = f.GetString("verified")
	in.Impact, _ = f.GetString("impact")
	in.References, _ = f.GetStringArray("reference")
	in.SuggestedFix, _ = f.GetString("suggested-fix")
	in.Proposal, _ = f.GetString("proposal")
	if f.Changed("path") || f.Changed("line") || f.Changed("start-line") || f.Changed("side") || f.Changed("heading") {
		in.Location = locationFlags(cmd)
	}
	return []draft.FindingInput{in}, nil, nil
}

// locationFlags builds the location add and edit read from their flags.
func locationFlags(cmd *cobra.Command) *draft.LocationInput {
	f := cmd.Flags()
	loc := &draft.LocationInput{}
	loc.Path, _ = f.GetString("path")
	loc.Line, _ = f.GetInt("line")
	loc.StartLine, _ = f.GetInt("start-line")
	loc.Side, _ = f.GetString("side")
	if f.Changed("heading") {
		heading, _ := f.GetString("heading")
		loc.Heading = &heading
	}
	return loc
}

// loadDiff reads pr.diff once per command; the diff is the only authority for locations. headings also reads the
// outline, only when an input names a heading, so a damaged outline never refuses a line location.
func loadDiff(dir string, target run.Target, headings bool) (*diff.Diff, error) {
	d, err := run.LoadDiff(dir, target)
	if err != nil || !headings {
		return d, err
	}
	if d.Outline, err = run.LoadOutline(dir); err != nil {
		return nil, err
	}
	return d, nil
}
