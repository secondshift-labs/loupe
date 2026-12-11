package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/secondshift-labs/loupe/internal/github"
)

// Round 1 of the live case in specs/031-open-findings: two findings a later commit fixes.
const bareExceptAndSleep = `[
  {"title": "Bare except", "body": "Catches everything.", "location": {"path": "src/app.go", "line": 3}, "label": "issue", "blocking": true},
  {"title": "Sleep after the last attempt", "body": "Wastes a delay.", "general": true, "label": "suggestion"}
]`

func generalFinding(title string) string {
	return fmt.Sprintf(`[{"title": %q, "body": "Evidence.", "general": true, "label": "issue"}]`, title)
}

// ciRound captures, from a fresh data root when fresh is set, runs between on the new run, then files findings and
// publishes unattended into the sticky review. It returns the run and the head it captured.
func (h *harness) ciRound(fresh bool, findings string, between func(run string)) (run, head string) {
	h.t.Helper()
	if fresh {
		h.Home = filepath.Join(h.t.TempDir(), "home")
	}
	env := h.capture("--source", "ci-review")
	run = fmt.Sprint(env["run"])
	head = fmt.Sprint(env["target"].(map[string]any)["headSha"])
	if between != nil {
		between(run)
	}
	h.mustOK("add", "--run", run, "--from", h.WriteFile("findings.json", findings))
	h.mustOK("summary", "--run", run, "--body", "A look.", "--expect-findings", fmt.Sprint(strings.Count(findings, `"title"`)))
	h.IsTerminal = false
	h.mustOK("publish", run, "--unattended", "--sticky")
	return run, head
}

type earlierRow struct{ ref, title, round, commit string }

func earlierRows(t *testing.T, shown map[string]any) []earlierRow {
	t.Helper()
	list, ok := shown["earlier"].([]any)
	if !ok {
		t.Fatalf("show --previous has no earlier list: %v", shown)
	}
	rows := []earlierRow{}
	for _, e := range list {
		m := e.(map[string]any)
		in := m["filedIn"].(map[string]any)
		rows = append(rows, earlierRow{fmt.Sprint(m["ref"]), fmt.Sprint(m["title"]), fmt.Sprint(in["round"]), fmt.Sprint(in["commit"])})
	}
	return rows
}

// A finding round 2 carried as open reaches round 3 with the round that filed it, and leaves once round 3 marks it
// addressed: read back from GitHub by rounds that each start from an empty data root, and from receipts in one root.
func TestOpenFindingsCarryAcrossThreeRounds(t *testing.T) {
	t.Parallel()
	for name, fresh := range map[string]bool{"from GitHub": true, "from receipts": false} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.UseInstallationToken()
			h.GH.SetViewer("github-actions[bot]")
			if !fresh {
				h.Home = filepath.Join(t.TempDir(), "home")
			}

			_, head1 := h.ciRound(fresh, bareExceptAndSleep, nil)

			h.pushHead("src/round2.go")
			_, head2 := h.ciRound(fresh, generalFinding("Cache race"), func(run string) {
				want := []earlierRow{{"e-1", "Bare except", "1", head1}, {"e-2", "Sleep after the last attempt", "1", head1}}
				if got := earlierRows(t, h.mustOK("show", "--previous", "--run", run)); !reflect.DeepEqual(got, want) {
					t.Fatalf("round 2 earlier %v\nwant %v", got, want)
				}
				res := h.mustOK("assess", "e-1", "e-2", "--status", "open", "--run", run)
				if fmt.Sprintf("%v %v %v %v", res["open"], res["addressed"], res["unassessed"], res["earlier"]) != "2 0 0 2" {
					t.Fatalf("assess result %v", res)
				}
			})

			h.pushHead("src/round3.go")
			h.ciRound(fresh, generalFinding("Unbounded retries"), func(run string) {
				shown := h.mustOK("show", "--previous", "--run", run)
				if findings := shown["findings"].([]any); len(findings) != 1 || findings[0].(map[string]any)["title"] != "Cache race" {
					t.Fatalf("round 3 findings %v, want only round 2's", findings)
				}
				want := []earlierRow{
					{"e-1", "Bare except", "1", head1},
					{"e-2", "Sleep after the last attempt", "1", head1},
					{"e-3", "Cache race", "2", head2},
				}
				if got := earlierRows(t, shown); !reflect.DeepEqual(got, want) {
					t.Fatalf("round 3 earlier %v\nwant %v", got, want)
				}
				stdout, _, _ := h.Run("show", "--previous", "--run", run)
				if !strings.Contains(stdout, "Still open from earlier rounds") || !strings.Contains(stdout, "filed at "+head1[:7]) || strings.Count(stdout, "Cache race") != 1 {
					t.Fatalf("human show --previous does not list the carried findings once:\n%s", stdout)
				}
				h.mustOK("assess", "--run", run, "--from", h.WriteFile("assess.json",
					`{"assessments": [{"ref": "e-1", "status": "addressed"}, {"ref": "e-2", "status": "addressed"}, {"ref": "e-3", "status": "open"}]}`))
			})

			h.pushHead("src/round4.go")
			if fresh {
				h.Home = filepath.Join(t.TempDir(), "home")
			}
			run := fmt.Sprint(h.capture("--source", "ci-review")["run"])
			got := earlierRows(t, h.mustOK("show", "--previous", "--run", run))
			if len(got) != 2 || got[0].title != "Cache race" || got[0].round != "2" || got[1].title != "Unbounded retries" {
				t.Fatalf("round 4 earlier %v, want Cache race from round 2, then round 3's finding", got)
			}
		})
	}
}

