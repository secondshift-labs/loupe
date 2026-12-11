package draft

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/secondshift-labs/loupe/internal/refusal"
	"github.com/secondshift-labs/loupe/internal/testutil/refusaltest"
)

func TestSetContextStoresAndClearsForTheAgent(t *testing.T) {
	d := NewEmpty()
	risk := &Risk{Tier: RiskHigh, Reasons: []string{"Changes how code is deployed"}}
	if err := SetContext(d, Context{Lenses: []string{"security", "security", "correctness"}, Risk: risk}, ByAgent); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(d.Lenses, []string{"security", "correctness"}) || !reflect.DeepEqual(d.Risk, risk) {
		t.Fatalf("lenses %#v risk %#v", d.Lenses, d.Risk)
	}
	if err := SetContext(d, Context{}, ByAgent); err != nil || d.Lenses != nil || d.Risk != nil {
		t.Fatalf("an agent call without context kept it: err %v lenses %#v risk %#v", err, d.Lenses, d.Risk)
	}
}

// A human call changes only what it names, so the human can drop the agent's risk without restating the lenses.
func TestSetContextChangesOnlyWhatTheHumanNames(t *testing.T) {
	d := NewEmpty()
	if err := SetContext(d, Context{Lenses: []string{"a"}, Risk: &Risk{Tier: RiskHigh}}, ByAgent); err != nil {
		t.Fatal(err)
	}
	if err := SetContext(d, Context{}, ByHuman); err != nil || d.Lenses == nil || d.Risk == nil {
		t.Fatalf("a human call naming nothing dropped the context: err %v lenses %#v risk %#v", err, d.Lenses, d.Risk)
	}
	if err := SetContext(d, Context{SetRisk: true}, ByHuman); err != nil || d.Risk != nil || !reflect.DeepEqual(d.Lenses, []string{"a"}) {
		t.Fatalf("clearing the risk: err %v lenses %#v risk %#v", err, d.Lenses, d.Risk)
	}
	if err := SetContext(d, Context{SetLenses: true, Lenses: []string{"b"}, SetRisk: true, Risk: &Risk{Tier: RiskLow}}, ByHuman); err != nil ||
		!reflect.DeepEqual(d.Lenses, []string{"b"}) || d.Risk.Tier != RiskLow {
		t.Fatalf("replacing both: err %v lenses %#v risk %#v", err, d.Lenses, d.Risk)
	}
	r := refusaltest.Want(t, SetContext(d, Context{SetRisk: true, Risk: &Risk{Tier: "severe"}}, ByHuman), refusal.Input)
	if d.Risk.Tier != RiskLow || !strings.Contains(r.Message, "risk.tier") {
		t.Fatalf("a bad human risk: message %q risk %#v", r.Message, d.Risk)
	}
}

func TestSetContextAcceptsEveryTier(t *testing.T) {
	for _, tier := range []string{RiskHigh, RiskMedium, RiskLow, RiskUnknown} {
		d := NewEmpty()
		if err := SetContext(d, Context{Risk: &Risk{Tier: tier}}, ByAgent); err != nil || d.Risk == nil || d.Risk.Tier != tier {
			t.Fatalf("%s: err %v risk %#v", tier, err, d.Risk)
		}
	}
}

func TestSetContextStoresEmptyReasonsAsAbsent(t *testing.T) {
	d := NewEmpty()
	if err := SetContext(d, Context{Risk: &Risk{Tier: RiskLow, Reasons: []string{}}}, ByAgent); err != nil {
		t.Fatal(err)
	}
	if d.Risk.Reasons != nil {
		t.Fatalf("reasons %#v, want nil", d.Risk.Reasons)
	}
}

