package publish

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/secondshift-labs/loupe/internal/draft"
	"github.com/secondshift-labs/loupe/internal/github"
	"github.com/secondshift-labs/loupe/internal/markdown"
	"github.com/secondshift-labs/loupe/internal/refusal"
	"github.com/secondshift-labs/loupe/internal/render"
	"github.com/secondshift-labs/loupe/internal/run"
	"github.com/secondshift-labs/loupe/internal/testutil/golden"
)

// buildInput is the Build call these tests share: round 1, the reviewer, a fresh publication id and no message.
func buildInput(target run.Target, d *draft.Draft, action, inline string, unattended bool) BuildInput {
	return BuildInput{Target: target, Round: 1, Draft: d, Viewer: "reviewer", Action: action, Inline: inline,
		Unattended: unattended, PublicationID: newPublicationID()}
}

// TestBuildKeepsThePublicationIDItIsGiven pins the marker a human approves to the marker that is sent: the
// confirmation composes the review once to show it and again for the message, and Reconcile finds an interrupted
// publish only by that exact string.
func TestBuildKeepsThePublicationIDItIsGiven(t *testing.T) {
	in := buildInput(fixtureTarget(), readyDraft(), "comment", "none", false)
	first, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	in.Message = "Looks good to me."
	second, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	if first.PublicationID != in.PublicationID || second.PublicationID != in.PublicationID {
		t.Fatalf("publication ids %q and %q, want %q", first.PublicationID, second.PublicationID, in.PublicationID)
	}
	marker := "publication=" + in.PublicationID + " -->"
	if !strings.Contains(first.Body, marker) || !strings.Contains(second.Body, marker) {
		t.Fatalf("bodies lack the marker %q:\n%s\n%s", marker, first.Body, second.Body)
	}
}

// TestBuildOpensOnTheMessageWhenAttended is the feature: the human's words lead an attended review and the agent's
// summary leads an unattended one.
func TestBuildOpensOnTheMessageWhenAttended(t *testing.T) {
	d := readyDraft()
	d.Summary = "The agent wrote this."
	in := buildInput(fixtureTarget(), d, "comment", "none", false)
	in.Message = "I read every one of these."
	env, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(env.Body, "I read every one of these.") {
		t.Fatalf("attended body lacks the message:\n%s", env.Body)
	}
	if strings.Contains(env.Body, "The agent wrote this.") {
		t.Fatalf("attended body carries the draft summary:\n%s", env.Body)
	}

	unattended := buildInput(fixtureTarget(), d, "comment", "none", true)
	unattended.Message = "nobody typed this"
	env, err = Build(unattended)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(env.Body, "The agent wrote this.") {
		t.Fatalf("unattended body lacks the draft summary:\n%s", env.Body)
	}
	if strings.Contains(env.Body, "nobody typed this") {
		t.Fatalf("unattended body carries a message:\n%s", env.Body)
	}
}

// TestBuildEmptyMessageRendersWhatAnEmptySummaryRenders is SC-003. The golden was rendered by the code before the
// message existed, from a draft whose summary was empty, with the publication id fixed: a review published with no
// message is that review, byte for byte, so the common path cost nothing and no new branch reached the renderer.
func TestBuildEmptyMessageRendersWhatAnEmptySummaryRenders(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000000"
	blank := readyDraft()
	blank.Summary = ""
	in := buildInput(fixtureTarget(), blank, "comment", "all", false)
	in.PublicationID = id
	empty, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("..", "..", "testdata", "golden", "publish", "no-opening-body.md"))
	if err != nil {
		t.Fatal(err)
	}
	if golden.Normalize(t, empty.Body) != golden.Normalize(t, string(want)) {
		t.Fatalf("a body with no opening changed:\n%s", empty.Body)
	}
	if first, _, _ := strings.Cut(empty.Body, "\n"); !strings.Contains(first, "blocking") {
		t.Fatalf("the body does not begin at the chips row: %q", first)
	}

	// The same holds when the draft does have a summary, because an attended review never reads it.
	in.Draft = readyDraft()
	withSummary, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	// The two drafts differ, so their digests do, and the digest is in the marker the footer ends on.
	const marker = "<!-- loupe digest="
	head, _, _ := strings.Cut(withSummary.Body, marker)
	if got, _, _ := strings.Cut(empty.Body, marker); got != head {
		t.Fatalf("the stored summary reached an attended body:\n%q\n%q", head, got)
	}
}

