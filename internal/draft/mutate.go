package draft

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/secondshift-labs/loupe/internal/diff"
	"github.com/secondshift-labs/loupe/internal/markdown"
	"github.com/secondshift-labs/loupe/internal/refusal"
	"github.com/secondshift-labs/loupe/internal/severity"
)

// FindingInput is the add input in contracts/cli.md. It has no included field because only the human changes that.
type FindingInput struct {
	Title        string         `json:"title"`
	Body         string         `json:"body"`
	Location     *LocationInput `json:"location,omitempty"`
	General      bool           `json:"general,omitempty"`
	Label        string         `json:"label,omitempty"`
	Blocking     bool           `json:"blocking,omitempty"`
	Confidence   string         `json:"confidence,omitempty"`
	Severity     string         `json:"severity,omitempty"`
	Verified     string         `json:"verified,omitempty"`
	Impact       string         `json:"impact,omitempty"`
	References   []string       `json:"references,omitempty"`
	SuggestedFix string         `json:"suggestedFix,omitempty"`
	Proposal     string         `json:"proposal,omitempty"`
	Options      []OptionInput  `json:"options,omitempty"`
	Lenses       []string       `json:"lenses,omitempty"`
}

// OptionInput is one option as add and edit read it. Loupe assigns the key.
type OptionInput struct {
	Label       string `json:"label"`
	Proposal    string `json:"proposal"`
	Recommended bool   `json:"recommended,omitempty"`
}

// LocationInput is a location as add and edit read it: a line form, or a heading anchor that resolves to one.
type LocationInput struct {
	Path      string `json:"path"`
	Side      string `json:"side"`
	Line      int    `json:"line"`
	StartLine int    `json:"startLine,omitempty"`
	// Heading is a pointer so an empty heading is refused rather than read as a line form with no line.
	Heading *string `json:"heading,omitempty"`
}

const inputFix = "see loupe add --help for the input shape"

// LabelPattern keeps labels free of Markdown punctuation, because an inline comment's summary line is a Markdown
// paragraph. The renderer escapes the label there too, so this is a second line of defense, not the only one.
const LabelPattern = `^[\p{L}\p{N}][\p{L}\p{N}_.-]*$`

const maxLabelRunes = 40

var labelRE = regexp.MustCompile(LabelPattern)

// ValidateLabel accepts the empty label, which means no label.
func ValidateLabel(label string) error {
	if label == "" || (labelRE.MatchString(label) && utf8.RuneCountInString(label) <= maxLabelRunes) {
		return nil
	}
	return refusal.New(refusal.Input,
		fmt.Sprintf("label %q must match %s and be at most %d characters", label, LabelPattern, maxLabelRunes), inputFix)
}

const maxReferences = 6

const maxReferenceBytes = 200

// ValidateReferences accepts an empty list. A reference is rendered as a Markdown link to <url>, so whitespace,
// control characters, angle brackets and backticks are refused: any of them would end or break the destination. fix
// names the command that repairs the finding, which differs between add and a recheck at publish.
func ValidateReferences(refs []string, fix string) error {
	if len(refs) > maxReferences {
		return refusal.New(refusal.Input, fmt.Sprintf("references has %d entries; at most %d are allowed", len(refs), maxReferences), fix)
	}
	for i, ref := range refs {
		if err := validateReference(ref); err != nil {
			return refusal.New(refusal.Input, fmt.Sprintf("references[%d] %q %s", i, ref, err), fix)
		}
	}
	return nil
}

func validateReference(ref string) error {
	if len(ref) > maxReferenceBytes {
		return fmt.Errorf("is over %d bytes", maxReferenceBytes)
	}
	for _, r := range ref {
		// Format characters cover the bidi overrides that make a URL display a host it does not point to.
		if unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '<' || r == '>' || r == '`' {
			return errors.New("must not contain whitespace, control or format characters, <, > or `")
		}
	}
	u, err := url.Parse(ref)
	// Hostname, not Host: url.Parse gives https://:80 the Host ":80", which names no host.
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return errors.New("must be an http or https URL with a host")
	}
	// user@host reads as the user part's host to anyone who stops at the first slash.
	if u.User != nil {
		return errors.New("must not carry userinfo before the host")
	}
	return nil
}

func validateSeverity(word string) error {
	if word == "" || slices.Contains(severity.Order[:], word) {
		return nil
	}
	return refusal.New(refusal.Input, fmt.Sprintf("severity %q must be critical, major, minor or trivial", word), inputFix)
}

// Add validates every entry before appending any, so a batch is stored entirely or not at all.
func Add(d *Draft, inputs []FindingInput, dif *diff.Diff, rules Rules, by string, now time.Time) ([]Finding, error) {
	if by == "" {
		by = ByAgent
	}
	locations, err := checkBatch(inputs, nil, dif, rules)
	if err != nil {
		return nil, err
	}
	added := make([]Finding, 0, len(inputs))
	for i, in := range inputs {
		f := Finding{
			ID:           NextFindingID(d),
			Rev:          1,
			Title:        in.Title,
			Body:         in.Body,
			General:      in.General,
			Label:        in.Label,
			Blocking:     in.Blocking,
			Confidence:   in.Confidence,
			Severity:     in.Severity,
			Verified:     in.Verified,
			Impact:       in.Impact,
			SuggestedFix: in.SuggestedFix,
			Proposal:     in.Proposal,
			By:           by,
			Included:     true,
			CreatedAt:    now,
			UpdatedAt:    now,
			History:      []HistoryEntry{},
		}
		if len(in.References) > 0 {
			f.References = slices.Clone(in.References)
		}
		f.Lenses, _ = NormalizeLenses(in.Lenses, "lenses", inputFix)
		for k, o := range in.Options {
			f.Options = append(f.Options, Option{Key: strconv.Itoa(k + 1), Label: o.Label, Proposal: o.Proposal, Recommended: o.Recommended})
		}
		f.Location = locations[i]
		d.Findings = append(d.Findings, f)
		added = append(added, f)
	}
	return added, nil
}