func TestAssessRefusesWithoutAPreviousRound(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	run := fmt.Sprint(h.capture()["run"])
	h.mustRefuse("not-found", "assess", "e-1", "--status", "open", "--run", run)
}

func TestAssessRefusals(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.UseInstallationToken()
	h.GH.SetViewer("github-actions[bot]")
	h.ciRound(true, bareExceptAndSleep, nil)
	h.pushHead("src/round2.go")
	run := fmt.Sprint(h.capture("--source", "ci-review")["run"])
	h.mustRefuse("not-found", "assess", "e-3", "--status", "open", "--run", run)
	for _, args := range [][]string{{"e-1", "--status", "fixed"}, {"--status", "open"}} {
		env, exit := h.RunJSON(append([]string{"assess", "--run", run}, args...)...)
		if errObj, _ := env["error"].(map[string]any); exit != 2 || errObj["code"] != "usage" {
			t.Fatalf("assess %v: exit %d envelope %v, want a usage error", args, exit, env)
		}
	}
	h.mustRefuse("input", "assess", "--run", run, "--from", h.WriteFile("bad.json", `{"assessments": [{"ref": "e-1", "status": "fixed"}]}`))
	shown := h.mustOK("show", "--run", run)
	if _, ok := shown["assessments"]; ok || fmt.Sprint(shown["version"]) != "0" {
		t.Fatalf("a refused assess changed the draft: %v", shown)
	}
}

// The draft is what show returns, so an assessment recorded a moment ago is readable the same way.
func TestShowCarriesTheDraftsAssessments(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.UseInstallationToken()
	h.GH.SetViewer("github-actions[bot]")
	h.ciRound(true, bareExceptAndSleep, nil)
	h.pushHead("src/round2.go")
	run := fmt.Sprint(h.capture("--source", "ci-review")["run"])
	h.mustOK("assess", "e-1", "--status", "open", "--run", run)
	shown := h.mustOK("show", "--run", run)
	rows, _ := shown["assessments"].([]any)
	if len(rows) != 1 {
		t.Fatalf("show after assess: assessments %v, want one", shown["assessments"])
	}
	row, _ := rows[0].(map[string]any)
	finding, _ := row["finding"].(map[string]any)
	if row["ref"] != "e-1" || row["status"] != "open" || finding["title"] == nil {
		t.Fatalf("show after assess: assessment %v, want e-1 open with its finding", row)
	}
	previous := h.mustOK("show", "--previous", "--run", run)
	against, _ := shown["assessedAgainst"].(map[string]any)
	if against["from"] != previous["from"] || fmt.Sprint(against["round"]) != fmt.Sprint(previous["round"]) ||
		against["reviewUrl"] != previous["reviewUrl"] || against["publicationId"] == nil {
		t.Fatalf("show after assess: assessedAgainst %v, want the round show --previous names", shown["assessedAgainst"])
	}
	if unassessed := h.mustOK("show", "--run", roundRef(1)); unassessed["assessedAgainst"] != nil {
		t.Fatalf("show before any assess carries assessedAgainst: %v", unassessed["assessedAgainst"])
	}
}