func TestBuildComposesEnvelope(t *testing.T) {
	d := readyDraft()
	in := buildInput(fixtureTarget(), d, "request-changes", "all", false)
	in.Message = "Mine to own."
	env, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	if env.Target != (EnvelopeTarget{Owner: "acme", Repo: "widgets", Number: 42, HeadSHA: headSHA, Round: 1}) ||
		env.Viewer != "reviewer" || env.Action != "request-changes" || env.Event != "REQUEST_CHANGES" || env.CommitID != headSHA ||
		env.DraftVersion != 7 || env.Digest != draft.Digest(d) || env.Inline != "all" || !uuidV4.MatchString(env.PublicationID) {
		t.Fatalf("envelope header %+v", env)
	}

	var fs []render.Finding
	for _, id := range []int{0, 1, 4} {
		f := d.Findings[id]
		rf := render.Finding{ID: f.ID, Title: f.Title, Body: f.Body, General: f.General, Label: f.Label, Blocking: f.Blocking}
		if f.Location != nil {
			rf.Location = &render.Location{Path: f.Location.Path, Side: f.Location.Side, Line: f.Location.Line, StartLine: f.Location.StartLine}
		}
		fs = append(fs, rf)
	}
	// An attended review opens on the human's message, never on the draft's summary.
	want := render.Input{Owner: "acme", Repo: "widgets", Number: 42, Round: 1, HeadSHA: headSHA, Inline: "all",
		Summary: "Mine to own.", Digest: draft.Digest(d), PublicationID: env.PublicationID, Findings: fs,
		Excluded: 1, Withdrawn: 1}
	if env.Body != render.Body(want) {
		t.Fatalf("body differs from render.Body:\n%s", env.Body)
	}
	marker := "\n<!-- loupe digest=" + draft.Digest(d) + " publication=" + env.PublicationID + " -->\n"
	if !strings.Contains(env.Body, marker) {
		t.Fatalf("body lacks marker line %q", marker)
	}
	var wantComments []Comment
	for _, c := range render.Comments(want) {
		wantComments = append(wantComments, Comment{Path: c.Path, Line: c.Line, Side: c.Side, StartLine: c.StartLine, StartSide: c.StartSide, Body: c.Body})
	}
	if len(wantComments) != 2 || !reflect.DeepEqual(env.Comments, wantComments) {
		t.Fatalf("comments %+v", env.Comments)
	}
	var ids []string
	for _, f := range env.Findings {
		ids = append(ids, f.ID)
	}
	if !reflect.DeepEqual(ids, []string{"f-001", "f-002", "f-005"}) || env.Findings[1].Location.StartLine != 10 || env.Findings[2].Location != nil {
		t.Fatalf("findings %+v", env.Findings)
	}
	assertOnlyAccepted(t, mustJSON(t, env))
}

// assertOnlyAccepted checks that no text of the excluded f-003 or the withdrawn f-004 reached a payload.
func assertOnlyAccepted(t *testing.T, payload string) {
	t.Helper()
	for _, banned := range []string{"EXCLUDED", "WITHDRAWN", "f-003", "f-004"} {
		if strings.Contains(payload, banned) {
			t.Errorf("payload contains %q:\n%s", banned, payload)
		}
	}
}

// gateDraft is readyDraft with f-003 excluded by the human, f-004 withdrawn by the agent and the accepted f-001
// relabeled by the human.
func gateDraft() *draft.Draft {
	d := readyDraft()
	d.Findings[0].History = []draft.HistoryEntry{{At: fixtureNow, By: draft.ByHuman, Changed: map[string]any{"label": "suggestion"}}}
	d.Findings[3].History = []draft.HistoryEntry{{At: fixtureNow, By: draft.ByAgent, Changed: map[string]any{"included": true}}}
	return d
}

func TestBuildCarriesGateCounts(t *testing.T) {
	env, err := Build(buildInput(fixtureTarget(), gateDraft(), "comment", "none", false))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(env.Body, " excluded=1 withdrawn=1 reinstated=0 regraded=1 -->\n") {
		t.Fatalf("gate counts wrong\n%s", env.Body)
	}
}

func TestBuildEventAndInlineModes(t *testing.T) {
	for action, event := range map[string]string{"comment": "COMMENT", "approve": "APPROVE", "request-changes": "REQUEST_CHANGES"} {
		env, err := Build(buildInput(fixtureTarget(), readyDraft(), action, "none", false))
		if err != nil {
			t.Fatal(err)
		}
		if env.Event != event || len(env.Comments) != 0 || env.Comments == nil {
			t.Errorf("action %s: event %q comments %#v", action, env.Event, env.Comments)
		}
	}
	env, err := Build(buildInput(fixtureTarget(), readyDraft(), "comment", "blocking", false))
	if err != nil {
		t.Fatal(err)
	}
	if len(env.Comments) != 1 || env.Comments[0].Line != 3 {
		t.Fatalf("blocking comments %+v", env.Comments)
	}
	_, err = Build(buildInput(fixtureTarget(), readyDraft(), "merge", "none", false))
	if want := `unknown review action "merge"`; err == nil || err.Error() != want {
		t.Fatalf("unknown action: got %v, want %q", err, want)
	}
	_, err = Build(buildInput(fixtureTarget(), readyDraft(), "comment", "some", false))
	if want := `unknown inline mode "some"`; err == nil || err.Error() != want {
		t.Fatalf("unknown inline mode: got %v, want %q", err, want)
	}
}

