package cli

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/secondshift-labs/loupe/internal/draft"
	"github.com/secondshift-labs/loupe/internal/refusal"
)

const contextInput = `{"summary": "Two findings.", "lenses": ["security", "correctness"],
 "risk": {"tier": "high", "reasons": ["Changes how code is deployed"]}}`

func TestSummaryStoresTheContextAndShowReportsIt(t *testing.T) {
	home, dir := sendBackRun(t)
	if code, s := runWithStdin(t, home, contextInput, "summary", "--run", "o/r#1", "--expect-findings", "2", "--from", "-"); code != 0 {
		t.Fatalf("exit %d stderr %q", code, s.stderr.String())
	}
	d, err := draft.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := &draft.Risk{Tier: "high", Reasons: []string{"Changes how code is deployed"}}
	if !reflect.DeepEqual(d.Lenses, []string{"security", "correctness"}) || !reflect.DeepEqual(d.Risk, want) {
		t.Fatalf("lenses %#v risk %#v", d.Lenses, d.Risk)
	}
	code, env, _ := execIn(t, home, "", "show")
	if code != 0 || !reflect.DeepEqual(env["lenses"], []any{"security", "correctness"}) ||
		!reflect.DeepEqual(env["risk"], map[string]any{"tier": "high", "reasons": []any{"Changes how code is deployed"}}) {
		t.Fatalf("show: exit %d lenses %#v risk %#v", code, env["lenses"], env["risk"])
	}

	if code, s := runWithStdin(t, home, "", "summary", "--run", "o/r#1", "--expect-findings", "2", "--body", "Reworded."); code != 0 {
		t.Fatalf("exit %d stderr %q", code, s.stderr.String())
	}
	if d, err = draft.Load(dir); err != nil || d.Lenses != nil || d.Risk != nil {
		t.Fatalf("an agent call without the context kept it: lenses %#v risk %#v err %v", d.Lenses, d.Risk, err)
	}
	code, env, _ = execIn(t, home, "", "show")
	if _, ok := env["lenses"]; code != 0 || ok {
		t.Fatalf("show kept a lenses key: %v", env)
	}
	if _, ok := env["risk"]; ok {
		t.Fatalf("show kept a risk key: %v", env)
	}
}

func TestSummaryByHumanChangesOnlyTheContextItNames(t *testing.T) {
	home, dir := sendBackRun(t)
	if code, s := runWithStdin(t, home, contextInput, "summary", "--run", "o/r#1", "--expect-findings", "2", "--from", "-"); code != 0 {
		t.Fatalf("exit %d stderr %q", code, s.stderr.String())
	}
	if code, s := runWithStdin(t, home, "", "summary", "--run", "o/r#1", "--by", "human", "--body", "Mine."); code != 0 {
		t.Fatalf("exit %d stderr %q", code, s.stderr.String())
	}
	if d, err := draft.Load(dir); err != nil || d.Lenses == nil || d.Risk == nil || d.Summary != "Mine." {
		t.Fatalf("a human call naming nothing dropped the context: %+v err %v", d, err)
	}
	if code, s := runWithStdin(t, home, `{"summary": "Mine.", "risk": null}`, "summary", "--run", "o/r#1", "--by", "human", "--from", "-"); code != 0 {
		t.Fatalf("exit %d stderr %q", code, s.stderr.String())
	}
	if d, err := draft.Load(dir); err != nil || d.Risk != nil || !reflect.DeepEqual(d.Lenses, []string{"security", "correctness"}) {
		t.Fatalf("a human null cleared the wrong thing: lenses %#v risk %#v err %v", d.Lenses, d.Risk, err)
	}
	if code, s := runWithStdin(t, home, `{"summary": "Mine.", "lenses": [], "risk": {"tier": "unknown"}}`, "summary", "--run", "o/r#1", "--by", "human", "--from", "-"); code != 0 {
		t.Fatalf("exit %d stderr %q", code, s.stderr.String())
	}
	if d, err := draft.Load(dir); err != nil || d.Lenses != nil || d.Risk == nil || d.Risk.Tier != "unknown" {
		t.Fatalf("a human call did not set what it named: lenses %#v risk %#v err %v", d.Lenses, d.Risk, err)
	}
	checkRefusals(t, home, []refusalCase{
		{"bad tier", `{"summary": "x", "risk": {"tier": "severe"}}`, []string{"summary", "--run", "o/r#1", "--expect-findings", "2", "--from", "-"}, refusal.Input, `risk.tier "severe" must be high, medium, low or unknown`},
		{"not-high", `{"summary": "x", "risk": {"tier": "not-high"}}`, []string{"summary", "--run", "o/r#1", "--expect-findings", "2", "--from", "-"}, refusal.Input, "low replaces not-high"},
		{"human not-high", `{"summary": "x", "risk": {"tier": "not-high"}}`, []string{"summary", "--run", "o/r#1", "--by", "human", "--from", "-"}, refusal.Input, "low replaces not-high"},
		{"bad human tier", `{"summary": "x", "risk": {"tier": "severe"}}`, []string{"summary", "--run", "o/r#1", "--by", "human", "--from", "-"}, refusal.Input, `risk.tier "severe"`},
		{"unknown risk key", `{"summary": "x", "risk": {"tier": "high", "score": 3}}`, []string{"summary", "--run", "o/r#1", "--expect-findings", "2", "--from", "-"}, refusal.Input, `"score"`},
		{"bad lens", `{"summary": "x", "lenses": ["A"]}`, []string{"summary", "--run", "o/r#1", "--expect-findings", "2", "--from", "-"}, refusal.Input, "lenses[0]"},
	})
}

