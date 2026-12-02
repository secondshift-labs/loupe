package draft

import (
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
	if err := SetContext(d, Context{SetLenses: true, Lenses: []string{"b"}, SetRisk: true, Risk: &Risk{Tier: RiskNotHigh}}, ByHuman); err != nil ||
		!reflect.DeepEqual(d.Lenses, []string{"b"}) || d.Risk.Tier != RiskNotHigh {
		t.Fatalf("replacing both: err %v lenses %#v risk %#v", err, d.Lenses, d.Risk)
	}
	r := refusaltest.Want(t, SetContext(d, Context{SetRisk: true, Risk: &Risk{Tier: "medium"}}, ByHuman), refusal.Input)
	if d.Risk.Tier != RiskNotHigh || !strings.Contains(r.Message, "risk.tier") {
		t.Fatalf("a bad human risk: message %q risk %#v", r.Message, d.Risk)
	}
}

func TestSetContextStoresEmptyReasonsAsAbsent(t *testing.T) {
	d := NewEmpty()
	if err := SetContext(d, Context{Risk: &Risk{Tier: RiskNotHigh, Reasons: []string{}}}, ByAgent); err != nil {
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
		{"tier", Risk{Tier: "medium"}, refusal.Input, `risk.tier "medium"`},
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