func TestBuildRechecksMarkdown(t *testing.T) {
	d := readyDraft()
	d.Summary = "<script>alert(1)</script>"
	// An attended publication does not post the stored summary, so a malformed one is not its problem.
	if _, err := Build(buildInput(fixtureTarget(), d, "comment", "none", false)); err != nil {
		t.Fatalf("attended build refused over a summary it will not publish: %v", err)
	}
	_, err := Build(buildInput(fixtureTarget(), d, "comment", "none", true))
	if r, ok := refusal.As(err); !ok || r.Code != refusal.Markdown || r.Fix != "loupe summary --from -" {
		t.Fatalf("unattended summary: %#v", err)
	}

	d = readyDraft()
	bad := buildInput(fixtureTarget(), d, "comment", "none", false)
	bad.Message = "<script>alert(1)</script>"
	_, err = Build(bad)
	if r, ok := refusal.As(err); !ok || r.Code != refusal.Markdown || r.Fix != messageFix || r.Details["field"] != "message" ||
		!strings.HasPrefix(r.Message, "message ") {
		t.Fatalf("message: %#v", err)
	}

	d = readyDraft()
	d.Findings[1].Body = "<pre>raw</pre>"
	_, err = Build(buildInput(fixtureTarget(), d, "comment", "none", false))
	if r, ok := refusal.As(err); !ok || r.Code != refusal.Markdown || r.Fix != "loupe edit f-002 --from -" {
		t.Fatalf("accepted body: %#v", err)
	}

	d = readyDraft()
	d.Findings[1].Impact = "<pre>raw</pre>"
	_, err = Build(buildInput(fixtureTarget(), d, "comment", "none", false))
	if r, ok := refusal.As(err); !ok || r.Code != refusal.Markdown || r.Details["field"] != "impact" || !strings.HasPrefix(r.Message, "impact ") {
		t.Fatalf("accepted impact: %#v", err)
	}

	d = readyDraft()
	d.Findings[2].Body = "<pre>raw</pre>"
	d.Findings[3].Body = "<pre>raw</pre>"
	if _, err := Build(buildInput(fixtureTarget(), d, "comment", "none", false)); err != nil {
		t.Fatalf("excluded or withdrawn body was checked: %v", err)
	}
}

// Each field below passes the allowlist alone. Composed, the impact's list absorbs the body's fence, which then
// closes early and leaves the body's last line to open a fence that hides the finding's </details>.
func TestBuildRefusesAFindingThatComposesUnbalanced(t *testing.T) {
	d := readyDraft()
	d.Findings[1].Impact = "Lists one case.\n\n- a"
	d.Findings[1].Body = "  ```\nx\n```"
	for _, field := range []string{d.Findings[1].Impact, d.Findings[1].Body} {
		if err := markdown.Check(field, markdown.Body, ""); err != nil {
			t.Fatalf("a field fails the allowlist alone: %v", err)
		}
	}
	_, err := Build(buildInput(fixtureTarget(), d, "comment", "none", false))
	r, ok := refusal.As(err)
	if !ok || r.Code != refusal.Markdown || r.Fix != "loupe edit f-002 --from -" || r.Details["rule"] != "html" ||
		!strings.Contains(r.Message, "f-002") {
		t.Fatalf("Build = %#v, want a markdown refusal of f-002", err)
	}
}

// CommonMark ends a line at a lone carriage return, as Check reads it, so the composed check reads it the same way and
// a fence that Check saw closed stays closed.
func TestBuildReadsALoneCarriageReturnAsALineEnd(t *testing.T) {
	d := readyDraft()
	d.Findings[1].Body = "~~~\rx\r~~~"
	if err := markdown.Check(d.Findings[1].Body, markdown.Body, ""); err != nil {
		t.Fatalf("the body fails the allowlist: %v", err)
	}
	if _, err := Build(buildInput(fixtureTarget(), d, "comment", "none", false)); err != nil {
		t.Fatalf("Build = %v, want the body that Check accepted to compose", err)
	}
}

func TestBuildCarriesSource(t *testing.T) {
	target := fixtureTarget()
	target.Source = "gadfly-review-pr@2.2.0"
	env, err := Build(buildInput(target, readyDraft(), "comment", "none", false))
	if err != nil || !strings.Contains(env.Body, " · via `gadfly-review-pr 2.2.0`") || !strings.Contains(env.Body, " src=gadfly-review-pr@2.2.0 ") {
		t.Fatalf("source not rendered: %v\n%s", err, env.Body)
	}
}