// An attended round publishes its assessments under the human's name, so the confirmation names them, the receipt keeps
// them, and the next local round carries the open one from that receipt.
func TestAttendedRoundCarriesItsAssessmentsThroughItsReceipt(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.captureRound(1)
	h.publishRound(1)
	h.pushHead("src/round2.go")
	h.captureRound(2)
	ref := roundRef(2)
	h.mustOK("assess", "e-1", "--status", "open", "--run", ref)
	h.mustOK("add", "--run", ref, "--from", h.WriteFile("finding.json", generalFinding("Cache race")))
	h.decide(ref, "a f-001")
	s := h.Start("publish", ref, "--action", "comment")
	s.WaitFor("new line", "a copy of the 1 finding above, plus 1 earlier finding still open")
	confirm(s, "", "y")
	if _, stderr, exit := s.Wait(); exit != 0 {
		t.Fatalf("publish exit %d stderr %q", exit, stderr)
	}
	var receipt struct {
		Envelope struct {
			Assessments []map[string]any `json:"assessments"`
		} `json:"envelope"`
	}
	decodeNumbers(t, readFile(t, filepath.Join(h.RunDir(2), "receipt.json")), &receipt)
	if len(receipt.Envelope.Assessments) != 1 || receipt.Envelope.Assessments[0]["status"] != "open" {
		t.Fatalf("receipt assessments %v", receipt.Envelope.Assessments)
	}

	h.pushHead("src/round3.go")
	h.captureRound(3)
	got := earlierRows(t, h.mustOK("show", "--previous", "--run", roundRef(3)))
	if len(got) != 2 || got[0].title != "Changed line" || got[0].round != "1" || got[1].title != "Cache race" || got[1].round != "2" {
		t.Fatalf("round 3 earlier %v, want round 1's carried finding, then round 2's", got)
	}
}

// A pipeline that never runs assess drops every earlier finding, so an unattended publish says so on stderr and
// nowhere else.
func TestUnattendedPublishWarnsOfUnassessedEarlierFindings(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.UseInstallationToken()
	h.GH.SetViewer("github-actions[bot]")
	h.Env["NO_COLOR"] = "1"
	h.ciRound(true, bareExceptAndSleep, nil)
	h.pushHead("src/round2.go")
	run := fmt.Sprint(h.capture("--source", "ci-review")["run"])
	h.mustOK("assess", "e-1", "--status", "open", "--run", run)
	h.mustOK("add", "--run", run, "--from", h.WriteFile("findings.json", generalFinding("Cache race")))
	h.mustOK("summary", "--run", run, "--body", "A look.", "--expect-findings", "1")
	stdout, stderr, exit := h.Run("publish", run, "--unattended", "--sticky", "--json")
	if exit != 0 {
		t.Fatalf("publish exit %d stderr %q", exit, stderr)
	}
	want := "warning: 1 earlier finding was not assessed and will not carry forward. Run loupe assess before loupe publish.\n"
	if !strings.Contains(stderr, want) {
		t.Fatalf("stderr %q lacks %q", stderr, want)
	}
	if strings.Contains(stdout, "warning:") {
		t.Fatalf("the warning reached stdout: %s", stdout)
	}
}