// validateInput returns the location to store, which for a heading anchor is the range it resolved to.
func validateInput(in FindingInput, dif *diff.Diff, rules Rules) (*FindingLocation, error) {
	if err := validateFields(in, rules); err != nil {
		return nil, err
	}
	if in.Location == nil {
		return nil, nil
	}
	return resolveLocation(*in.Location, dif)
}

func validateFields(in FindingInput, rules Rules) error {
	switch {
	case strings.TrimSpace(in.Title) == "":
		return refusal.New(refusal.Input, "title is required and must not be empty", inputFix)
	case strings.TrimSpace(in.Body) == "":
		return refusal.New(refusal.Input, "body is required and must not be empty", inputFix)
	case in.Location != nil && in.General:
		return refusal.New(refusal.Input, `a finding has either location or "general": true, not both`, inputFix)
	case in.Location == nil && !in.General:
		return refusal.New(refusal.Input, `a finding needs a location or "general": true`, inputFix)
	}
	if rules.GeneralOnly && in.Location != nil {
		return refusal.New(refusal.Location, `this run accepts only general findings; it was captured with --no-files`, `use "general": true`)
	}
	if in.Proposal != "" {
		if !rules.AllowProposal {
			return refusal.New(refusal.Input, "proposal applies only to local runs", `use "suggestedFix" instead`)
		}
		if err := markdown.Check(in.Proposal, markdown.Proposal, "loupe edit <id> --from -"); err != nil {
			return err
		}
	}
	if in.Options != nil {
		if !rules.AllowProposal {
			return refusal.New(refusal.Input, "options apply only to local runs", `use "suggestedFix" instead`)
		}
		if err := checkOptions(in.Options, in.Proposal != ""); err != nil {
			return err
		}
	}
	if err := ValidateLabel(in.Label); err != nil {
		return err
	}
	switch in.Confidence {
	case "", "high", "medium", "low":
	default:
		return refusal.New(refusal.Input, fmt.Sprintf("confidence %q must be high, medium or low", in.Confidence), inputFix)
	}
	if err := validateSeverity(in.Severity); err != nil {
		return err
	}
	switch in.Verified {
	case "", "reproduced", "plausible":
	default:
		return refusal.New(refusal.Input, fmt.Sprintf("verified %q must be reproduced or plausible", in.Verified), inputFix)
	}
	if err := ValidateReferences(in.References, inputFix); err != nil {
		return err
	}
	if _, err := NormalizeLenses(in.Lenses, "lenses", inputFix); err != nil {
		return err
	}
	if err := markdown.Check(in.Body, markdown.Body, "loupe edit <id> --from -"); err != nil {
		return err
	}
	if in.Impact != "" {
		if err := markdown.Check(in.Impact, markdown.Impact, "loupe edit <id> --from -"); err != nil {
			return err
		}
	}
	if in.SuggestedFix != "" {
		if err := markdown.Check(in.SuggestedFix, markdown.SuggestedFix, "loupe edit <id> --from -"); err != nil {
			return err
		}
	}
	return nil
}

const maxOptionLabelRunes = 120

// checkOptions holds options to the shape rules: 2 or 3 entries, exactly one recommended, never beside a proposal,
// and each with a label of at most 120 characters and a proposal that passes the proposal Markdown check.
func checkOptions(options []OptionInput, hasProposal bool) error {
	if hasProposal {
		return refusal.New(refusal.Input, "a finding has options or a proposal, not both", `drop "proposal", or send "proposal": null when editing`)
	}
	if len(options) < 2 || len(options) > 3 {
		return refusal.New(refusal.Input, "options needs 2 or 3 entries", inputFix)
	}
	recommended := 0
	for i, o := range options {
		if o.Recommended {
			recommended++
		}
		if strings.TrimSpace(o.Label) == "" || strings.TrimSpace(o.Proposal) == "" {
			return refusal.New(refusal.Input, fmt.Sprintf("option %d needs a label and a proposal", i+1), inputFix)
		}
		if utf8.RuneCountInString(o.Label) > maxOptionLabelRunes {
			return refusal.New(refusal.Input, "option label is longer than 120 characters", "shorten the label so a picker row fits on one line")
		}
		if err := markdown.Check(o.Proposal, markdown.Proposal, "loupe edit <id> --from -"); err != nil {
			return err
		}
	}
	if recommended != 1 {
		return refusal.New(refusal.Input, "exactly one option must be recommended", `set "recommended": true on one option`)
	}
	return nil
}

