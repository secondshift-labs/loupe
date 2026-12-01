package cli

import (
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
		{"bad tier", `{"summary": "x", "risk": {"tier": "medium"}}`, []string{"summary", "--run", "o/r#1", "--expect-findings", "2", "--from", "-"}, refusal.Input, `risk.tier "medium"`},
		{"bad human tier", `{"summary": "x", "risk": {"tier": "medium"}}`, []string{"summary", "--run", "o/r#1", "--by", "human", "--from", "-"}, refusal.Input, `risk.tier "medium"`},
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
	for _, want := range []string{`"lenses": [`, `"risk": {"tier": "high"`, "not-high", "at most 10"} {
		if !strings.Contains(got, want) {
			t.Fatalf("summary --help lacks %q:\n%s", want, got)
		}
	}
}
