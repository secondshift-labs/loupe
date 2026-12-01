package render

import (
	"strings"
	"testing"
)

func TestMetaBlockEndsWithTheLenses(t *testing.T) {
	in := exampleInput()
	f := Finding{ID: "f-001", Title: "T", Body: "B.", General: true, Label: "issue", Verified: "plausible", Lenses: []string{"security", "correctness"}}
	in.Findings = []Finding{f}
	if body := Body(in); !strings.Contains(body, "\n\n> **Verified:** plausible\\\n> **Lenses:** `security` `correctness`\n\nB.") {
		t.Fatalf("lens line wrong\n%s", body)
	}
	f.Verified = ""
	in.Findings = []Finding{f}
	if body := Body(in); !strings.Contains(body, "\n\n> **Lenses:** `security` `correctness`\n\nB.") {
		t.Fatalf("lens line alone wrong\n%s", body)
	}
}

func TestInlineCommentNamesTheLenses(t *testing.T) {
	in := exampleInput()
	in.Inline = "all"
	in.Findings = []Finding{{ID: "f-001", Title: "T", Body: "B.", Label: "issue", Location: &Location{Path: "a.go", Side: "RIGHT", Line: 3},
		Lenses: []string{"performance"}}}
	comments := Comments(in)
	if len(comments) != 1 || !strings.Contains(comments[0].Body, "\n\n> **Lenses:** `performance`\n\nB.") {
		t.Fatalf("comments %#v", comments)
	}
}

func TestNoLensesRendersNoLine(t *testing.T) {
	in := exampleInput()
	in.Findings = []Finding{{ID: "f-001", Title: "T", Body: "B.", General: true, Label: "issue"}}
	if body := Body(in); strings.Contains(body, "Lenses") {
		t.Fatalf("a finding without lenses rendered a lens line\n%s", body)
	}
}