// resolveLocation checks a location against the stored diff, and resolves a heading anchor against the outline.
func resolveLocation(in LocationInput, dif *diff.Diff) (*FindingLocation, error) {
	if in.Heading != nil {
		switch {
		case in.Line != 0 || in.StartLine != 0:
			return nil, refusal.New(refusal.Input, "a heading anchor carries no line or startLine; loupe resolves them from the heading", inputFix)
		case in.Side != "" && in.Side != SideRight:
			return nil, refusal.New(refusal.Input,
				fmt.Sprintf("a heading anchor is on side RIGHT, the new file, not %q; use a line location for side LEFT", in.Side), inputFix)
		case strings.TrimSpace(*in.Heading) == "":
			return nil, refusal.New(refusal.Input, "heading is empty; name the heading's text without its # marks", inputFix)
		}
		start, line, err := dif.ResolveHeading(in.Path, *in.Heading)
		if err != nil {
			return nil, err
		}
		return &FindingLocation{Path: in.Path, Side: SideRight, Line: line, StartLine: start, Heading: markdown.NormalizeHeading(*in.Heading)}, nil
	}
	side := in.Side
	switch side {
	case "":
		side = SideRight
	case SideRight, SideLeft:
	default:
		return nil, refusal.New(refusal.Input, fmt.Sprintf("side %q must be RIGHT or LEFT", side), inputFix)
	}
	if err := dif.Validate(in.Path, side, in.Line, in.StartLine); err != nil {
		return nil, err
	}
	return &FindingLocation{Path: in.Path, Side: side, Line: in.Line, StartLine: in.StartLine}, nil
}

// checkFindingIDs refuses a finding id in the title, body, impact, suggested fix or proposal, in that order. Edit
// passes "" for a field it leaves unchanged, so a finding stored before the check stays editable.
func checkFindingIDs(title, body, impact, fix, proposal string, options []OptionInput, retry string) error {
	if err := markdown.TitleFindingIDs(title, retry); err != nil {
		return err
	}
	if err := markdown.FindingIDs(body, markdown.Body, retry); err != nil {
		return err
	}
	if err := markdown.FindingIDs(impact, markdown.Impact, retry); err != nil {
		return err
	}
	if err := markdown.FindingIDs(fix, markdown.SuggestedFix, retry); err != nil {
		return err
	}
	if err := markdown.FindingIDs(proposal, markdown.Proposal, retry); err != nil {
		return err
	}
	for _, o := range options {
		if err := markdown.TitleFindingIDs(o.Label, retry); err != nil {
			return err
		}
		if err := markdown.FindingIDs(o.Proposal, markdown.Proposal, retry); err != nil {
			return err
		}
	}
	return nil
}

// EntryFailure is one batch entry that was refused before or during validation.
type EntryFailure struct {
	Entry int
	Err   error
	// Decoding marks a failure to read the entry as a finding at all, which the message names as an input entry.
	Decoding bool
}

// CheckBatch validates every input not already in failed and refuses once, naming every invalid entry, so a caller
// can fix the whole batch in one retry. The top level is the first invalid entry's own refusal.
func CheckBatch(inputs []FindingInput, failed []EntryFailure, dif *diff.Diff, rules Rules) error {
	_, err := checkBatch(inputs, failed, dif, rules)
	return err
}

// checkBatch also returns each entry's location to store.
func checkBatch(inputs []FindingInput, failed []EntryFailure, dif *diff.Diff, rules Rules) ([]*FindingLocation, error) {
	locations := make([]*FindingLocation, len(inputs))
	known := make(map[int]bool, len(failed))
	for _, f := range failed {
		known[f.Entry] = true
	}
	failures := slices.Clone(failed)
	for i, in := range inputs {
		if known[i] {
			continue
		}
		loc, err := validateInput(in, dif, rules)
		if err == nil {
			err = checkFindingIDs(in.Title, in.Body, in.Impact, in.SuggestedFix, in.Proposal, in.Options, "run loupe add again")
		}
		if err != nil {
			failures = append(failures, EntryFailure{Entry: i, Err: err})
		}
		locations[i] = loc
	}
	if len(failures) == 0 {
		return locations, nil
	}
	slices.SortFunc(failures, func(a, b EntryFailure) int { return a.Entry - b.Entry })
	entries := make([]map[string]any, 0, len(failures))
	for _, f := range failures {
		r, ok := refusal.As(f.Err)
		if !ok {
			return nil, f.Err
		}
		entry := map[string]any{"entry": f.Entry, "code": string(r.Code), "message": r.Message, "fix": r.Fix}
		if len(r.Details) > 0 {
			entry["details"] = r.Details
		}
		entries = append(entries, entry)
	}
	first, _ := refusal.As(failures[0].Err)
	details := map[string]any{}
	for k, v := range first.Details {
		details[k] = v
	}
	details["entry"], details["entries"] = failures[0].Entry, entries
	prefix := "entry"
	if failures[0].Decoding {
		prefix = "input entry"
	}
	message := fmt.Sprintf("%s %d: %s%s", prefix, failures[0].Entry, first.Message, alsoRefused(failures[1:]))
	return nil, &refusal.Error{Code: first.Code, Message: message, Fix: first.Fix, Details: details}
}

// alsoRefused tells a reader of the message alone that the first refused entry is not the only one.
func alsoRefused(rest []EntryFailure) string {
	switch len(rest) {
	case 0:
		return ""
	case 1:
		return fmt.Sprintf("; entry %d is refused too", rest[0].Entry)
	}
	nums := make([]string, len(rest))
	for i, f := range rest {
		nums[i] = strconv.Itoa(f.Entry)
	}
	return fmt.Sprintf("; entries %s and %s are refused too", strings.Join(nums[:len(nums)-1], ", "), nums[len(nums)-1])
}