func TestUnattendedPublishIsSilentWhenEveryEarlierFindingIsAssessed(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.UseInstallationToken()
	h.GH.SetViewer("github-actions[bot]")
	h.Env["NO_COLOR"] = "1"
	h.ciRound(true, bareExceptAndSleep, nil)
	h.pushHead("src/round2.go")
	run := fmt.Sprint(h.capture("--source", "ci-review")["run"])
	h.mustOK("assess", "e-1", "--status", "open", "--run", run)
	h.mustOK("assess", "e-2", "--status", "addressed", "--run", run)
	h.mustOK("add", "--run", run, "--from", h.WriteFile("findings.json", generalFinding("Cache race")))
	h.mustOK("summary", "--run", run, "--body", "A look.", "--expect-findings", "1")
	_, stderr, exit := h.Run("publish", run, "--unattended", "--sticky")
	if exit != 0 {
		t.Fatalf("publish exit %d stderr %q", exit, stderr)
	}
	if strings.Contains(stderr, "warning:") {
		t.Fatalf("stderr warns with every earlier finding assessed: %q", stderr)
	}
}

// asHuman hands the pull request back to the person the harness starts as, on the same data root.
func (h *harness) asHuman() {
	h.GH.AllowUser()
	h.GH.SetViewer("reviewer")
	h.client, h.GitHubErr = h.GH.Client(h.t), nil
}

// A pipeline and a person sharing one data root never read each other's receipts, so the person's earlier list and
// what assess copies into their record hold only findings that person accepted.
func TestAttendedRoundSkipsAnUnattendedReceipt(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.UseInstallationToken()
	h.GH.SetViewer("github-actions[bot]")
	h.ciRound(false, bareExceptAndSleep, nil)

	h.asHuman()
	h.pushHead("src/round2.go")
	if p := previousOf(t, h.captureRound(2)); p["from"] == "receipt" {
		t.Fatalf("capture read the pipeline's receipt: %v", p)
	}
	e := h.mustRefuse("not-found", "show", "--previous", "--run", roundRef(2))
	if msg := fmt.Sprint(e["message"]); !strings.Contains(msg, "round 1's receipt was published by github-actions[bot]") {
		t.Fatalf("refusal %q does not name whose receipt was skipped", msg)
	}
	h.mustRefuse("not-found", "assess", "e-1", "--status", "open", "--run", roundRef(2))

	h.mustOK("add", "--run", roundRef(2), "--from", h.WriteFile("finding.json", generalFinding("Cache race")))
	h.decide(roundRef(2), "a f-001")
	s := h.Start("publish", roundRef(2), "--action", "comment")
	// The marker closes the body, so the whole review is on screen when it shows.
	if shown := s.WaitFor("new line", "loupe-meta"); strings.Contains(shown, "earlier finding") {
		t.Fatalf("the confirmation carries earlier findings:\n%s", shown)
	}
	confirm(s, "", "y")
	if _, stderr, exit := s.Wait(); exit != 0 {
		t.Fatalf("publish exit %d stderr %q", exit, stderr)
	}
	if _, findings := receiptFindings(t, h.RunDir(2)); len(findings) != 1 {
		t.Fatalf("receipt findings %v, want only Cache race", findings)
	}
	if strings.Contains(string(readFile(t, filepath.Join(h.RunDir(2), "receipt.json"))), "Bare except") {
		t.Fatal("the attended receipt holds a copy of the pipeline's finding")
	}
}