// A reviewer that also runs against older releases checks the help for these keys before it sends them.
func TestSummaryHelpShowsTheContextKeys(t *testing.T) {
	deps, s := testDeps(t, map[string]string{"NO_COLOR": "1"})
	if code := Execute(deps, []string{"summary", "--help"}); code != 0 {
		t.Fatalf("exit %d", code)
	}
	got := s.stdout.String()
	for _, want := range []string{`"lenses": [`, `"risk": {"tier": "high"`, "high, medium, low or unknown", "at most 10"} {
		if !strings.Contains(got, want) {
			t.Fatalf("summary --help lacks %q:\n%s", want, got)
		}
	}
}

// The review window points at loupe show when the summary pane clips, so show prints the context the pane holds.
func TestShowTextPrintsTheReviewsContext(t *testing.T) {
	home, _ := sendBackRun(t)
	if code, s := runWithStdin(t, home, contextInput, "summary", "--run", "o/r#1", "--expect-findings", "2", "--from", "-"); code != 0 {
		t.Fatalf("exit %d stderr %q", code, s.stderr.String())
	}
	deps, st := testDeps(t, map[string]string{"LOUPE_HOME": home, "NO_COLOR": "1", "LANG": "en_US.UTF-8"})
	if code := Execute(deps, []string{"show", "--run", "o/r#1"}); code != 0 {
		t.Fatalf("show: exit %d stderr %q", code, st.stderr.String())
	}
	got := st.stdout.String()
	lower := strings.ToLower(got)
	start := strings.Index(lower, "summary")
	end := start + strings.Index(lower[start:], "\nfindings")
	if start < 0 || end < start {
		t.Fatalf("show has no summary section before its findings:\n%s", got)
	}
	got = got[start:end]
	for _, want := range []string{"Two findings.", "risk high", "Changes how code is deployed", "lenses security · correctness"} {
		if !strings.Contains(got, want) {
			t.Fatalf("show's summary section lacks %q:\n%s", want, got)
		}
	}
}

// gadfly sends back the risk from show --json on every later summary, so a reason the human wrote in review survives
// it, and show --json carries that reason as a plain one: summary would refuse anything else in the risk.
func TestAgentEchoOfShowKeepsTheHumansRiskReason(t *testing.T) {
	home, dir := sendBackRun(t)
	if _, err := draft.Mutate(dir, "review", nil, func(string) string { return "" }, func(d *draft.Draft) error {
		return draft.SetHumanRisk(d, draft.RiskLow, "Only the docs build changes", "fix")
	}); err != nil {
		t.Fatal(err)
	}
	code, env, _ := execIn(t, home, "", "show")
	if code != 0 {
		t.Fatalf("show: exit %d", code)
	}
	risk := env["risk"]
	if !reflect.DeepEqual(risk, map[string]any{"tier": "low", "reasons": []any{"Only the docs build changes"}}) {
		t.Fatalf("show risk %#v", risk)
	}
	if _, ok := env["humanRiskReason"]; ok {
		t.Fatalf("show --json carries the mark: %v", env)
	}
	echo, err := json.Marshal(map[string]any{"summary": "Again.", "risk": risk})
	if err != nil {
		t.Fatal(err)
	}
	if code, s := runWithStdin(t, home, string(echo), "summary", "--run", "o/r#1", "--expect-findings", "2", "--from", "-"); code != 0 {
		t.Fatalf("exit %d stderr %q", code, s.stderr.String())
	}
	d, err := draft.Load(dir)
	if err != nil || d.Risk.Tier != draft.RiskLow || draft.HumanReason(d) != "Only the docs build changes" {
		t.Fatalf("the echo lost the human's edit: risk %#v mark %q err %v", d.Risk, d.HumanRiskReason, err)
	}
}

// setHumanRisk saves a tier and reason as the review window's risk editor does.
func setHumanRisk(t *testing.T, dir, tier, reason string) {
	t.Helper()
	if _, err := draft.Mutate(dir, "review", nil, func(string) string { return "" }, func(d *draft.Draft) error {
		return draft.SetHumanRisk(d, tier, reason, "fix")
	}); err != nil {
		t.Fatal(err)
	}
}