// SetSummary compares expectFindings with the included count so an agent cannot summarize a set of findings that
// did not all land.
func SetSummary(d *Draft, summary, verdict string, expectFindings *int, by string) error {
	if err := markdown.Check(summary, markdown.Summary, "loupe summary --from -"); err != nil {
		return err
	}
	if err := markdown.FindingIDs(summary, markdown.Summary, "run loupe summary --from - again"); err != nil {
		return err
	}
	if expectFindings != nil {
		if n := IncludedCount(d); n != *expectFindings {
			included := make([]map[string]string, 0, n)
			ids := make([]string, 0, n)
			for _, f := range d.Findings {
				if f.Included {
					included = append(included, map[string]string{"id": f.ID, "title": f.Title})
					ids = append(ids, f.ID)
				}
			}
			fix := "no findings are included; add them with loupe add, then retry"
			if n > 0 {
				fix = fmt.Sprintf("included findings are %s; add the missing findings with loupe add or retry with --expect-findings %d", strings.Join(ids, ", "), n)
			}
			r := refusal.New(refusal.Count, fmt.Sprintf("%d findings are included, expected %d", n, *expectFindings), fix)
			r.Details = map[string]any{"included": included}
			return r
		}
	}
	d.Summary = summary
	// The verdict is the agent's view of the round: its call replaces it, and a human rewording the summary keeps it.
	if by == ByAgent {
		d.Verdict = verdict
	}
	return nil
}

const noteFix = "reword the note and send the finding back again"

func findFinding(d *Draft, id string) (*Finding, error) {
	for i := range d.Findings {
		if d.Findings[i].ID == id {
			return &d.Findings[i], nil
		}
	}
	return nil, refusal.New(refusal.NotFound, fmt.Sprintf("finding %s does not exist", id), "loupe show")
}

func findNote(d *Draft, id string) (*Note, error) {
	for i := range d.Notes {
		if d.Notes[i].ID == id {
			return &d.Notes[i], nil
		}
	}
	return nil, refusal.New(refusal.NotFound, fmt.Sprintf("note %s does not exist", id), "loupe show")
}

// Accept records the decision at the finding's current rev, so any later edit puts the finding back to pending. It
// resolves the finding's open notes, since accepting is the human's answer to them, and returns their ids.
func Accept(d *Draft, findingID, choice string, now time.Time) ([]string, error) {
	f, err := findFinding(d, findingID)
	if err != nil {
		return nil, err
	}
	if !f.Included {
		return nil, refusal.New(refusal.Input, "accept is for included findings only",
			fmt.Sprintf("reinstate %s to accept it, or exclude it instead", f.ID))
	}
	if err := checkChoice(f, choice); err != nil {
		return nil, err
	}
	d.Decisions[f.ID] = Decision{FindingID: f.ID, Decision: DecisionAccepted, FindingRev: f.Rev, At: now, Choice: choice}
	return closeOpenNotes(d, f.ID, NoteResolved, now), nil
}

// checkChoice holds an accept to the finding's options: a finding with options takes exactly one of its keys, and a
// finding without options takes none.
func checkChoice(f *Finding, choice string) error {
	if len(f.Options) == 0 {
		if choice != "" {
			return refusal.New(refusal.Input, fmt.Sprintf("%s has no options, so it takes no pick", f.ID), "accept it without a pick")
		}
		return nil
	}
	if choice == "" {
		return refusal.New(refusal.Input, fmt.Sprintf("%s has options, so accepting it needs a pick", f.ID), "pick one of its options")
	}
	for _, o := range f.Options {
		if o.Key == choice {
			return nil
		}
	}
	return refusal.New(refusal.Input, fmt.Sprintf("%s has no option %q", f.ID, choice), "pick one of its options")
}

// Exclude dismisses the finding's open notes and returns their ids.
func Exclude(d *Draft, findingID string, now time.Time) ([]string, error) {
	f, err := findFinding(d, findingID)
	if err != nil {
		return nil, err
	}
	d.Decisions[f.ID] = Decision{FindingID: f.ID, Decision: DecisionExcluded, FindingRev: f.Rev, At: now}
	return closeOpenNotes(d, f.ID, NoteDismissed, now), nil
}

// AcceptWithNote accepts the finding with the human's note on how to apply it. A blank note is a plain accept.
func AcceptWithNote(d *Draft, findingID, choice, note string, now time.Time) ([]string, error) {
	if strings.TrimSpace(note) == "" {
		return Accept(d, findingID, choice, now)
	}
	if err := markdown.Check(note, markdown.AcceptNote, "rewrite the note within the Markdown allowlist, or leave it empty to accept without one"); err != nil {
		return nil, err
	}
	closed, err := Accept(d, findingID, choice, now)
	if err != nil {
		return nil, err
	}
	decision := d.Decisions[findingID]
	decision.Note = note
	d.Decisions[findingID] = decision
	return closed, nil
}

// ExcludeWithReason excludes the finding with the human's reason. An empty reason is a plain exclude.
func ExcludeWithReason(d *Draft, findingID, reason string, now time.Time) ([]string, error) {
	if err := ValidateExcludeReason(reason); err != nil {
		return nil, err
	}
	closed, err := Exclude(d, findingID, now)
	if err != nil {
		return nil, err
	}
	decision := d.Decisions[findingID]
	decision.Note = reason
	d.Decisions[findingID] = decision
	return closed, nil
}

// ValidateExcludeReason holds an exclude reason to the limits of a withdrawal reason: one line of at most 200
// characters. The human types it in review, so the refusal speaks to review, not to a command's flags.
func ValidateExcludeReason(reason string) error {
	const fix = "shorten the reason to one line of at most 200 characters, or leave it empty to exclude without one"
	switch {
	case reason == "":
		return nil
	case strings.ContainsAny(reason, "\r\n\u0085  "):
		return refusal.New(refusal.Input, "the exclude reason holds a line break", fix)
	case utf8.RuneCountInString(reason) > maxReasonRunes:
		return refusal.New(refusal.Input, fmt.Sprintf("the exclude reason is %d characters", utf8.RuneCountInString(reason)), fix)
	}
	return markdown.Check(reason, markdown.ExcludeReason, "rewrite the reason within the Markdown allowlist, or leave it empty to exclude without one")
}