// A pipeline round between two of a person's rounds is skipped, and the person's own older receipt still counts.
func TestAttendedRoundReadsItsOwnOlderReceiptPastAPipelineRound(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.captureRound(1)
	h.publishRound(1)

	h.UseInstallationToken()
	h.GH.SetViewer("github-actions[bot]")
	h.pushHead("src/round2.go")
	h.ciRound(false, bareExceptAndSleep, func(run string) {
		if run != roundRef(2) {
			t.Fatalf("pipeline captured %s, want %s", run, roundRef(2))
		}
		h.mustRefuse("not-found", "show", "--previous", "--run", run)
	})

	h.asHuman()
	h.pushHead("src/round3.go")
	if p := previousOf(t, h.captureRound(3)); p["from"] != "receipt" || fmt.Sprint(p["round"]) != "1" {
		t.Fatalf("capture previous %v, want round 1's receipt", p)
	}
	shown := h.mustOK("show", "--previous", "--run", roundRef(3))
	if shown["from"] != "receipt" || fmt.Sprint(shown["round"]) != "1" {
		t.Fatalf("show --previous %v, want round 1's receipt", shown)
	}
	got := earlierRows(t, shown)
	if len(got) != 1 || got[0].title != "Changed line" {
		t.Fatalf("round 3 earlier %v, want only round 1's finding", got)
	}
	h.mustOK("assess", "e-1", "--status", "open", "--run", roundRef(3))
}

// Round 3 assesses round 1 while round 2 is still unpublished. Once round 2 publishes, round 3's assessments name refs
// in the wrong list, so publish refuses until round 3 assesses again, and that assess drops the stale ones.
func TestPublishRefusesAssessmentsFromAMovedPreviousRound(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.UseInstallationToken()
	h.GH.SetViewer("github-actions[bot]")
	h.ciRound(false, bareExceptAndSleep, nil)

	head2 := h.pushHead("src/round2.go")
	round2 := fmt.Sprint(h.capture("--source", "ci-review")["run"])
	head3 := h.pushHead("src/round3.go")
	round3 := fmt.Sprint(h.capture("--source", "ci-review")["run"])
	qualifier := owner + ":" + repo + ":"
	h.GH.SetComparison(owner, repo, qualifier+head2, qualifier+head3, github.Comparison{Status: "ahead", AheadBy: 1,
		Commits: []github.Commit{{SHA: head3, Message: "round 3"}}, Files: []github.ComparedFile{{Filename: "src/round3.go"}}})
	h.GH.SetCommits(owner, repo, number, github.Commit{SHA: head2, Message: "round 2"}, github.Commit{SHA: head3, Message: "round 3"})
	if res := h.mustOK("assess", "e-1", "e-2", "--status", "open", "--run", round3); fmt.Sprint(res["dropped"]) != "0" {
		t.Fatalf("first assess result %v, want dropped 0", res)
	}

	h.mustOK("add", "--run", round2, "--from", h.WriteFile("findings.json", generalFinding("Cache race")))
	h.mustOK("summary", "--run", round2, "--body", "A look.", "--expect-findings", "1")
	h.mustOK("publish", round2, "--unattended", "--sticky")
	url2, _ := receiptFindings(t, h.RunDir(2))

	h.mustOK("add", "--run", round3, "--from", h.WriteFile("findings.json", generalFinding("Unbounded retries")))
	h.mustOK("summary", "--run", round3, "--body", "A look.", "--expect-findings", "1")
	lists := h.reviewLists()
	e := h.mustRefuse("previous-moved", "publish", round3, "--unattended", "--sticky")
	if want := fmt.Sprintf("the previous round is now round 2 (%s), not the round loupe assess read", url2); e["message"] != want {
		t.Fatalf("message %q\nwant %q", e["message"], want)
	}
	if want := fmt.Sprintf("run loupe show --previous --run %s --json, then loupe assess --run %s again", round3, round3); e["fix"] != want {
		t.Fatalf("fix %q\nwant %q", e["fix"], want)
	}
	if h.reviewLists() != lists {
		t.Fatal("the refused publish reached GitHub")
	}

	// The review window runs the same check before its confirmation. Only a person's token publishes from it.
	h.GH.AllowUser()
	h.GH.SetViewer("reviewer")
	h.UseToken("gho_user-token")
	s := h.Start("review", round3)
	s.WaitFor("q quit")
	s.Press("enter", "a")
	s.WaitFor("f-001 accepted")
	s.Press("p")
	s.WaitFor("> comment")
	s.Press("enter")
	s.WaitFor("> none")
	s.Press("enter")
	s.WaitFor("the previous round is now round 2")
	s.Press("q")
	if _, stderr, exit := s.Wait(); exit != 0 {
		t.Fatalf("review exit %d stderr %q", exit, stderr)
	}
	if h.reviewLists() != lists {
		t.Fatal("the window's refused publish reached GitHub")
	}
	h.UseInstallationToken()
	h.GH.SetViewer("github-actions[bot]")

	res := h.mustOK("assess", "e-1", "--status", "open", "--run", round3)
	if fmt.Sprintf("%v %v %v %v", res["dropped"], res["open"], res["unassessed"], res["earlier"]) != "2 1 0 1" {
		t.Fatalf("reassess result %v, want 2 dropped, then 1 open of 1", res)
	}
	h.mustOK("publish", round3, "--unattended", "--sticky")

	h.pushHead("src/round4.go")
	run := fmt.Sprint(h.capture("--source", "ci-review")["run"])
	got := earlierRows(t, h.mustOK("show", "--previous", "--run", run))
	if len(got) != 2 || got[0].title != "Cache race" || got[0].round != "2" || got[1].title != "Unbounded retries" {
		t.Fatalf("round 4 earlier %v, want round 2's Cache race carried, then round 3's finding", got)
	}
}

