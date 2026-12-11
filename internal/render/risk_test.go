package render

import (
	"strings"
	"testing"

	"github.com/secondshift-labs/loupe/internal/draft"
)

func gaugeFor(tier, word string) string {
	base := pillBase + "risk-" + tier
	return `<picture><source media="(prefers-color-scheme: dark)" srcset="` + base + `-dark.svg"><img src="` + base +
		`.svg" alt="` + word + `" height="21" align="absmiddle"></picture>`
}

func TestTheTopLineEndsWithTheGauge(t *testing.T) {
	in := exampleInput()
	in.Risk = &Risk{Tier: "low"}
	body := Body(in)
	first := strings.SplitN(body, "\n", 2)[0]
	if !strings.HasSuffix(first, "` "+gaugeFor("low", "low risk")) {
		t.Fatalf("top line %q", first)
	}
	in.Findings = nil
	if first := strings.SplitN(Body(in), "\n", 2)[0]; !strings.HasSuffix(first, " "+gaugeFor("low", "low risk")) {
		t.Fatalf("a review with no findings: top line %q", first)
	}
}

func TestContextBlockHoldsTheLensesAndReasons(t *testing.T) {
	in := exampleInput()
	in.Lenses = []string{"security", "correctness"}
	in.Risk = &Risk{Tier: "high", Reasons: []string{"Changes how code is deployed", "Touches `auth`"}}
	body := Body(in)
	want := "\n\n---\n\n<details>\n<summary>" + gaugeFor("high", "high risk") + " · 2 reasons · 2 lenses</summary>\n\n" +
		"**Lenses:** `security` `correctness`\n\n- Changes how code is deployed\n- Touches `auth`\n\n</details>\n\n---\n\nreviewed "
	if !strings.Contains(body, want) {
		t.Fatalf("context block wrong\n%s", body)
	}
	if !strings.Contains(body, " risk=high -->") {
		t.Fatalf("loupe-meta has no risk key\n%s", body)
	}
}

func TestContextBlockCountsOnlyWhatItHolds(t *testing.T) {
	in := exampleInput()
	in.Risk = &Risk{Tier: "unknown", Reasons: []string{"No rule matched."}}
	if body := Body(in); !strings.Contains(body, "<summary>"+gaugeFor("unknown", "risk unknown")+" · 1 reason</summary>\n\n- No rule matched.\n\n</details>") {
		t.Fatalf("reasons only wrong\n%s", body)
	}
	in.Risk, in.Lenses = &Risk{Tier: "high"}, []string{"security"}
	if body := Body(in); !strings.Contains(body, "<summary>"+gaugeFor("high", "high risk")+" · 1 lens</summary>\n\n**Lenses:** `security`\n\n</details>") {
		t.Fatalf("lenses only wrong\n%s", body)
	}
}

func TestContextBlockWithNothingInsideIsOneLine(t *testing.T) {
	in := exampleInput()
	in.Risk = &Risk{Tier: "high"}
	if body := Body(in); !strings.Contains(body, "\n\n---\n\n"+gaugeFor("high", "high risk")+"\n\n---\n\nreviewed ") {
		t.Fatalf("bare risk block wrong\n%s", body)
	}
	in.Risk, in.Lenses = nil, []string{"security"}
	body := Body(in)
	if !strings.Contains(body, "\n\n---\n\n**Lenses:** `security`\n\n---\n\nreviewed ") || strings.Contains(body, "risk") {
		t.Fatalf("lenses-only block wrong\n%s", body)
	}
}

func TestNoContextRendersNoBlock(t *testing.T) {
	if body := Body(exampleInput()); strings.Contains(body, "risk") || strings.Contains(body, "Lenses:") {
		t.Fatalf("a review without context rendered one\n%s", body)
	}
}

// The terminal shows the raw body before publishing, so a gauge there reads as its words, in the top line and in the
// block, and a gauge quoted in a fence stays as written.
func TestGaugesAsWords(t *testing.T) {
	g := gaugeFor("high", "high risk")
	in := "`⛔ 1 blocking` " + g + "\n\n<details>\n<summary>" + g + " · 1 reason</summary>\n\n```\n" + g + "\n```\n</details>"
	want := "`⛔ 1 blocking` [high risk]\n\n<details>\n<summary>[high risk] · 1 reason</summary>\n\n```\n" + g + "\n```\n</details>"
	if got := PillsAsWords(in); got != want {
		t.Fatalf("PillsAsWords:\n%s\nwant\n%s", got, want)
	}
}