// SendBack deletes the finding's decision so it stays pending until the human decides it again.
func SendBack(d *Draft, findingID, body string, now time.Time) (Note, error) {
	f, err := findFinding(d, findingID)
	if err != nil {
		return Note{}, err
	}
	if strings.TrimSpace(body) == "" {
		return Note{}, refusal.New(refusal.Input, "a send-back note must not be empty", noteFix)
	}
	if err := markdown.Check(body, markdown.Body, noteFix); err != nil {
		return Note{}, err
	}
	n := Note{ID: NextNoteID(d), FindingID: f.ID, Body: body, At: now, Status: NoteOpen}
	d.Notes = append(d.Notes, n)
	delete(d.Decisions, f.ID)
	return n, nil
}

func Restore(d *Draft, findingID string) error {
	f, err := findFinding(d, findingID)
	if err != nil {
		return err
	}
	if disposition(d, *f) != DispositionExcluded {
		return refusal.New(refusal.Input, fmt.Sprintf("restore is for excluded findings only; %s is %s", f.ID, disposition(d, *f)),
			"accept, exclude or send back the finding instead")
	}
	delete(d.Decisions, f.ID)
	return nil
}

// Reinstate is the human's override of an agent withdrawal, from the review interface: it puts the finding back in
// the review and accepts it in one move, since the human decided while looking at it. The command line MUST NOT
// reach it: --by is self-reported there, so an agent could undo its own withdrawal unseen. Like Accept it resolves
// the finding's open notes and returns their ids, since overriding the withdrawal is the human's answer to them.
func Reinstate(d *Draft, findingID, choice string, rules Rules, now time.Time) ([]string, error) {
	stored, err := findFinding(d, findingID)
	if err != nil {
		return nil, err
	}
	if got := disposition(d, *stored); got != DispositionWithdrawn {
		fix := "accept, exclude or send back the finding instead"
		if !stored.Included {
			// Withdrawn under a current excluded decision. Accept would refuse it too, so restore first: that clears
			// the decision and leaves the finding withdrawn, which reinstate does take.
			fix = fmt.Sprintf("restore %s first, then reinstate it", stored.ID)
		}
		return nil, refusal.New(refusal.Input, fmt.Sprintf("reinstate is for withdrawn findings only; %s is %s", stored.ID, got), fix)
	}
	if err := checkChoice(stored, choice); err != nil {
		return nil, err
	}
	included := true
	// No publishable field changes, so Edit needs no diff to validate against.
	f, _, err := Edit(d, findingID, EditInput{}, &included, nil, ByHuman, rules, now)
	if err != nil {
		return nil, err
	}
	d.Decisions[f.ID] = Decision{FindingID: f.ID, Decision: DecisionAccepted, FindingRev: f.Rev, At: now, Choice: choice}
	return closeOpenNotes(d, f.ID, NoteResolved, now), nil
}

func ResolveNote(d *Draft, noteID string, now time.Time) error {
	return closeNote(d, noteID, NoteResolved, now)
}

func DismissNote(d *Draft, noteID string, now time.Time) error {
	return closeNote(d, noteID, NoteDismissed, now)
}

func closeNote(d *Draft, noteID, status string, now time.Time) error {
	n, err := findNote(d, noteID)
	if err != nil {
		return err
	}
	if n.Status != NoteOpen {
		return refusal.New(refusal.Input, fmt.Sprintf("note %s is already %s", n.ID, n.Status), "only an open note can be resolved or dismissed")
	}
	n.Status = status
	n.ClosedAt = &now
	return nil
}

func closeOpenNotes(d *Draft, findingID, status string, now time.Time) []string {
	closed := []string{}
	for i := range d.Notes {
		if n := &d.Notes[i]; n.FindingID == findingID && n.Status == NoteOpen {
			n.Status = status
			n.ClosedAt = &now
			closed = append(closed, n.ID)
		}
	}
	return closed
}

// EditInput holds each field as raw JSON so an absent key (nil), a null and a value stay distinguishable.
type EditInput struct {
	Title        json.RawMessage `json:"title"`
	Body         json.RawMessage `json:"body"`
	Location     json.RawMessage `json:"location"`
	General      json.RawMessage `json:"general"`
	Label        json.RawMessage `json:"label"`
	Blocking     json.RawMessage `json:"blocking"`
	Confidence   json.RawMessage `json:"confidence"`
	Severity     json.RawMessage `json:"severity"`
	Verified     json.RawMessage `json:"verified"`
	Impact       json.RawMessage `json:"impact"`
	References   json.RawMessage `json:"references"`
	SuggestedFix json.RawMessage `json:"suggestedFix"`
	Proposal     json.RawMessage `json:"proposal"`
	Options      json.RawMessage `json:"options"`
	Lenses       json.RawMessage `json:"lenses"`
	// WithdrawReason is not a finding field: it goes on the history entry, and only with --exclude.
	WithdrawReason json.RawMessage `json:"withdrawReason"`
}

const editFix = "see loupe edit --help for the input shape"

const maxReasonRunes = 200