func TestSetContextRefusesABadRisk(t *testing.T) {
	eleven := make([]string, 11)
	for i := range eleven {
		eleven[i] = "Reason."
	}
	cases := []struct {
		name string
		risk Risk
		code refusal.Code
		want string
	}{
		{"tier", Risk{Tier: "severe"}, refusal.Input, `risk.tier "severe" must be high, medium, low or unknown`},
		{"not-high", Risk{Tier: "not-high"}, refusal.Input, `risk.tier "not-high" must be high, medium, low or unknown; low replaces not-high`},
		{"no tier", Risk{}, refusal.Input, `risk.tier ""`},
		{"too many", Risk{Tier: RiskHigh, Reasons: eleven}, refusal.Input, "11 entries"},
		{"empty", Risk{Tier: RiskHigh, Reasons: []string{"ok", " "}}, refusal.Input, "risk.reasons[1]"},
		{"line break", Risk{Tier: RiskHigh, Reasons: []string{"one\ntwo"}}, refusal.Input, "risk.reasons[0]"},
		{"long", Risk{Tier: RiskHigh, Reasons: []string{strings.Repeat("a", 201)}}, refusal.Input, "201 characters"},
		{"html", Risk{Tier: RiskHigh, Reasons: []string{"a <details> b"}}, refusal.Markdown, ""},
		{"finding id", Risk{Tier: RiskHigh, Reasons: []string{"See f-002."}}, refusal.Markdown, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := NewEmpty()
			r := refusaltest.Want(t, SetContext(d, Context{Risk: &c.risk}, ByAgent), c.code)
			if !strings.Contains(r.Message, c.want) || d.Risk != nil {
				t.Fatalf("message %q risk %#v", r.Message, d.Risk)
			}
		})
	}
}

func TestSetContextAcceptsTheLongestReason(t *testing.T) {
	if err := SetContext(NewEmpty(), Context{Risk: &Risk{Tier: RiskHigh, Reasons: []string{strings.Repeat("a", 200)}}}, ByAgent); err != nil {
		t.Fatal(err)
	}
}

func TestSetContextRefusesABadLens(t *testing.T) {
	d := NewEmpty()
	r := refusaltest.Want(t, SetContext(d, Context{Lenses: []string{"Bad"}}, ByAgent), refusal.Input)
	if !strings.Contains(r.Message, "lenses[0]") || d.Lenses != nil {
		t.Fatalf("message %q lenses %#v", r.Message, d.Lenses)
	}
}

func TestDigestCoversTheContext(t *testing.T) {
	d := digestDraft()
	d.Lenses, d.Risk = nil, nil
	before := Digest(d)
	d.Lenses = []string{"security"}
	withLenses := Digest(d)
	d.Risk = &Risk{Tier: RiskHigh}
	if withLenses == before || Digest(d) == withLenses {
		t.Fatal("the digest does not cover the context")
	}
}

func TestSetHumanRiskPutsTheHumansReasonFirst(t *testing.T) {
	d := NewEmpty()
	d.Summary, d.Verdict, d.Lenses = "s", "approve", []string{"security"}
	d.Risk = &Risk{Tier: RiskHigh, Reasons: []string{"Changes how code is deployed", "Touches the signing token"}}
	if err := SetHumanRisk(d, RiskLow, "Only the docs build changes", "fix"); err != nil {
		t.Fatal(err)
	}
	want := &Risk{Tier: RiskLow, Reasons: []string{"Only the docs build changes", "Changes how code is deployed", "Touches the signing token"}}
	if !reflect.DeepEqual(d.Risk, want) || d.HumanRiskReason != "Only the docs build changes" {
		t.Fatalf("risk %#v mark %q", d.Risk, d.HumanRiskReason)
	}
	if d.Summary != "s" || d.Verdict != "approve" || !reflect.DeepEqual(d.Lenses, []string{"security"}) {
		t.Fatalf("the rest of the summary changed: %q %q %#v", d.Summary, d.Verdict, d.Lenses)
	}
	if HumanReason(d) != "Only the docs build changes" {
		t.Fatalf("HumanReason = %q", HumanReason(d))
	}
}