// A summary-only round 2 leaves an empty earlier list, so no ref can be assessed again. An explicit empty batch is how
// round 3 clears what it read from round 1.
func TestEmptyAssessClearsAssessmentsFromAMovedPreviousRound(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.UseInstallationToken()
	h.GH.SetViewer("github-actions[bot]")
	h.ciRound(false, bareExceptAndSleep, nil)

	head2 := h.pushHead("src/round2.go")
	round2 := fmt.Sprint(h.capture("--source", "ci-review")["run"])
	head3 := h.pushHead("src/round3.go")
	round3 := fmt.Sprint(h.capture("--source", "ci-review")["run"])
	qualifier := owner + ":" + repo + ":"
	h.GH.SetComparison(owner, repo, qualifier+head2, qualifier+head3, github.Comparison{Status: "ahead", AheadBy: 1,
		Commits: []github.Commit{{SHA: head3, Message: "round 3"}}, Files: []github.ComparedFile{{Filename: "src/round3.go"}}})
	h.GH.SetCommits(owner, repo, number, github.Commit{SHA: head2, Message: "round 2"}, github.Commit{SHA: head3, Message: "round 3"})
	empty := h.WriteFile("empty.json", `{"assessments": []}`)
	h.mustRefuse("input", "assess", "--run", round3, "--from", empty)
	h.mustOK("assess", "e-1", "e-2", "--status", "open", "--run", round3)

	h.mustOK("summary", "--run", round2, "--body", "Nothing new.", "--expect-findings", "0")
	h.mustOK("publish", round2, "--unattended", "--sticky")

	h.mustOK("summary", "--run", round3, "--body", "Nothing new.", "--expect-findings", "0")
	e := h.mustRefuse("previous-moved", "publish", round3, "--unattended", "--sticky")
	if fix := fmt.Sprint(e["fix"]); !strings.Contains(fix, `{"assessments": []}`) {
		t.Fatalf("fix %q does not name the empty batch", fix)
	}
	res := h.mustOK("assess", "--run", round3, "--from", empty)
	if fmt.Sprintf("%v %v %v", res["dropped"], res["earlier"], res["open"]) != "2 0 0" {
		t.Fatalf("empty assess result %v, want 2 dropped of an empty list", res)
	}
	if shown := h.mustOK("show", "--run", round3); shown["assessments"] != nil || shown["assessedAgainst"] != nil {
		t.Fatalf("draft after the empty assess %v, want no assessments", shown)
	}
	h.mustRefuse("input", "assess", "--run", round3, "--from", empty)
	h.mustOK("publish", round3, "--unattended", "--sticky")
}