// ValidateReason holds a reason to one line a list row can show: a code alone is refused, since the human reads the
// text and a code tells them nothing.
func ValidateReason(r Reason) error {
	refuse := func(message, rule string) error {
		return refusal.New(refusal.Input, "withdrawReason: "+message, rule+"; see loupe edit --help")
	}
	switch {
	case strings.TrimSpace(r.Text) == "":
		return refuse("text is empty", "give a reason text with --reason, or text in withdrawReason")
	case strings.ContainsAny(r.Text, "\r\n\u0085\u2028\u2029"):
		return refuse("text holds a line break", "write the reason on one line")
	case utf8.RuneCountInString(r.Text) > maxReasonRunes:
		return refuse(fmt.Sprintf("text is %d characters", utf8.RuneCountInString(r.Text)),
			fmt.Sprintf("shorten the reason to at most %d characters", maxReasonRunes))
	case r.Code != "" && (!labelRE.MatchString(r.Code) || utf8.RuneCountInString(r.Code) > maxLabelRunes):
		return refuse(fmt.Sprintf("code %q is not a word", r.Code),
			fmt.Sprintf("use a code that matches %s and is at most %d characters, such as no-runtime-effect", LabelPattern, maxLabelRunes))
	}
	return markdown.Check(r.Text, markdown.WithdrawReason, "rewrite the withdrawal reason within the Markdown allowlist; see loupe edit --help")
}

// decodeReason refuses a reason on anything but a withdrawal, so a call can never record one on an included finding.
func decodeReason(raw json.RawMessage, included *bool) (*Reason, error) {
	if raw == nil {
		return nil, nil
	}
	if included == nil || *included {
		return nil, refusal.New(refusal.Input, "withdrawReason is allowed only when withdrawing", "add --exclude, or drop withdrawReason")
	}
	if isNull(raw) {
		return nil, refusal.New(refusal.Input, "withdrawReason cannot be null", editFix)
	}
	var r Reason
	if err := decodeValue("withdrawReason", raw, &r); err != nil {
		return nil, err
	}
	if err := ValidateReason(r); err != nil {
		return nil, err
	}
	return &r, nil
}

// Edit applies in and, when included is not nil, sets Included. A change to a publishable field or to Included bumps
// rev, deletes the decision and appends one history entry; cleared reports whether a decision was deleted. dif is
// needed only when in changes a publishable field. A withdrawal reason goes on that entry. A new reason for a finding
// already not included, with nothing else changed, appends an entry of its own and keeps rev and the decision, so a
// human's exclusion stands. An edit that changes nothing returns the finding with ErrNoChange.
func Edit(d *Draft, findingID string, in EditInput, included *bool, dif *diff.Diff, by string, rules Rules, now time.Time) (f Finding, cleared bool, err error) {
	stored, err := findFinding(d, findingID)
	if err != nil {
		return Finding{}, false, err
	}
	if by == "" {
		by = ByAgent
	}
	reason, err := decodeReason(in.WithdrawReason, included)
	if err != nil {
		return Finding{}, false, err
	}
	next := *stored
	anchor, err := applyEdit(&next, in)
	if err != nil {
		return Finding{}, false, err
	}
	// Resolved before the comparison, so naming the heading a finding already holds changes nothing.
	if anchor != nil {
		if next.Location, err = resolveLocation(*anchor, dif); err != nil {
			return Finding{}, false, err
		}
	}
	if included != nil {
		next.Included = *included
	}

	changed := map[string]any{}
	note := func(field string, differs bool, previous any) {
		if differs {
			changed[field] = previous
		}
	}
	note("title", next.Title != stored.Title, stored.Title)
	note("body", next.Body != stored.Body, stored.Body)
	note("location", !sameLocation(next.Location, stored.Location), stored.Location)
	note("general", next.General != stored.General, stored.General)
	note("label", next.Label != stored.Label, stored.Label)
	note("blocking", next.Blocking != stored.Blocking, stored.Blocking)
	note("confidence", next.Confidence != stored.Confidence, stored.Confidence)
	note("severity", next.Severity != stored.Severity, stored.Severity)
	note("verified", next.Verified != stored.Verified, stored.Verified)
	note("impact", next.Impact != stored.Impact, stored.Impact)
	note("references", !slices.Equal(next.References, stored.References), stored.References)
	note("suggestedFix", next.SuggestedFix != stored.SuggestedFix, stored.SuggestedFix)
	note("proposal", next.Proposal != stored.Proposal, stored.Proposal)
	note("options", !slices.Equal(next.Options, stored.Options), stored.Options)
	note("lenses", !slices.Equal(next.Lenses, stored.Lenses), stored.Lenses)
	publishable := len(changed) > 0
	note("included", next.Included != stored.Included, stored.Included)
	if len(changed) == 0 {
		if current := CurrentReason(*stored); reason == nil || (current != nil && *current == *reason) {
			return *stored, false, ErrNoChange
		}
		next.UpdatedAt = now
		next.History = append(append([]HistoryEntry{}, stored.History...), HistoryEntry{At: now, By: by, Changed: changed, Reason: reason})
		*stored = next
		return next, false, nil
	}
	if publishable {
		// A severity stored before the enum existed may be free text, and a suggested fix stored before the allowlist
		// applied to it may hold raw HTML, which publishes fenced. Each is checked only once an edit changes it.
		severity, fix := next.Severity, next.SuggestedFix
		if severity == stored.Severity {
			severity = ""
		}
		if fix == stored.SuggestedFix {
			fix = ""
		}
		proposal := next.Proposal
		if proposal == stored.Proposal {
			proposal = ""
		}
		var changedOptions []OptionInput
		if !slices.Equal(next.Options, stored.Options) {
			for _, o := range next.Options {
				changedOptions = append(changedOptions, OptionInput{Label: o.Label, Proposal: o.Proposal, Recommended: o.Recommended})
			}
		}
		if len(next.Options) > 0 && next.Proposal != "" {
			if changedOptions == nil {
				// The edit set a proposal on a choice finding, so the fix that works clears the options.
				return Finding{}, false, refusal.New(refusal.Input, "a finding has options or a proposal, not both",
					`send "options": null with the proposal to turn the options into one proposal`)
			}
			return Finding{}, false, checkOptions(changedOptions, true)
		}
		// The stored location is checked as the range it is; its heading was resolved when it was set.
		var loc *LocationInput
		if next.Location != nil {
			loc = &LocationInput{Path: next.Location.Path, Side: next.Location.Side, Line: next.Location.Line, StartLine: next.Location.StartLine}
		}
		_, err := validateInput(FindingInput{Title: next.Title, Body: next.Body, Location: loc, General: next.General, Label: next.Label,
			Blocking: next.Blocking, Confidence: next.Confidence, Severity: severity, Verified: next.Verified, Impact: next.Impact,
			References: next.References, SuggestedFix: fix, Proposal: proposal, Options: changedOptions}, dif, rules)
		if err != nil {
			return Finding{}, false, err
		}
		title, body, impact := next.Title, next.Body, next.Impact
		if title == stored.Title {
			title = ""
		}
		if body == stored.Body {
			body = ""
		}
		if impact == stored.Impact {
			impact = ""
		}
		if err := checkFindingIDs(title, body, impact, fix, proposal, changedOptions, fmt.Sprintf("run loupe edit %s --from - again", next.ID)); err != nil {
			return Finding{}, false, err
		}
	}

	next.Rev++
	next.UpdatedAt = now
	next.History = append(append([]HistoryEntry{}, stored.History...), HistoryEntry{At: now, By: by, Changed: changed, Reason: reason})
	_, cleared = d.Decisions[next.ID]
	delete(d.Decisions, next.ID)
	*stored = next
	return next, cleared, nil
}