// The human's reason is theirs to replace or empty; the agent's reasons stay in their order either way.
func TestSetHumanRiskReplacesOrDropsTheHumansOwnReason(t *testing.T) {
	d := NewEmpty()
	d.Risk = &Risk{Tier: RiskHigh, Reasons: []string{"mine", "agent one", "agent two"}}
	d.HumanRiskReason = "mine"
	if err := SetHumanRisk(d, RiskHigh, "mine, reworded", "fix"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(d.Risk.Reasons, []string{"mine, reworded", "agent one", "agent two"}) || d.HumanRiskReason != "mine, reworded" {
		t.Fatalf("replacing: reasons %#v mark %q", d.Risk.Reasons, d.HumanRiskReason)
	}
	if err := SetHumanRisk(d, RiskHigh, "  ", "fix"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(d.Risk.Reasons, []string{"agent one", "agent two"}) || d.HumanRiskReason != "" {
		t.Fatalf("emptying: reasons %#v mark %q", d.Risk.Reasons, d.HumanRiskReason)
	}
}

func TestSetHumanRiskStoresAReasonTheAgentGaveOnce(t *testing.T) {
	d := NewEmpty()
	d.Risk = &Risk{Tier: RiskHigh, Reasons: []string{"agent one", "agent two"}}
	if err := SetHumanRisk(d, RiskHigh, "agent two", "fix"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(d.Risk.Reasons, []string{"agent two", "agent one"}) || d.HumanRiskReason != "agent two" {
		t.Fatalf("reasons %#v mark %q", d.Risk.Reasons, d.HumanRiskReason)
	}
}

func TestSetHumanRiskAddsAVerdictWhereThereWasNone(t *testing.T) {
	d := NewEmpty()
	if err := SetHumanRisk(d, RiskUnknown, "Not checked yet", "fix"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(d.Risk, &Risk{Tier: RiskUnknown, Reasons: []string{"Not checked yet"}}) || d.HumanRiskReason != "Not checked yet" {
		t.Fatalf("risk %#v mark %q", d.Risk, d.HumanRiskReason)
	}
}

func TestSetHumanRiskClearsTheRiskAndTheMark(t *testing.T) {
	d := NewEmpty()
	d.Risk, d.HumanRiskReason = &Risk{Tier: RiskHigh, Reasons: []string{"mine"}}, "mine"
	if err := SetHumanRisk(d, "", "", "fix"); err != nil {
		t.Fatal(err)
	}
	if d.Risk != nil || d.HumanRiskReason != "" {
		t.Fatalf("risk %#v mark %q", d.Risk, d.HumanRiskReason)
	}
	if err := SetHumanRisk(d, "", "", "fix"); err != ErrNoChange {
		t.Fatalf("clearing nothing: %v, want ErrNoChange", err)
	}
}

func TestSetHumanRiskReportsNoChange(t *testing.T) {
	d := NewEmpty()
	d.Risk, d.HumanRiskReason = &Risk{Tier: RiskHigh, Reasons: []string{"mine", "agent"}}, "mine"
	if err := SetHumanRisk(d, RiskHigh, "mine", "fix"); err != ErrNoChange {
		t.Fatalf("err %v, want ErrNoChange", err)
	}
}

func TestSetHumanRiskRefuses(t *testing.T) {
	ten := make([]string, 10)
	for i := range ten {
		ten[i] = "agent reason " + string(rune('a'+i))
	}
	for _, c := range []struct {
		name, tier, reason, want string
		code                     refusal.Code
	}{
		{"a reason with no tier", "", "mine", "needs a tier", refusal.Input},
		{"an unknown tier", "severe", "", "risk.tier", refusal.Input},
		{"an eleventh reason", RiskHigh, "mine", "10 reasons", refusal.Input},
		{"a line break", RiskLow, "one\ntwo", "line break", refusal.Input},
		{"a finding id", RiskLow, "see f-001", "f-001", refusal.Markdown},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := NewEmpty()
			if c.name == "an eleventh reason" {
				d.Risk = &Risk{Tier: RiskHigh, Reasons: append([]string(nil), ten...)}
			}
			before := d.Risk
			r := refusaltest.Want(t, SetHumanRisk(d, c.tier, c.reason, "the fix"), c.code)
			if !strings.Contains(r.Message, c.want) || d.Risk != before || d.HumanRiskReason != "" {
				t.Fatalf("message %q risk %#v mark %q", r.Message, d.Risk, d.HumanRiskReason)
			}
		})
	}
}

// A human call that replaces the risk keeps the mark only while the human's reason is still among the reasons.
func TestSetContextKeepsTheMarkOnlyWhileItsReasonStays(t *testing.T) {
	d := NewEmpty()
	d.Risk, d.HumanRiskReason = &Risk{Tier: RiskLow, Reasons: []string{"mine", "agent"}}, "mine"
	echo := &Risk{Tier: RiskLow, Reasons: []string{"mine", "agent"}}
	if err := SetContext(d, Context{Risk: echo}, ByAgent); err != nil || d.HumanRiskReason != "mine" {
		t.Fatalf("an echo dropped the mark: err %v mark %q", err, d.HumanRiskReason)
	}
	if err := SetContext(d, Context{}, ByHuman); err != nil || d.HumanRiskReason != "mine" {
		t.Fatalf("a human call naming no risk dropped the mark: err %v mark %q", err, d.HumanRiskReason)
	}
	if err := SetContext(d, Context{SetRisk: true, Risk: &Risk{Tier: RiskHigh, Reasons: []string{"agent"}}}, ByHuman); err != nil || d.HumanRiskReason != "" {
		t.Fatalf("a risk without the reason kept the mark: err %v mark %q", err, d.HumanRiskReason)
	}
	d.Risk, d.HumanRiskReason = &Risk{Tier: RiskLow, Reasons: []string{"mine"}}, "mine"
	if err := SetContext(d, Context{SetRisk: true}, ByHuman); err != nil || d.HumanRiskReason != "" {
		t.Fatalf("clearing the risk kept the mark: err %v mark %q", err, d.HumanRiskReason)
	}
}

// A risk the human set in review is their decision, so an agent call keeps it whatever risk it sends, and still sets
// the lenses.
func TestSetContextKeepsTheHumansRiskFromTheAgent(t *testing.T) {
	d := NewEmpty()
	d.Risk = &Risk{Tier: RiskHigh, Reasons: []string{"agent"}}
	if err := SetHumanRisk(d, RiskLow, "mine", "fix"); err != nil {
		t.Fatal(err)
	}
	want := &Risk{Tier: RiskLow, Reasons: []string{"mine", "agent"}}
	for _, c := range []Context{
		{Lenses: []string{"security"}, Risk: &Risk{Tier: RiskHigh, Reasons: []string{"other"}}},
		{Lenses: []string{"security"}},
	} {
		if !KeepsRisk(d, ByAgent) {
			t.Fatal("KeepsRisk is false for an agent call over the human's risk")
		}
		if err := SetContext(d, c, ByAgent); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(d.Risk, want) || HumanReason(d) != "mine" || !reflect.DeepEqual(d.Lenses, []string{"security"}) {
			t.Fatalf("risk %#v mark %q lenses %#v", d.Risk, d.HumanRiskReason, d.Lenses)
		}
	}
	r := refusaltest.Want(t, SetContext(d, Context{Risk: &Risk{Tier: "severe"}}, ByAgent), refusal.Input)
	if !strings.Contains(r.Message, "risk.tier") {
		t.Fatalf("a bad agent risk over the human's: message %q", r.Message)
	}
	if KeepsRisk(d, ByHuman) {
		t.Fatal("KeepsRisk is true for a human call")
	}
}

func TestSetContextSetsTheRiskWhenTheHumanSetNone(t *testing.T) {
	d := NewEmpty()
	d.Risk = &Risk{Tier: RiskHigh, Reasons: []string{"agent"}}
	if KeepsRisk(d, ByAgent) {
		t.Fatal("KeepsRisk is true over the agent's own risk")
	}
	if err := SetContext(d, Context{Risk: &Risk{Tier: RiskMedium}}, ByAgent); err != nil || d.Risk.Tier != RiskMedium {
		t.Fatalf("err %v risk %#v", err, d.Risk)
	}
}

// Emptying the human's reason in review, with the tier kept or cleared, hands the risk back to the agent.
func TestSetContextSetsTheRiskOnceTheHumanHandsItBack(t *testing.T) {
	for _, tier := range []string{"", RiskLow} {
		d := NewEmpty()
		d.Risk = &Risk{Tier: RiskHigh, Reasons: []string{"agent"}}
		if err := SetHumanRisk(d, RiskLow, "mine", "fix"); err != nil {
			t.Fatal(err)
		}
		if err := SetHumanRisk(d, tier, "", "fix"); err != nil {
			t.Fatal(err)
		}
		if KeepsRisk(d, ByAgent) {
			t.Fatalf("tier %q: KeepsRisk is true after the human handed the risk back", tier)
		}
		want := &Risk{Tier: RiskMedium, Reasons: []string{"new"}}
		if err := SetContext(d, Context{Risk: want}, ByAgent); err != nil || !reflect.DeepEqual(d.Risk, want) || d.HumanRiskReason != "" {
			t.Fatalf("tier %q: err %v risk %#v mark %q", tier, err, d.Risk, d.HumanRiskReason)
		}
	}
}

// A mark edited in by hand that names no reason marks nothing.
func TestHumanReasonIsEmptyWhenItsTextIsNotAmongTheReasons(t *testing.T) {
	d := NewEmpty()
	d.Risk, d.HumanRiskReason = &Risk{Tier: RiskHigh, Reasons: []string{"agent"}}, "gone"
	if got := HumanReason(d); got != "" {
		t.Fatalf("HumanReason = %q", got)
	}
	d.Risk = nil
	if got := HumanReason(d); got != "" {
		t.Fatalf("HumanReason with no risk = %q", got)
	}
}

// Only the marked copy is the human's, so replacing it leaves an agent's reason with the same text in place.
func TestSetHumanRiskReplacesOnlyTheMarkedCopy(t *testing.T) {
	d := NewEmpty()
	d.Risk, d.HumanRiskReason = &Risk{Tier: RiskHigh, Reasons: []string{"mine", "agent", "mine"}}, "mine"
	if err := SetHumanRisk(d, RiskHigh, "new", "fix"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(d.Risk.Reasons, []string{"new", "agent", "mine"}) {
		t.Fatalf("reasons %#v", d.Risk.Reasons)
	}
}

// A mark that named no reason before the call is stale, so a summary that brings that text in does not credit the
// human with it.
func TestSetContextDoesNotReviveAStaleMark(t *testing.T) {
	d := NewEmpty()
	d.Risk, d.HumanRiskReason = &Risk{Tier: RiskHigh, Reasons: []string{"agent"}}, "x"
	if err := SetContext(d, Context{Risk: &Risk{Tier: RiskHigh, Reasons: []string{"x", "agent"}}}, ByAgent); err != nil {
		t.Fatal(err)
	}
	if d.HumanRiskReason != "" {
		t.Fatalf("mark %q", d.HumanRiskReason)
	}
}

func TestSetHumanRiskKeepingTheReasonKeepsTheAgentsCopy(t *testing.T) {
	d := NewEmpty()
	d.Risk, d.HumanRiskReason = &Risk{Tier: RiskHigh, Reasons: []string{"mine", "agent", "mine"}}, "mine"
	if err := SetHumanRisk(d, RiskLow, "mine", "fix"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(d.Risk.Reasons, []string{"mine", "agent", "mine"}) {
		t.Fatalf("reasons %#v", d.Risk.Reasons)
	}
}

// An agent's echo can put the human's reason after its own; saving the same tier and reason must not move it back.
func TestSetHumanRiskUnchangedIsNoChangeWhateverTheOrder(t *testing.T) {
	d := NewEmpty()
	d.Risk, d.HumanRiskReason = &Risk{Tier: RiskHigh, Reasons: []string{"agent", "mine"}}, "mine"
	if err := SetHumanRisk(d, RiskHigh, "mine", "fix"); err != ErrNoChange {
		t.Fatalf("err %v, reasons %#v", err, d.Risk.Reasons)
	}
}

// A draft edited by hand can hold a reason the checks refuse; an unchanged save still says so rather than closing.
func TestSetHumanRiskUnchangedStillChecksTheStoredRisk(t *testing.T) {
	d := NewEmpty()
	d.Risk = &Risk{Tier: RiskHigh, Reasons: []string{"see f-001"}}
	if r := refusaltest.Want(t, SetHumanRisk(d, RiskHigh, "", "fix"), refusal.Markdown); !strings.Contains(r.Message, "f-001") {
		t.Fatalf("message %q", r.Message)
	}
}

// The agent's reasons explain the agent's tier, so a human who changes the tier MUST say why; their reason goes first.
func TestSetHumanRiskRequiresAReasonForANewTier(t *testing.T) {
	for _, tier := range []string{RiskMedium, RiskLow} {
		for name, risk := range map[string]*Risk{"changed": {Tier: RiskHigh, Reasons: []string{"agent"}}, "added": nil} {
			t.Run(tier+" "+name, func(t *testing.T) {
				d := NewEmpty()
				d.Risk = risk
				r := refusaltest.Want(t, SetHumanRisk(d, tier, "  ", "fix"), refusal.Input)
				if !strings.Contains(r.Message, "reason") || d.Risk != risk {
					t.Fatalf("message %q risk %#v", r.Message, d.Risk)
				}
			})
		}
	}
}

func TestSetHumanRiskKeepingTheTierNeedsNoReason(t *testing.T) {
	d := NewEmpty()
	d.Risk, d.HumanRiskReason = &Risk{Tier: RiskHigh, Reasons: []string{"mine", "agent"}}, "mine"
	if err := SetHumanRisk(d, RiskHigh, "", "fix"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(d.Risk.Reasons, []string{"agent"}) || d.HumanRiskReason != "" {
		t.Fatalf("reasons %#v mark %q", d.Risk.Reasons, d.HumanRiskReason)
	}
}

// With ten agent reasons, a new tier cannot leave the human's reason empty, so the fix names only dropping one.
func TestSetHumanRiskAtTheLimitPointsAtDroppingAReason(t *testing.T) {
	ten := make([]string, 10)
	for i := range ten {
		ten[i] = "agent reason " + string(rune('a'+i))
	}
	d := NewEmpty()
	d.Risk = &Risk{Tier: RiskHigh, Reasons: ten}
	r := refusaltest.Want(t, SetHumanRisk(d, RiskMedium, "mine", "loupe summary --run o/r#1 --by human --from -"), refusal.Input)
	if strings.Contains(r.Fix, "empty") || !strings.Contains(r.Fix, "loupe summary --run o/r#1 --by human --from -") {
		t.Fatalf("fix %q", r.Fix)
	}
}

// low replaced not-high, so a draft from before schema 12 reads a stored not-high as low, and its next write keeps low.
func TestLoadReadsAnOlderNotHighAsLow(t *testing.T) {
	dir := t.TempDir()
	old := `{"schema":11,"version":3,"summary":"","findings":[],"decisions":{},"notes":[],"replies":[],` +
		`"risk":{"tier":"not-high","reasons":["Only docs"]},"humanRiskReason":"Only docs"}`
	if err := os.WriteFile(filepath.Join(dir, "draft.json"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if want := (&Risk{Tier: RiskLow, Reasons: []string{"Only docs"}}); !reflect.DeepEqual(d.Risk, want) || HumanReason(d) != "Only docs" {
		t.Fatalf("risk %#v mark %q", d.Risk, d.HumanRiskReason)
	}
	// loupe show --json reports the schema beside the tier, and low is a schema 12 tier.
	if d.Schema != SchemaVersion {
		t.Fatalf("schema %d after reading not-high as low, want %d", d.Schema, SchemaVersion)
	}
	if _, err := Mutate(dir, "summary", nil, noEnv, func(d *Draft) error { d.Summary = "s"; return nil }); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "draft.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"tier": "low"`) || !strings.Contains(string(data), fmt.Sprintf(`"schema": %d`, SchemaVersion)) {
		t.Fatalf("the next write did not keep low at schema %d: %s", SchemaVersion, data)
	}
}