func TestBuildCarriesModel(t *testing.T) {
	target := fixtureTarget()
	target.Model = "anthropic/claude-sonnet-5"
	env, err := Build(buildInput(target, readyDraft(), "comment", "none", false))
	if err != nil || !strings.Contains(env.Body, "`1111111`](") || !strings.Contains(env.Body, ") · `anthropic/claude-sonnet-5`\n\n") ||
		!strings.Contains(env.Body, " model=anthropic/claude-sonnet-5 ") {
		t.Fatalf("model not rendered: %v\n%s", err, env.Body)
	}
}

func TestBuildCarriesFindingFields(t *testing.T) {
	d := readyDraft()
	f := &d.Findings[0]
	f.Severity, f.Verified, f.Impact, f.References = "major", "plausible", "Breaks.", []string{"https://github.com/o/r/issues/1"}
	env, err := Build(buildInput(fixtureTarget(), d, "comment", "none", false))
	if err != nil {
		t.Fatal(err)
	}
	// The severity is on the summary line, not in the meta block, so the block carries verified alone.
	for _, want := range []string{`⛔ <b>issue</b> <picture>`, `alt="MAJOR"`, "> **Verified:** plausible", "**Impact:** Breaks.", "**References:** [github.com/o/r/issues/1](<https://github.com/o/r/issues/1>)"} {
		if !strings.Contains(env.Body, want) {
			t.Fatalf("missing %q in\n%s", want, env.Body)
		}
	}
	f.Impact, f.References = "", []string{"https://github.com/o/r/</details>"}
	_, err = Build(buildInput(fixtureTarget(), d, "comment", "none", false))
	if r, ok := refusal.As(err); !ok || r.Fix != "loupe edit "+f.ID+" --from -" {
		t.Fatalf("a reference that could close the disclosure: got %v, want a refusal whose fix names the finding", err)
	}
}

func TestBuildCarriesLensesAndRechecksThem(t *testing.T) {
	d := readyDraft()
	f := &d.Findings[0]
	f.Lenses = []string{"security", "correctness"}
	env, err := Build(buildInput(fixtureTarget(), d, "comment", "blocking", false))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(env.Body, "> **Lenses:** `security` `correctness`") {
		t.Fatalf("lenses missing from the body\n%s", env.Body)
	}
	inline := false
	for _, c := range env.Comments {
		inline = inline || strings.Contains(c.Body, "> **Lenses:** `security` `correctness`")
	}
	if !inline {
		t.Fatalf("lenses missing from the inline comments %#v", env.Comments)
	}
	f.Lenses = []string{"</details>"}
	_, err = Build(buildInput(fixtureTarget(), d, "comment", "none", false))
	if r, ok := refusal.As(err); !ok || r.Code != refusal.Input || r.Fix != "loupe edit "+f.ID+" --from -" {
		t.Fatalf("a hand-edited lens: got %v, want an input refusal whose fix names the finding", err)
	}
}

func TestBuildCarriesTheContextOnBothPaths(t *testing.T) {
	for _, unattended := range []bool{false, true} {
		d := readyDraft()
		d.Lenses, d.Risk = []string{"security"}, &draft.Risk{Tier: draft.RiskHigh, Reasons: []string{"Deploys."}}
		env, err := Build(buildInput(fixtureTarget(), d, "comment", "none", unattended))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(env.Body, "risk-high.svg\" alt=\"high risk\" height=\"21\" align=\"absmiddle\"></picture> · 1 reason · 1 lens</summary>\n\n**Lenses:** `security`\n\n- Deploys.\n") || !strings.Contains(env.Body, " risk=high") {
			t.Fatalf("unattended %v: context missing\n%s", unattended, env.Body)
		}
	}
}

func TestBuildRechecksTheContext(t *testing.T) {
	for name, set := range map[string]func(*draft.Draft){
		"lens":   func(d *draft.Draft) { d.Lenses = []string{"</details>"} },
		"tier":   func(d *draft.Draft) { d.Risk = &draft.Risk{Tier: "<b>"} },
		"reason": func(d *draft.Draft) { d.Risk = &draft.Risk{Tier: draft.RiskHigh, Reasons: []string{"a\n</details>"}} },
	} {
		d := readyDraft()
		set(d)
		_, err := Build(buildInput(fixtureTarget(), d, "comment", "none", false))
		if r, ok := refusal.As(err); !ok || r.Fix != "loupe summary --from -" {
			t.Fatalf("%s: got %v, want a refusal whose fix is loupe summary --from -", name, err)
		}
	}
}

// An agent call keeps a risk that holds the human's reason, so only the human's own call can repair it.
func TestBuildRecheckSendsTheHumansRiskToAHumanCall(t *testing.T) {
	d := readyDraft()
	d.Risk, d.HumanRiskReason = &draft.Risk{Tier: "<b>", Reasons: []string{"mine"}}, "mine"
	_, err := Build(buildInput(fixtureTarget(), d, "comment", "none", false))
	want := "loupe summary --run acme/widgets#42@1 --by human --from -"
	if r, ok := refusal.As(err); !ok || r.Fix != want {
		t.Fatalf("got %v, want a refusal whose fix is %s", err, want)
	}
}

