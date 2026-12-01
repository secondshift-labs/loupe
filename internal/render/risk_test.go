package render

import (
	"strings"
	"testing"
)

func TestContextBlockWithReasonsIsADisclosureBeforeTheFooter(t *testing.T) {
	in := exampleInput()
	in.Lenses = []string{"security", "correctness"}
	in.Risk = &Risk{Tier: "high", Reasons: []string{"Changes how code is deployed", "Touches `auth`"}}
	body := Body(in)
	want := "\n\n---\n\n<details>\n<summary>Risk: <b>high</b> · lenses: security · correctness</summary>\n\n" +
		"- Changes how code is deployed\n- Touches `auth`\n\n</details>\n\n---\n\nreviewed "
	if !strings.Contains(body, want) {
		t.Fatalf("context block wrong\n%s", body)
	}
	if !strings.Contains(body, " risk=high -->") {
		t.Fatalf("loupe-meta has no risk key\n%s", body)
	}
}

func TestContextBlockWithoutReasonsIsOneLine(t *testing.T) {
	in := exampleInput()
	in.Lenses = []string{"security"}
	in.Risk = &Risk{Tier: "not-high"}
	if body := Body(in); !strings.Contains(body, "\n\n---\n\nRisk: **not-high** · lenses: security\n\n---\n\nreviewed ") {
		t.Fatalf("one-line block wrong\n%s", body)
	}
	in.Risk = nil
	body := Body(in)
	if !strings.Contains(body, "\n\n---\n\nLenses: security\n\n---\n\nreviewed ") || strings.Contains(body, "risk=") {
		t.Fatalf("lenses-only block wrong\n%s", body)
	}
	in.Lenses, in.Risk = nil, &Risk{Tier: "unknown"}
	if body := Body(in); !strings.Contains(body, "\n\n---\n\nRisk: **unknown**\n\n---\n\nreviewed ") {
		t.Fatalf("risk-only block wrong\n%s", body)
	}
}

func TestNoContextRendersNoBlock(t *testing.T) {
	if body := Body(exampleInput()); strings.Contains(body, "Risk:") || strings.Contains(body, "Lenses:") || strings.Contains(body, "risk=") {
		t.Fatalf("a review without context rendered one\n%s", body)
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

// A sticky round keeps its context block when a later round collapses it, read either way.
func TestCollapsedRoundKeepsItsContextBlock(t *testing.T) {
	in := stickyInput(1, "aaaaaaa111", general("f-001", "issue", true))
	in.Sticky = &StickyInput{Rounds: 1}
	in.Lenses, in.Risk = []string{"security"}, &Risk{Tier: "high", Reasons: []string{"Deploys."}}
	first := Body(in)
	for name, read := range readers(t) {
		t.Run(name, func(t *testing.T) {
			earlier, rounds, err := read(first)
			if err != nil {
				t.Fatal(err)
			}
			if len(earlier) != 1 || earlier[0].Edited {
				t.Fatalf("earlier %+v", earlier)
			}
			block := earlier[0].Block
			if !strings.Contains(block, "> <summary>Risk: <b>high</b> · lenses: security</summary>\n>\n> - Deploys.\n>\n> </details>") {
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