func TestRiskKeySitsBeforeSticky(t *testing.T) {
	in := stickyInput(1, "aaaaaaa111", general("f-001", "issue", true))
	in.Sticky = &StickyInput{Rounds: 1}
	in.Risk = &Risk{Tier: "high"}
	if body := Body(in); !strings.Contains(body, " risk=high sticky=1 -->") {
		t.Fatalf("risk key out of place\n%s", body)
	}
}

// A sticky round keeps its context block when a later round collapses it. Only the anchored reader applies: the frozen
// reader of bodies without anchors MUST NOT gain a rule, and every loupe that writes a gauge also writes anchors.
func TestCollapsedRoundKeepsItsContextBlock(t *testing.T) {
	in := stickyInput(1, "aaaaaaa111", general("f-001", "issue", true))
	in.Sticky = &StickyInput{Rounds: 1}
	in.Lenses, in.Risk = []string{"security"}, &Risk{Tier: "high", Reasons: []string{"Deploys."}}
	first := Body(in)
	for name, read := range map[string]func(string) ([]Round, int, error){"anchored": ReadSticky} {
		t.Run(name, func(t *testing.T) {
			earlier, rounds, err := read(first)
			if err != nil {
				t.Fatal(err)
			}
			if len(earlier) != 1 || earlier[0].Edited {
				t.Fatalf("earlier %+v", earlier)
			}
			block := earlier[0].Block
			if !strings.Contains(block, "> <summary>"+gaugeFor("high", "high risk")+" · 1 reason · 1 lens</summary>\n>\n> **Lenses:** `security`\n>\n> - Deploys.\n>\n> </details>") {
				t.Fatalf("collapsed round lost its context block\n%s", block)
			}
			next := stickyInput(2, "bbbbbbb222", general("f-001", "question", false))
			next.Sticky = &StickyInput{Rounds: rounds + 1, Earlier: earlier}
			if _, _, err := ReadSticky(Body(next)); err != nil {
				t.Fatalf("the series no longer reads back: %v", err)
			}
		})
	}
}

// A three-tier reviewer's low and medium draw their own gauges, which read as their words in the terminal.
func TestLowAndMediumDrawTheirGauges(t *testing.T) {
	for tier, word := range map[string]string{"low": "low risk", "medium": "medium risk"} {
		in := exampleInput()
		in.Risk = &Risk{Tier: tier}
		first := strings.SplitN(Body(in), "\n", 2)[0]
		if !strings.HasSuffix(first, " "+gaugeFor(tier, word)) {
			t.Fatalf("%s: top line %q", tier, first)
		}
		if got := PillsAsWords(first); !strings.HasSuffix(got, " ["+word+"]") {
			t.Fatalf("%s: terminal top line %q", tier, got)
		}
		for _, name := range []string{"risk-" + tier + ".svg", "risk-" + tier + "-dark.svg"} {
			if _, ok := pinnedPills[name]; !ok {
				t.Errorf("no pinned gauge %s", name)
			}
		}
	}
}

// Publish accepts every tier the draft does, so each one has words and a gauge that exists on main.
func TestEveryTierHasWordsAndAGauge(t *testing.T) {
	for _, tier := range draft.RiskTiers {
		if riskWords[tier] == "" {
			t.Errorf("no words for %s", tier)
		}
		for _, name := range []string{"risk-" + tier + ".svg", "risk-" + tier + "-dark.svg"} {
			if _, ok := pinnedPills[name]; !ok {
				t.Errorf("no pinned gauge %s", name)
			}
		}
	}
}

// A sticky round published before low replaced not-high carries the not-high gauge, which the terminal still reads.
func TestAnEarlierNotHighGaugeReadsAsWords(t *testing.T) {
	g := gaugeFor("not-high", "risk not high")
	if got := PillsAsWords("> <summary>" + g + " · 1 reason</summary>"); got != "> <summary>[risk not high] · 1 reason</summary>" {
		t.Fatalf("got %q", got)
	}
}