func TestBuildRefusesBodyOverLimit(t *testing.T) {
	d := readyDraft()
	long := strings.Repeat(strings.Repeat("a", 99)+"\n", 600)
	d.Summary = long
	for _, i := range []int{0, 1, 4} {
		d.Findings[i].Body, d.Findings[i].SuggestedFix = long, long
	}
	_, err := Build(buildInput(fixtureTarget(), d, "comment", "none", false))
	r, ok := refusal.As(err)
	if !ok || r.Code != refusal.Markdown || r.Details["rule"] != "limit" || r.Fix != "exclude a finding in loupe review or shorten bodies with loupe edit <id> --from -" {
		t.Fatalf("err %#v", err)
	}
}

func TestBuildCountsBodyLimitInCharacters(t *testing.T) {
	d := readyDraft()
	wide := strings.Repeat("é", 30000)
	d.Findings[0].Body, d.Findings[1].Body = wide, wide
	if _, err := Build(buildInput(fixtureTarget(), d, "comment", "none", false)); err != nil {
		t.Fatalf("a body of about 60,000 two-byte characters was refused: %v", err)
	}
	d.Findings[4].Body = wide
	_, err := Build(buildInput(fixtureTarget(), d, "comment", "none", false))
	r, ok := refusal.As(err)
	if !ok || r.Code != refusal.Markdown || r.Details["rule"] != "limit" || !strings.Contains(r.Message, "65536 characters") {
		t.Fatalf("err %#v", err)
	}
}

func TestBuildRefusesInlineCommentOverLimit(t *testing.T) {
	d := readyDraft()
	d.Findings[0].Body, d.Findings[0].SuggestedFix = strings.Repeat("a", 60000), strings.Repeat("b", 10000)
	_, err := Build(buildInput(fixtureTarget(), d, "comment", "blocking", false))
	r, ok := refusal.As(err)
	if !ok || r.Code != refusal.Markdown || r.Details["rule"] != "limit" || !strings.Contains(r.Message, "f-001") ||
		r.Fix != "exclude a finding in loupe review or shorten bodies with loupe edit <id> --from -" {
		t.Fatalf("err %#v", err)
	}
}

func TestBuildRefusesWhenPublishableSetIsNotAccepted(t *testing.T) {
	d := readyDraft()
	delete(d.Decisions, "f-002")
	_, err := Build(buildInput(fixtureTarget(), d, "comment", "none", false))
	if r, ok := refusal.As(err); !ok || r.Code != refusal.NotReady {
		t.Fatalf("err %#v", err)
	}
}

func TestBuildUnattendedComposesFromPublishableSet(t *testing.T) {
	d := readyDraft()
	delete(d.Decisions, "f-002")
	env, err := Build(buildInput(fixtureTarget(), d, "comment", "none", true))
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, f := range env.Findings {
		ids = append(ids, f.ID)
	}
	if !reflect.DeepEqual(ids, []string{"f-001", "f-002", "f-005"}) {
		t.Fatalf("findings %+v, want the pending f-002 included", ids)
	}
	assertOnlyAccepted(t, mustJSON(t, env))
}

// Unattended publication keeps the human's decisions and the finding history, so its counts are derived the same way
// and never forced to 0 (FR-005).
func TestBuildUnattendedCarriesGateCounts(t *testing.T) {
	counts := func(d *draft.Draft, unattended bool) string {
		t.Helper()
		env, err := Build(buildInput(fixtureTarget(), d, "comment", "none", unattended))
		if err != nil {
			t.Fatal(err)
		}
		_, meta, _ := strings.Cut(env.Body, " other=")
		return meta
	}
	if attended, unattended := counts(gateDraft(), false), counts(gateDraft(), true); attended != unattended {
		t.Fatalf("attended %q, unattended %q", attended, unattended)
	}

	untouched := draft.NewEmpty()
	withdrawn := finding("f-002", "issue", false, nil)
	withdrawn.Included = false
	withdrawn.History = []draft.HistoryEntry{{At: fixtureNow, By: draft.ByAgent, Changed: map[string]any{"included": true}}}
	untouched.Findings = []draft.Finding{finding("f-001", "issue", false, nil), withdrawn}
	if got := counts(untouched, true); !strings.HasSuffix(got, " excluded=0 withdrawn=1 reinstated=0 regraded=0 -->\n") {
		t.Fatalf("a draft no human touched: %q", got)
	}

	excluded := draft.NewEmpty()
	excluded.Findings = []draft.Finding{finding("f-001", "issue", false, nil), finding("f-002", "issue", false, nil)}
	excluded.Decisions["f-002"] = draft.Decision{FindingID: "f-002", Decision: draft.DecisionExcluded, FindingRev: 1, At: fixtureNow}
	if got := counts(excluded, true); !strings.HasSuffix(got, " excluded=1 withdrawn=0 reinstated=0 regraded=0 -->\n") {
		t.Fatalf("a human exclusion before an unattended publication: %q", got)
	}
}