// Recalibratable refuses what Recalibrate would, so the review interface can refuse before asking for the new values.
func Recalibratable(f Finding) error {
	if f.Included {
		return nil
	}
	return refusal.New(refusal.Input, fmt.Sprintf("%s is withdrawn, so its label and blocking cannot be edited", f.ID),
		fmt.Sprintf("reinstate %s first", f.ID))
}

// Recalibrate is the human's label and blocking edit from the review interface. Unlike Edit it keeps a current
// decision, since the human made the change while looking at the finding. The command line MUST NOT reach it: --by
// is self-reported there, so an agent could change an accepted finding unseen. It closes no note, so a label change
// never answers a note the human has not read.
func Recalibrate(d *Draft, findingID, label string, blocking bool, dif *diff.Diff, rules Rules, now time.Time) (Finding, error) {
	stored, err := findFinding(d, findingID)
	if err != nil {
		return Finding{}, err
	}
	if err := Recalibratable(*stored); err != nil {
		return Finding{}, err
	}
	labelJSON, err := json.Marshal(label)
	if err != nil {
		return Finding{}, err
	}
	blockingJSON, err := json.Marshal(blocking)
	if err != nil {
		return Finding{}, err
	}
	decision, decided := d.Decisions[stored.ID]
	current := decided && decision.FindingRev == stored.Rev
	f, _, err := Edit(d, findingID, EditInput{Label: labelJSON, Blocking: blockingJSON}, nil, dif, ByHuman, rules, now)
	if err != nil {
		return f, err
	}
	if current {
		decision.FindingRev = f.Rev
		d.Decisions[f.ID] = decision
	}
	return f, nil
}

// Rewritable refuses what Rewrite would for the finding's state, so the review interface can refuse before opening
// the editor.
func Rewritable(f Finding) error {
	if f.Included {
		return nil
	}
	return refusal.New(refusal.Input, fmt.Sprintf("%s is withdrawn, so its title and body cannot be rewritten", f.ID),
		fmt.Sprintf("reinstate %s first", f.ID))
}

// rewriteFix is the fix for a rewrite the review interface refused: the editor stays open with the text, so the human
// corrects it there rather than through a command. A finding-id refusal's fix already says what to correct, so it ends
// with rewriteIDRetry.
const (
	rewriteFix     = "correct it in the editor, then press ctrl+s"
	rewriteIDRetry = "press ctrl+s again"
)

// Rewrite is the human's title and body edit from the review interface. It keeps a current decision and closes no
// note, as Recalibrate does, and for the same reason: the human typed the text while looking at the finding. The
// command line MUST NOT reach it.
func Rewrite(d *Draft, findingID, title, body string, rules Rules, dif *diff.Diff, now time.Time) (Finding, error) {
	stored, err := findFinding(d, findingID)
	if err != nil {
		return Finding{}, err
	}
	if err := Rewritable(*stored); err != nil {
		return Finding{}, err
	}
	// Checked here, before Edit, whose refusals name loupe edit as the fix.
	switch {
	case strings.TrimSpace(title) == "":
		return Finding{}, refusal.New(refusal.Input, "the title must not be empty", rewriteFix)
	case strings.TrimSpace(body) == "":
		return Finding{}, refusal.New(refusal.Input, "the body must not be empty", rewriteFix)
	}
	if err := markdown.Check(body, markdown.Body, rewriteFix); err != nil {
		return Finding{}, err
	}
	changedTitle, changedBody := title, body
	if changedTitle == stored.Title {
		changedTitle = ""
	}
	if changedBody == stored.Body {
		changedBody = ""
	}
	if err := checkFindingIDs(changedTitle, changedBody, "", "", "", nil, rewriteIDRetry); err != nil {
		return Finding{}, err
	}
	titleJSON, err := json.Marshal(title)
	if err != nil {
		return Finding{}, err
	}
	bodyJSON, err := json.Marshal(body)
	if err != nil {
		return Finding{}, err
	}
	decision, decided := d.Decisions[stored.ID]
	current := decided && decision.FindingRev == stored.Rev
	f, _, err := Edit(d, findingID, EditInput{Title: titleJSON, Body: bodyJSON}, nil, dif, ByHuman, rules, now)
	if err != nil {
		return f, err
	}
	if current {
		decision.FindingRev = f.Rev
		d.Decisions[f.ID] = decision
	}
	return f, nil
}

