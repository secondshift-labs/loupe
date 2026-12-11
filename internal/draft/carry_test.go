package draft

import (
	"reflect"
	"testing"

	"github.com/secondshift-labs/loupe/internal/diff"
)

const carryOld = `diff --git a/a.go b/a.go
--- a/a.go
+++ b/a.go
@@ -10,4 +10,4 @@
 one
-two
+TWO
 three
 four
@@ -30,3 +30,4 @@
 five
+six
 seven
 eight
`

// The base gained three lines above a.go's first hunk, and the second hunk was amended.
const carryNew = `diff --git a/a.go b/a.go
--- a/a.go
+++ b/a.go
@@ -13,4 +13,4 @@
 one
-two
+TWO
 three
 four
@@ -33,3 +33,4 @@
 five
+SIX
 seven
 eight
`

func parseCarry(t *testing.T, s string) *diff.Diff {
	t.Helper()
	d, err := diff.Parse([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func locatedAt(id string, line, start int) Finding {
	f := finding(id, 1, true, ByAgent)
	f.General = false
	f.Location = &FindingLocation{Path: "a.go", Side: SideRight, Line: line, StartLine: start}
	return f
}

func accepted(ids ...string) map[string]Decision {
	out := map[string]Decision{}
	for _, id := range ids {
		out[id] = Decision{FindingID: id, Decision: DecisionAccepted, FindingRev: 1}
	}
	return out
}

func TestCarryMovesFindingsOnTheSameCode(t *testing.T) {
	d := &Draft{
		Version:   7,
		Findings:  []Finding{locatedAt("f-001", 11, 10), finding("f-002", 1, true, ByAgent)},
		Decisions: accepted("f-001", "f-002"),
		ChangedIn: map[string]int{"f-001": 7},
	}
	d.Risk, d.HumanRiskReason, d.Verdict = &Risk{}, "small", "approve"
	d.Assessments = []Assessment{{Ref: "e-1", Status: StatusAddressed, Finding: EarlierFinding{ID: "f-001", Title: "T"}}}
	got := Carry(d, parseCarry(t, carryOld), parseCarry(t, carryOld))
	if d.Risk == nil || d.HumanRiskReason != "small" || d.Verdict != "approve" || len(d.Assessments) != 1 {
		t.Errorf("an unchanged diff dropped risk %v %q, verdict %q or assessments %v", d.Risk, d.HumanRiskReason, d.Verdict, d.Assessments)
	}
	if d.Recheck != nil || len(got.Recheck) != 0 {
		t.Errorf("an unchanged diff flagged %v, carried %v; want no recheck", d.Recheck, got.Recheck)
	}
	// A ref an earlier carry flagged stays flagged, and reported, across a carry of the same diff.
	d.Recheck = []string{"e-1"}
	if again := Carry(d, parseCarry(t, carryOld), parseCarry(t, carryOld)); !reflect.DeepEqual(again.Recheck, []string{"e-1"}) ||
		!reflect.DeepEqual(d.Recheck, []string{"e-1"}) {
		t.Errorf("carried %v, draft %v; want e-1 still flagged", again.Recheck, d.Recheck)
	}
	if len(got.Moved) != 0 || len(got.Redecide) != 0 {
		t.Fatalf("an unchanged diff carried %+v; want nothing moved or to redecide", got)
	}
	if d.Version != 0 || d.ChangedIn != nil {
		t.Fatalf("version %d, changedIn %v; want 0 and nil", d.Version, d.ChangedIn)
	}
	if r := ReadinessOf(d); !reflect.DeepEqual(r.Accepted, []string{"f-001", "f-002"}) {
		t.Fatalf("accepted %v; want both kept", r.Accepted)
	}
}

func TestCarryAcrossARebase(t *testing.T) {
	withdrawn := locatedAt("f-005", 31, 0)
	withdrawn.Included = false
	d := &Draft{
		Findings: []Finding{
			locatedAt("f-001", 11, 10),
			locatedAt("f-002", 33, 0),
			locatedAt("f-003", 32, 0),
			locatedAt("f-004", 31, 0),
			withdrawn,
			finding("f-006", 1, true, ByAgent),
			finding("f-007", 1, true, ByAgent),
			locatedAt("f-008", 30, 0),
			locatedAt("f-009", 33, 0),
		},
		Decisions: accepted("f-001", "f-002", "f-004", "f-006"),
	}
	for _, id := range []string{"f-003", "f-009"} {
		d.Decisions[id] = Decision{FindingID: id, Decision: DecisionExcluded, FindingRev: 1}
	}

	d.Verdict = "approve"
	d.Risk, d.HumanRiskReason = &Risk{}, "small"
	d.Assessments = []Assessment{
		{Ref: "e-1", Status: StatusAddressed, Finding: EarlierFinding{ID: "f-001", Title: "T"}},
		{Ref: "e-2", Status: StatusOpen, Finding: EarlierFinding{ID: "f-002", Title: "T"}},
	}
	d.AssessedAgainst = &AssessedAgainst{From: "github", Round: 1}
	got := Carry(d, parseCarry(t, carryOld), parseCarry(t, carryNew))
	if got.Same || d.Verdict != "" || d.Risk != nil || d.HumanRiskReason != "" {
		t.Errorf("same %v, verdict %q, risk %v %q; want a changed diff to clear the verdict and risk", got.Same, d.Verdict, d.Risk, d.HumanRiskReason)
	}
	// Assessments stay, flagged, since a rewrite can drop the fix an addressed one relied on.
	if len(d.Assessments) != 2 || d.AssessedAgainst == nil || !reflect.DeepEqual(d.Recheck, []string{"e-1", "e-2"}) ||
		!reflect.DeepEqual(got.Recheck, []string{"e-1", "e-2"}) {
		t.Errorf("assessments %v against %v, recheck %v, carried %v; want both kept and flagged", d.Assessments, d.AssessedAgainst, d.Recheck, got.Recheck)
	}

	if want := []string{"f-001"}; !reflect.DeepEqual(got.Moved, want) {
		t.Errorf("moved %v; want %v", got.Moved, want)
	}
	if loc := d.Findings[0].Location; loc.Line != 14 || loc.StartLine != 13 || d.Findings[0].Rev != 1 {
		t.Errorf("f-001 at %d-%d rev %d; want 13-14 at rev 1", loc.StartLine, loc.Line, d.Findings[0].Rev)
	}
	if loc := d.Findings[1].Location; loc.Line != 33 {
		t.Errorf("changed f-002 moved to %d; want it left at 33", loc.Line)
	}
	for _, i := range []int{2, 3, 4, 7} {
		if f := d.Findings[i]; f.Location != nil || !f.General || f.Rev != 2 {
			t.Errorf("gone %s has location %v, general %v, rev %d; want a general finding at rev 2", f.ID, f.Location, f.General, f.Rev)
		}
	}
	was := func(line int) *Location { return &Location{Path: "a.go", Side: SideRight, Line: line} }
	want := []Redecide{
		{ID: "f-002", Why: WhyChanged, Was: was(33)}, {ID: "f-003", Why: WhyGone, Was: was(32)}, {ID: "f-004", Why: WhyGone, Was: was(31)},
		{ID: "f-006", Why: WhyDiffChanged}, {ID: "f-008", Why: WhyGone, Was: was(30)},
	}
	if !reflect.DeepEqual(got.Redecide, want) {
		t.Errorf("redecide %+v; want %+v", got.Redecide, want)
	}
	dispositions := Dispositions(d)
	wantDispositions := map[string]string{
		"f-001": DispositionAccepted,
		"f-002": DispositionPending,
		"f-003": DispositionPending,
		"f-004": DispositionPending,
		"f-005": DispositionWithdrawn,
		"f-006": DispositionPending,
		"f-007": DispositionPending,
		"f-008": DispositionPending,
		"f-009": DispositionExcluded,
	}
	if !reflect.DeepEqual(dispositions, wantDispositions) {
		t.Errorf("dispositions %v; want %v", dispositions, wantDispositions)
	}
}