// TestBuildUnattendedBodyIsUnchanged is SC-004. The golden holds what an unattended round posted before the human's
// message existed, re-rendered only for specs/020-review-format's rows, with the publication id fixed.
func TestBuildUnattendedBodyIsUnchanged(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000000"
	in := buildInput(fixtureTarget(), readyDraft(), "comment", "all", true)
	in.Viewer, in.PublicationID = "", id
	env, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("..", "..", "testdata", "golden", "publish", "unattended-body.md"))
	if err != nil {
		t.Fatal(err)
	}
	if golden.Normalize(t, env.Body) != golden.Normalize(t, string(want)) {
		t.Fatalf("the unattended body changed:\n%s", env.Body)
	}
}

func TestBuildUnattendedStillRechecksMarkdown(t *testing.T) {
	d := readyDraft()
	delete(d.Decisions, "f-002")
	d.Findings[1].Body = "<pre>raw</pre>"
	_, err := Build(buildInput(fixtureTarget(), d, "comment", "none", true))
	if r, ok := refusal.As(err); !ok || r.Code != refusal.Markdown || r.Fix != "loupe edit f-002 --from -" {
		t.Fatalf("pending body: %#v", err)
	}
}

// The human decides findings in draft.Ordered and the pull request reader receives render.Body. This is the seam
// where the two meet, and the whole claim of the shared order is that the sequence is the same on both sides.
func TestComposedBodyFollowsTheOrderTheHumanDecidedIn(t *testing.T) {
	d := draft.NewEmpty()
	d.Version = 7
	d.Summary = "Looks mostly fine."
	add := func(id, label, sev string, blocking bool) draft.Finding {
		f := finding(id, label, blocking, nil)
		f.Title, f.Body, f.Severity = "Title "+id, "Body "+id+".", sev
		return f
	}
	// Section placement and severity disagree on purpose: a nonblocking critical outranks a blocking minor by
	// severity alone, and the body puts the blocking one first regardless.
	d.Findings = []draft.Finding{
		add("f-001", "issue", "critical", false),
		add("f-002", "issue", "minor", true),
		add("f-003", "question", "critical", true),
		add("f-004", "suggestion", "", false),
		add("f-005", "perf-nit", "trivial", false),
		add("f-006", "issue", "", false),
		add("f-007", "suggestion", "major", true),
	}
	for _, f := range d.Findings {
		accept(d, f.ID)
	}
	env, err := Build(buildInput(fixtureTarget(), d, "comment", "none", false))
	if err != nil {
		t.Fatal(err)
	}
	at := -1
	for _, f := range draft.Ordered(d) {
		i := strings.Index(env.Body, "Title "+f.ID+"<")
		if i < 0 {
			t.Fatalf("%s is not in the composed body:\n%s", f.ID, env.Body)
		}
		if i < at {
			t.Fatalf("%s appears at %d, before a finding the human meets earlier:\n%s", f.ID, i, env.Body)
		}
		at = i
	}
}

// Earlier rounds give way oldest first until the body fits; the round being published never does.
func TestBuildStickyDropsTheOldestRoundsToFit(t *testing.T) {
	block := func(n int) render.Round {
		return stickyRound(n, "abcdef1", fmt.Sprintf("<details>\n<summary>Round %d</summary>\n\n%s\n\n</details>", n, strings.Repeat("x", 30000)))
	}
	in := buildInput(fixtureTarget(), readyDraft(), "comment", "none", false)
	in.Sticky = &StickyBuild{Review: github.Review{ID: 77}, Rounds: 5, Earlier: []render.Round{block(4), block(3), block(2), block(1)}}
	env, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	if n := utf8.RuneCountInString(env.Body); n > maxBodyChars {
		t.Fatalf("body is %d characters", n)
	}
	if !strings.Contains(env.Body, "Round 4") || !strings.Contains(env.Body, "Round 3") || strings.Contains(env.Body, "Round 2") ||
		!strings.Contains(env.Body, "The 2 oldest rounds were dropped") || !strings.Contains(env.Body, " sticky=5 -->") || env.EditReviewID != 77 ||
		!strings.Contains(env.Body, block(3).Anchor) || strings.Contains(env.Body, block(2).Anchor) {
		t.Fatalf("kept the wrong rounds:\n%s", env.Body[:200])
	}
	if len(in.Sticky.Earlier) != 4 {
		t.Fatal("Build changed the caller's rounds")
	}

	d := readyDraft()
	d.Summary = strings.Repeat(strings.Repeat("a", 99)+"\n", 700)
	in = buildInput(fixtureTarget(), d, "comment", "none", true)
	in.Sticky = &StickyBuild{Rounds: 2, Earlier: []render.Round{block(1)}}
	_, err = Build(in)
	if r, ok := refusal.As(err); !ok || r.Details["rule"] != "limit" {
		t.Fatalf("a round over the limit alone must refuse with limit, got %#v", err)
	}
}