// Round 2 publishes while the human confirms round 3, which assessed round 1: the check before the confirmation passed,
// so the one before sending must refuse.
func TestPublishRefusesWhenThePreviousRoundMovesDuringConfirmation(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.Env["NO_COLOR"] = "1"
	h.captureRound(1)
	h.publishRound(1)
	head2 := h.pushHead("src/round2.go")
	h.captureRound(2)
	h.mustOK("add", "--run", roundRef(2), "--from", h.WriteFile("finding.json", generalFinding("Cache race")))
	head3 := h.pushHead("src/round3.go")
	h.captureRound(3)
	qualifier := owner + ":" + repo + ":"
	h.GH.SetComparison(owner, repo, qualifier+head2, qualifier+head3, github.Comparison{Status: "ahead", AheadBy: 1,
		Commits: []github.Commit{{SHA: head3, Message: "round 3"}}, Files: []github.ComparedFile{{Filename: "src/round3.go"}}})
	h.GH.SetCommits(owner, repo, number, github.Commit{SHA: head2, Message: "round 2"}, github.Commit{SHA: head3, Message: "round 3"})
	h.mustOK("assess", "e-1", "--status", "open", "--run", roundRef(3))
	h.mustOK("add", "--run", roundRef(3), "--from", h.WriteFile("finding.json", generalFinding("Unbounded retries")))
	for _, round := range []int{2, 3} {
		h.decide(roundRef(round), "a f-001")
	}

	s := h.Start("publish", roundRef(3), "--action", "comment")
	s.WaitFor("new line")
	if stdout, stderr, exit := h.Publish("", "y", roundRef(2), "--action", "comment"); exit != 0 {
		t.Fatalf("round 2 publish exit %d stdout %q stderr %q", exit, stdout, stderr)
	}
	confirm(s, "", "y")
	_, stderr, exit := s.Wait()
	if exit != 1 || !strings.Contains(stderr, "error: the previous round is now round 2 (") {
		t.Fatalf("round 3 publish exit %d stderr %q, want previous-moved", exit, stderr)
	}
	if _, err := os.Stat(filepath.Join(h.RunDir(3), "receipt.json")); err == nil {
		t.Fatal("round 3 published")
	}
	if got := len(h.reviewsBy()["reviewer"]); got != 2 {
		t.Fatalf("%d reviews by reviewer, want rounds 1 and 2 only", got)
	}
}

// Two pipeline rounds from separate data roots overlap: X assesses review P, Y publishes on top of it, then X
// publishes. X's stored previous round still names P, so only the review X is about to build on shows the move.
func TestPublishRefusesWhenAnotherDataRootPublishedMeanwhile(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.UseInstallationToken()
	h.GH.SetViewer("github-actions[bot]")
	h.ciRound(true, bareExceptAndSleep, nil)

	h.pushHead("src/round2.go")
	rootX := filepath.Join(t.TempDir(), "home")
	h.Home = rootX
	runX := fmt.Sprint(h.capture("--source", "ci-review")["run"])
	h.mustOK("assess", "e-1", "e-2", "--status", "open", "--run", runX)
	h.mustOK("add", "--run", runX, "--from", h.WriteFile("findings.json", generalFinding("Unbounded retries")))
	h.mustOK("summary", "--run", runX, "--body", "A look.", "--expect-findings", "1")

	h.ciRound(true, generalFinding("Cache race"), func(run string) {
		h.mustOK("assess", "e-1", "e-2", "--status", "open", "--run", run)
	})

	h.Home = rootX
	sends := len(h.GH.Requests())
	e := h.mustRefuse("previous-moved", "publish", runX, "--unattended", "--sticky")
	if msg := fmt.Sprint(e["message"]); !strings.Contains(msg, "the previous round is now round 2 (") {
		t.Fatalf("message %q, want round 2", msg)
	}
	if fix := fmt.Sprint(e["fix"]); !strings.Contains(fix, "loupe capture "+prURL()+" --source ci-review from an empty data root") {
		t.Fatalf("fix %q does not name a fresh capture", fix)
	}
	for _, r := range h.GH.Requests()[sends:] {
		if !r.Read() {
			t.Fatalf("the refused publish wrote to GitHub: %s %s", r.Method, r.Path)
		}
	}

	h.ciRound(true, generalFinding("Unbounded retries"), func(run string) {
		got := earlierRows(t, h.mustOK("show", "--previous", "--run", run))
		if len(got) != 3 || got[2].title != "Cache race" {
			t.Fatalf("a fresh capture's earlier %v, want round 1's two findings, then Cache race", got)
		}
		h.mustOK("assess", "e-1", "e-2", "e-3", "--status", "open", "--run", run)
	})
}