// applyEdit returns a heading anchor for Edit to resolve, since resolving it needs the diff.
func applyEdit(f *Finding, in EditInput) (anchor *LocationInput, err error) {
	if err := decodeRequired("title", in.Title, &f.Title); err != nil {
		return nil, err
	}
	if err := decodeRequired("body", in.Body, &f.Body); err != nil {
		return nil, err
	}
	if err := decodeRequired("blocking", in.Blocking, &f.Blocking); err != nil {
		return nil, err
	}
	for _, field := range []struct {
		name string
		raw  json.RawMessage
		dst  *string
	}{{"label", in.Label, &f.Label}, {"confidence", in.Confidence, &f.Confidence}, {"severity", in.Severity, &f.Severity},
		{"verified", in.Verified, &f.Verified}, {"impact", in.Impact, &f.Impact}, {"suggestedFix", in.SuggestedFix, &f.SuggestedFix}} {
		if err := decodeOptional(field.name, field.raw, field.dst); err != nil {
			return nil, err
		}
	}
	switch {
	case in.References == nil:
	case isNull(in.References):
		f.References = nil
	default:
		var refs []string
		if err := decodeValue("references", in.References, &refs); err != nil {
			return nil, err
		}
		if len(refs) == 0 {
			refs = nil
		}
		f.References = refs
	}
	switch {
	case in.Lenses == nil:
	case isNull(in.Lenses):
		f.Lenses = nil
	default:
		var lenses []string
		if err := decodeValue("lenses", in.Lenses, &lenses); err != nil {
			return nil, err
		}
		normalized, err := NormalizeLenses(lenses, "lenses", editFix)
		if err != nil {
			return nil, err
		}
		f.Lenses = normalized
	}

	switch {
	case in.Location == nil:
	case isNull(in.Location):
		// A finding needs a location or general, so clearing the location makes it general.
		f.Location, f.General = nil, true
	default:
		var loc LocationInput
		if err := decodeValue("location", in.Location, &loc); err != nil {
			return nil, err
		}
		if loc.Heading != nil {
			anchor = &loc
			f.Location, f.General = nil, false
			break
		}
		if loc.Side == "" {
			loc.Side = SideRight
		}
		f.Location, f.General = &FindingLocation{Path: loc.Path, Side: loc.Side, Line: loc.Line, StartLine: loc.StartLine}, false
	}
	if in.General != nil {
		var general bool
		if err := decodeRequired("general", in.General, &general); err != nil {
			return nil, err
		}
		f.General = general
		if general && in.Location == nil {
			f.Location = nil
		}
	}
	if err := decodeOptional("proposal", in.Proposal, &f.Proposal); err != nil {
		return nil, err
	}
	switch {
	case in.Options == nil:
	case isNull(in.Options):
		f.Options = nil
	default:
		var inputs []OptionInput
		if err := decodeValue("options", in.Options, &inputs); err != nil {
			return nil, err
		}
		if len(inputs) < 2 || len(inputs) > 3 {
			return nil, refusal.New(refusal.Input, "options needs 2 or 3 entries", editFix)
		}
		f.Options = nil
		for k, o := range inputs {
			f.Options = append(f.Options, Option{Key: strconv.Itoa(k + 1), Label: o.Label, Proposal: o.Proposal, Recommended: o.Recommended})
		}
	}
	return anchor, nil
}

func isNull(raw json.RawMessage) bool { return string(bytes.TrimSpace(raw)) == "null" }

func decodeRequired(field string, raw json.RawMessage, dst any) error {
	if raw == nil {
		return nil
	}
	if isNull(raw) {
		return refusal.New(refusal.Input, fmt.Sprintf("%s cannot be null; only location, label, confidence, severity, verified, impact, references, suggestedFix, proposal, options and lenses can be cleared", field), editFix)
	}
	return decodeValue(field, raw, dst)
}

func decodeOptional(field string, raw json.RawMessage, dst *string) error {
	switch {
	case raw == nil:
		return nil
	case isNull(raw):
		*dst = ""
		return nil
	}
	return decodeValue(field, raw, dst)
}

func decodeValue(field string, raw json.RawMessage, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return refusal.New(refusal.Input, fmt.Sprintf("input field %q is not valid: %v", field, err), editFix)
	}
	return nil
}

func sameLocation(a, b *FindingLocation) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// AddReply answers a note. It never changes the note's status or any decision; only the human closes notes.
func AddReply(d *Draft, noteID, body, by string, now time.Time) (Reply, error) {
	n, err := findNote(d, noteID)
	if err != nil {
		return Reply{}, err
	}
	fix := fmt.Sprintf("loupe reply %s --from -", n.ID)
	if strings.TrimSpace(body) == "" {
		return Reply{}, refusal.New(refusal.Input, "a reply must not be empty", fix)
	}
	if err := markdown.Check(body, markdown.Body, fix); err != nil {
		return Reply{}, err
	}
	if by == "" {
		by = ByAgent
	}
	r := Reply{ID: NextReplyID(d), NoteID: n.ID, Body: body, By: by, At: now}
	d.Replies = append(d.Replies, r)
	return r, nil
}