// The footer's link to the round before survives the length limit dropping that round's block.
func TestBuildStickyKeepsTheCompareLinkWhenItsRoundIsDropped(t *testing.T) {
	block := "<details>\n<summary>Round 1 · reviewed <code>abcdef1</code> · <code>🟢 no findings</code></summary>\n\n" +
		strings.Repeat("x", 70000) + "\n\n</details>"
	in := buildInput(fixtureTarget(), readyDraft(), "comment", "none", false)
	in.Sticky = &StickyBuild{Review: github.Review{ID: 77}, Rounds: 2, Earlier: []render.Round{stickyRound(1, "abcdef1", block)}}
	env, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(env.Body, "Round 1 · reviewed") || !strings.Contains(env.Body, "The oldest round was dropped") {
		t.Fatalf("the earlier round was not dropped:\n%s", env.Body[:300])
	}
	if !strings.Contains(env.Body, "[changes since round 1](") || !strings.Contains(env.Body, "/compare/abcdef1...") {
		t.Fatalf("the compare link went with the dropped round:\n%s", env.Body[len(env.Body)-600:])
	}
}

// stickyRound is a collapsed round whose anchor names it, so a test can see the anchor go with its round.
func stickyRound(n int, commit, block string) render.Round {
	return render.Round{N: n, Commit: commit, Anchor: fmt.Sprintf("<!-- round %d anchor -->", n), Block: block}
}

// noise is n characters that deflate poorly, so a finding carrying it makes the record nearly as long as the finding.
func noise(n int) string {
	var b strings.Builder
	sum := sha256.Sum256([]byte("seed"))
	for b.Len() < n {
		b.WriteString(hex.EncodeToString(sum[:]))
		sum = sha256.Sum256(sum[:])
	}
	return b.String()[:n]
}

// The record is what the next round reads this one back from, so a body near the limit keeps it whole.
func TestBuildKeepsTheRecordNearTheLimit(t *testing.T) {
	d := readyDraft()
	d.Findings[0].Body = noise(37000)
	env, err := Build(buildInput(fixtureTarget(), d, "comment", "none", false))
	if err != nil {
		t.Fatal(err)
	}
	if n := utf8.RuneCountInString(env.Body); n < maxBodyChars-2000 || n > maxBodyChars {
		t.Fatalf("body is %d characters, want just under %d", n, maxBodyChars)
	}
	records, _, err := render.ReadRecord(env.Body)
	if err != nil {
		t.Fatalf("ReadRecord: %v", err)
	}
	if len(records) != len(env.Findings) || records[0].ID != "f-001" || records[0].Body != d.Findings[0].Body {
		t.Fatalf("the record holds %d findings, the first %s, want %d starting with f-001 and its body", len(records), records[0].ID, len(env.Findings))
	}
}

// A body that fits only without its record is refused, once the earlier rounds have given way, rather than published
// without it.
func TestBuildRefusesABodyTooLongForItsRecord(t *testing.T) {
	d := readyDraft()
	// Past the limit with room to spare: how far noise deflates differs between Go releases, and 38000 characters
	// fell 39 short of the limit under 1.27.
	d.Findings[0].Body = noise(40000)
	plain := buildInput(fixtureTarget(), d, "comment", "none", false)
	earlier := fmt.Sprintf("<details>\n<summary>Round 1</summary>\n\n%s\n\n</details>", strings.Repeat("x", 20000))
	sticky := buildInput(fixtureTarget(), d, "comment", "none", true)
	sticky.Sticky = &StickyBuild{Review: github.Review{ID: 77}, Rounds: 2, Earlier: []render.Round{stickyRound(1, "abcdef1", earlier)}}
	for name, in := range map[string]BuildInput{"plain": plain, "sticky": sticky} {
		t.Run(name, func(t *testing.T) {
			env, err := Build(in)
			r, ok := refusal.As(err)
			if !ok || r.Code != refusal.Markdown || r.Details["rule"] != "limit" {
				t.Fatalf("Build returned %v, a body of %d characters, want the limit refusal", err, utf8.RuneCountInString(env.Body))
			}
		})
	}
}

func TestBuildStickyDropsEarlierRoundsBeforeTheRecord(t *testing.T) {
	d := readyDraft()
	d.Findings[0].Body = noise(30000)
	in := buildInput(fixtureTarget(), d, "comment", "none", false)
	earlier := fmt.Sprintf("<details>\n<summary>Round 1</summary>\n\n%s\n\n</details>", strings.Repeat("x", 20000))
	in.Sticky = &StickyBuild{Review: github.Review{ID: 77}, Rounds: 2, Earlier: []render.Round{stickyRound(1, "abcdef1", earlier)}}
	env, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(env.Body, "Round 1") {
		t.Fatal("the earlier round was kept")
	}
	if _, _, err := render.ReadRecord(env.Body); err != nil {
		t.Fatalf("the record was not kept: %v", err)
	}
}