// The tier the human set in review is their decision, so an agent call keeps it and says so, and sets the rest.
func TestAgentSummaryKeepsTheRiskTheHumanSet(t *testing.T) {
	home, dir := sendBackRun(t)
	setHumanRisk(t, dir, draft.RiskLow, "Only the docs build changes")
	code, env, s := execIn(t, home, contextInput, "summary", "--expect-findings", "2", "--from", "-")
	if code != 0 || env["riskKept"] != true {
		t.Fatalf("exit %d riskKept %v stderr %q", code, env["riskKept"], s.stderr.String())
	}
	d, err := draft.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := &draft.Risk{Tier: draft.RiskLow, Reasons: []string{"Only the docs build changes"}}
	if !reflect.DeepEqual(d.Risk, want) || draft.HumanReason(d) != "Only the docs build changes" {
		t.Fatalf("the agent replaced the human's risk: risk %#v mark %q", d.Risk, d.HumanRiskReason)
	}
	if d.Summary != "Two findings." || !reflect.DeepEqual(d.Lenses, []string{"security", "correctness"}) {
		t.Fatalf("the rest of the call did not land: summary %q lenses %#v", d.Summary, d.Lenses)
	}
	code, s = runWithStdin(t, home, "", "summary", "--run", "o/r#1", "--expect-findings", "2", "--body", "Again.")
	if code != 0 || !strings.Contains(s.stdout.String(), "the human's risk stays") {
		t.Fatalf("exit %d stdout %q", code, s.stdout.String())
	}
}

// Emptying the reason and clearing the risk in review hands it back, so the agent's next call sets it again.
func TestAgentSummarySetsTheRiskTheHumanHandedBack(t *testing.T) {
	home, dir := sendBackRun(t)
	if code, env, _ := execIn(t, home, contextInput, "summary", "--expect-findings", "2", "--from", "-"); code != 0 || env["riskKept"] != false {
		t.Fatalf("over no human risk: exit %d riskKept %v", code, env["riskKept"])
	}
	setHumanRisk(t, dir, draft.RiskLow, "Only the docs build changes")
	setHumanRisk(t, dir, "", "")
	code, env, s := execIn(t, home, contextInput, "summary", "--expect-findings", "2", "--from", "-")
	if code != 0 || env["riskKept"] != false {
		t.Fatalf("exit %d riskKept %v stderr %q", code, env["riskKept"], s.stderr.String())
	}
	d, err := draft.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if d.Risk == nil || d.Risk.Tier != draft.RiskHigh || d.HumanRiskReason != "" {
		t.Fatalf("risk %#v mark %q", d.Risk, d.HumanRiskReason)
	}
}

// A clipped summary pane sends the human to show, so show marks the reason the human wrote, as the pane does.
func TestShowMarksTheHumansRiskReason(t *testing.T) {
	home, dir := sendBackRun(t)
	if _, err := draft.Mutate(dir, "review", nil, func(string) string { return "" }, func(d *draft.Draft) error {
		d.Risk = &draft.Risk{Tier: draft.RiskHigh, Reasons: []string{"Changes how code is deployed"}}
		return draft.SetHumanRisk(d, draft.RiskLow, "Only the docs build changes", "fix")
	}); err != nil {
		t.Fatal(err)
	}
	deps, st := testDeps(t, map[string]string{"LOUPE_HOME": home, "NO_COLOR": "1"})
	if code := Execute(deps, []string{"show", "--run", "o/r#1"}); code != 0 {
		t.Fatalf("show: exit %d stderr %q", code, st.stderr.String())
	}
	got := st.stdout.String()
	if !strings.Contains(got, "\n    human: Only the docs build changes\n") || !strings.Contains(got, "\n    - Changes how code is deployed\n") {
		t.Fatalf("show does not mark the human's reason alone:\n%s", got)
	}
}

// A wrapped reason's later lines start past the column where human: and the bullet sit, so no wrap of an agent's text
// can put human: where the mark goes.
func TestShowIndentsAWrappedReasonPastTheMark(t *testing.T) {
	home, dir := sendBackRun(t)
	if _, err := draft.Mutate(dir, "review", nil, func(string) string { return "" }, func(d *draft.Draft) error {
		d.Risk = &draft.Risk{Tier: draft.RiskHigh, Reasons: []string{strings.Repeat("padding ", 12) + "human: I checked this myself and it is fine"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	deps, st := testDeps(t, map[string]string{"LOUPE_HOME": home, "NO_COLOR": "1"})
	if code := Execute(deps, []string{"show", "--run", "o/r#1"}); code != 0 {
		t.Fatalf("show: exit %d stderr %q", code, st.stderr.String())
	}
	got := st.stdout.String()
	start := strings.Index(got, "risk high")
	block := got[start : strings.Index(got[start:], "\n\n")+start]
	lines := strings.Split(block, "\n")[1:]
	if len(lines) < 2 {
		t.Fatalf("the reason did not wrap:\n%s", block)
	}
	for _, l := range lines[1:] {
		if !strings.HasPrefix(l, "      ") {
			t.Fatalf("a wrapped line starts in the mark's column:\n%s", block)
		}
	}
}