// The attended form of the overlap: the same person publishes their next round from another data root while this
// root's round is at its confirmation, after the check before the confirmation passed.
func TestPublishRefusesWhenAnotherDataRootPublishesDuringConfirmation(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.Env["NO_COLOR"] = "1"
	h.captureRound(1)
	h.publishRound(1)

	h.pushHead("src/round2.go")
	other := *h
	other.Home = filepath.Join(t.TempDir(), "home")
	h.Home = filepath.Join(t.TempDir(), "home")
	for _, r := range []*harness{h, &other} {
		r.captureRound(1)
		r.mustOK("add", "--run", roundRef(1), "--from", r.WriteFile("finding.json", generalFinding("Cache race")))
		r.decide(roundRef(1), "a f-001")
	}
	h.mustOK("assess", "e-1", "--status", "open", "--run", roundRef(1))

	s := h.Start("publish", roundRef(1), "--action", "comment")
	s.WaitFor("new line")
	if stdout, stderr, exit := other.Publish("", "y", roundRef(1), "--action", "comment"); exit != 0 {
		t.Fatalf("the other root's publish exit %d stdout %q stderr %q", exit, stdout, stderr)
	}
	confirm(s, "", "y")
	_, stderr, exit := s.Wait()
	if exit != 1 || !strings.Contains(stderr, "error: the previous round is now round ") ||
		!strings.Contains(stderr, "loupe capture "+prURL()+" from an empty data root") {
		t.Fatalf("publish exit %d stderr %q, want previous-moved naming a fresh capture", exit, stderr)
	}
	if _, err := os.Stat(filepath.Join(h.RunDir(1), "receipt.json")); err == nil {
		t.Fatal("this root's round published")
	}
	if got := len(h.reviewsBy()["reviewer"]); got != 2 {
		t.Fatalf("%d reviews by reviewer, want round 1 and the other root's round only", got)
	}
}

// A run captured by a loupe that did not record publication ids cannot be checked against GitHub at publish, so assess
// refuses rather than record assessments no check can guard.
func TestAssessRefusesAPreviousRoundWithoutAPublicationID(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.UseInstallationToken()
	h.GH.SetViewer("github-actions[bot]")
	h.ciRound(true, bareExceptAndSleep, nil)
	h.pushHead("src/round2.go")
	h.Home = filepath.Join(t.TempDir(), "home")
	run := fmt.Sprint(h.capture("--source", "ci-review")["run"])
	path := filepath.Join(h.RunDir(1), "previous.json")
	stored := string(readFile(t, path))
	older := regexp.MustCompile(`\n\s*"publicationId": "[^"]*",`).ReplaceAllString(stored, "")
	if older == stored {
		t.Fatalf("previous.json carries no publicationId to remove:\n%s", stored)
	}
	if err := os.WriteFile(path, []byte(older), 0o644); err != nil {
		t.Fatal(err)
	}
	h.mustOK("show", "--previous", "--run", run)
	e := h.mustRefuse("not-found", "assess", "e-1", "--status", "open", "--run", run)
	if msg := fmt.Sprint(e["message"]); !strings.Contains(msg, "captured by an older loupe") {
		t.Fatalf("message %q does not say the round was captured by an older loupe", msg)
	}
	if fix := fmt.Sprint(e["fix"]); !strings.Contains(fix, "loupe capture "+prURL()+" --source ci-review from an empty data root") {
		t.Fatalf("fix %q does not name a fresh capture", fix)
	}
	if shown := h.mustOK("show", "--run", run); shown["assessments"] != nil {
		t.Fatalf("a refused assess changed the draft: %v", shown["assessments"])
	}
}