func TestBuildCarriesTheDraftsAssessments(t *testing.T) {
	d := readyDraft()
	d.Assessments = openAndAddressed()
	env, err := Build(buildInput(fixtureTarget(), d, "comment", "none", false))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(env.Assessments, d.Assessments) {
		t.Fatalf("envelope assessments %+v", env.Assessments)
	}
	if _, assessed, err := render.ReadRecord(env.Body); err != nil || len(assessed) != 2 || assessed[0].Finding.FiledIn.Commit != "0ld0000" {
		t.Fatalf("record assessments %+v, %v", assessed, err)
	}
}

// The note is text around the round, not part of it: the digest, the findings and the inline comments are the ones the
// round composes without it.
func TestBuildNoteLeavesThePublishableSetAlone(t *testing.T) {
	in := buildInput(fixtureTarget(), readyDraft(), "comment", "none", true)
	in.Sticky = &StickyBuild{Rounds: 1}
	plain, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	in.Note = "Pushed more commits? Add the `ai-review` label."
	noted, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	if noted.Digest != plain.Digest || !reflect.DeepEqual(noted.Findings, plain.Findings) || !reflect.DeepEqual(noted.Comments, plain.Comments) {
		t.Fatalf("the note changed the publishable set:\nplain %+v\nnoted %+v", plain, noted)
	}
	if strings.Count(noted.Body, in.Note) != 1 || strings.Contains(plain.Body, in.Note) {
		t.Fatalf("the note is not in the body once:\n%s", noted.Body)
	}
}

func TestBuildRechecksTheNote(t *testing.T) {
	in := buildInput(fixtureTarget(), readyDraft(), "comment", "none", true)
	in.Sticky = &StickyBuild{Rounds: 1}
	in.Note = "<!-- loupe-note-end -->"
	_, err := Build(in)
	r, ok := refusal.As(err)
	if !ok || r.Code != refusal.Markdown || !strings.HasPrefix(r.Message, "note ") || !strings.Contains(r.Fix, "--note") {
		t.Fatalf("got %v, want a markdown refusal naming the note", err)
	}
	in.Note, in.Sticky = "A note.", nil
	if _, err := Build(in); err == nil || err.Error() != "a note needs a sticky review" {
		t.Fatalf("a note composed into a review that is not sticky: got %v", err)
	}
}

// Over the limit, the note is named first: a pipeline can shorten it without touching the draft.
func TestBuildNamesTheNoteOverTheLimit(t *testing.T) {
	in := buildInput(fixtureTarget(), readyDraft(), "comment", "none", true)
	in.Sticky = &StickyBuild{Rounds: 1}
	in.Note = strings.Repeat("a", maxBodyChars-1024)
	_, err := Build(in)
	if r, ok := refusal.As(err); !ok || r.Details["rule"] != "limit" || !strings.HasPrefix(r.Fix, "shorten --note") {
		t.Fatalf("got %v, want a limit refusal naming the note", err)
	}
}

// A heading belongs to the draft and the review interface: the envelope, and so the attempt and the receipt, carry the
// range alone.
func TestBuildLeavesTheHeadingOut(t *testing.T) {
	d := readyDraft()
	d.Findings[1].Location.Heading = "Rollout"
	env, err := Build(buildInput(fixtureTarget(), d, "comment", "all", false))
	if err != nil {
		t.Fatal(err)
	}
	if data := mustJSON(t, env); strings.Contains(data, "heading") || strings.Contains(data, "Rollout") {
		t.Fatalf("envelope carries the heading:\n%s", data)
	}
	if loc := env.Findings[1].Location; loc == nil || *loc != (draft.Location{Path: "a.go", Side: draft.SideRight, Line: 12, StartLine: 10}) {
		t.Fatalf("envelope location %+v", loc)
	}
}

// Publish rechecks the allowlist, never finding ids: a stored draft publishes as it would have before the check, and
// the human's message is their own words.
func TestBuildDoesNotCheckFindingIDs(t *testing.T) {
	d := readyDraft()
	d.Summary = "f-001 is the retry loop."
	for i := range d.Findings {
		d.Findings[i].Title, d.Findings[i].Body, d.Findings[i].Impact = "So f-002 reproduces", "As f-002 showed.", "Like f-003."
	}
	attended := buildInput(fixtureTarget(), d, "comment", "none", false)
	attended.Message = "Thanks; f-002 is the one to look at."
	for name, in := range map[string]BuildInput{"attended": attended, "unattended": buildInput(fixtureTarget(), d, "comment", "none", true)} {
		env, err := Build(in)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !strings.Contains(env.Body, "As f-002 showed.") {
			t.Fatalf("%s: the stored body is not published as stored:\n%s", name, env.Body)
		}
	}
}
