package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/secondshift-labs/loupe/internal/draft"
	"github.com/secondshift-labs/loupe/internal/github"
	"github.com/secondshift-labs/loupe/internal/publish"
	"github.com/secondshift-labs/loupe/internal/refusal"
	"github.com/secondshift-labs/loupe/internal/run"
	"github.com/secondshift-labs/loupe/internal/testutil/gitfail"
	"github.com/secondshift-labs/loupe/internal/testutil/refusaltest"
	"github.com/secondshift-labs/loupe/internal/testutil/screen"
	"github.com/secondshift-labs/loupe/internal/tui"
)

// appAt is src/app.go as the pull request writes it, after a base that replaced line 20 with three lines.
func appAt(line3 string) string {
	var b strings.Builder
	for i := 1; i <= 40; i++ {
		switch i {
		case 3:
			b.WriteString(line3)
		case 20:
			b.WriteString("app line 20\nbase a\nbase b")
		case 35:
			b.WriteString("app line 35 changed")
		default:
			fmt.Fprintf(&b, "app line %d", i)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// decidedRound captures round 1, files a finding on each of src/app.go's two hunks and a general one, and accepts all
// three, as a human finishing a review does.
func decidedRound(t *testing.T, f *prFixture) string {
	t.Helper()
	if code, s := f.capture(t, nil, "--json"); code != 0 {
		t.Fatalf("capture exit %d: %s", code, s.stdout.String())
	}
	for _, input := range []string{
		`{"title": "Late", "body": "B", "location": {"path": "src/app.go", "line": 35}}`,
		`{"title": "Early", "body": "B", "location": {"path": "src/app.go", "line": 3}}`,
		`{"title": "Whole", "body": "B", "general": true}`,
	} {
		if code, s := runWithStdin(t, f.home, input, "add", "--run", "o/r#7@1", "--from", "-", "--json"); code != 0 {
			t.Fatalf("add exit %d: %s", code, s.stdout.String())
		}
	}
	dir := run.RunDir(f.home, "o", "r", 7, 1)
	if _, err := draft.Mutate(dir, "review", nil, os.Getenv, func(d *draft.Draft) error {
		for _, id := range []string{"f-001", "f-002", "f-003"} {
			if _, err := draft.Accept(d, id, "", time.Now()); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return dir
}

// rebase moves the base by two lines in src/app.go and replays the pull request onto it, so the captured head leaves
// the history.
func rebase(t *testing.T, f *prFixture) {
	t.Helper()
	f.repo.PushBase(map[string]string{"src/app.go": strings.Replace(appAt("app line 3"), "app line 35 changed", "app line 35", 1)})
	f.repo.RebaseHead()
	f.setHead()
}

func (f *prFixture) setHead() {
	f.gh.SetPR("o", "r", github.PullRequest{Number: 7, URL: "https://github.com/o/r/pull/7", Title: "Add widgets", State: "open",
		Author: "author", BaseRef: "main", BaseSHA: f.repo.BaseSHA(), HeadSHA: f.repo.HeadSHA()})
}

func TestCaptureCarryKeepsDecisionsAcrossARebase(t *testing.T) {
	f := newPRFixture(t)
	decidedRound(t, f)
	rebase(t, f)

	code, s := f.capture(t, nil, "--carry", "--json")
	if code != 0 {
		t.Fatalf("capture --carry exit %d: %s", code, s.stdout.String())
	}
	carried, _ := decodeOne(t, s.stdout.Bytes())["carried"].(map[string]any)
	want := map[string]any{"from": float64(1), "same": true, "recheck": []any{}, "moved": []any{"f-001"}, "redecide": []any{}}
	if !reflect.DeepEqual(carried, want) {
		t.Fatalf("carried %v; want %v", carried, want)
	}
	if next := decodeOne(t, s.stdout.Bytes())["next"]; !reflect.DeepEqual(next, []any{"the human runs: loupe review o/r#7@2, decides what came back, and publishes with p"}) {
		t.Errorf("next %v; want only the human's steps", next)
	}
	d, err := draft.Load(run.RunDir(f.home, "o", "r", 7, 2))
	if err != nil {
		t.Fatal(err)
	}
	if line := d.Findings[0].Location.Line; line != 37 {
		t.Errorf("f-001 at line %d; want 37, two lines down with the base", line)
	}
	if r := draft.ReadinessOf(d); !r.Ready || len(r.Accepted) != 3 || d.Version != 0 {
		t.Errorf("readiness %+v at version %d; want all three accepted at version 0", r, d.Version)
	}
}

func TestCaptureCarryPutsChangedCodeBackInFrontOfTheHuman(t *testing.T) {
	f := newPRFixture(t)
	decidedRound(t, f)
	rebase(t, f)
	f.repo.PushHead(map[string]string{"src/app.go": appAt("app line 3 rewritten")})
	f.setHead()

	code, s := f.capture(t, nil, "--carry")
	if code != 0 {
		t.Fatalf("capture --carry exit %d: %s", code, s.stdout.String())
	}
	for _, line := range []string{
		"carried from round 1",
		"moved to the new head's lines: f-001",
		"decide again and check each anchor, since the code under them changed: f-002 (was src/app.go:3)",
		"decide again, the pull request's changes differ: f-003",
		"the verdict and risk were cleared",
	} {
		if !strings.Contains(s.stdout.String(), line) {
			t.Errorf("output lacks %q:\n%s", line, s.stdout.String())
		}
	}
	d, err := draft.Load(run.RunDir(f.home, "o", "r", 7, 2))
	if err != nil {
		t.Fatal(err)
	}
	if r := draft.ReadinessOf(d); !reflect.DeepEqual(r.Pending, []string{"f-002", "f-003"}) {
		t.Errorf("pending %v; want f-002 and f-003", r.Pending)
	}
}

func TestCaptureCarryKeepsTheReviewerOfTheFindings(t *testing.T) {
	f := newPRFixture(t)
	if code, s := f.capture(t, nil, "--source", "gadfly@4.1.0", "--model", "anthropic/claude-opus-5-5", "--json"); code != 0 {
		t.Fatalf("capture exit %d: %s", code, s.stdout.String())
	}
	rebase(t, f)
	code, s := f.capture(t, nil, "--carry", "--json")
	if code != 0 {
		t.Fatalf("capture --carry exit %d: %s", code, s.stdout.String())
	}
	// Round 1 has no findings, so the agent still has the review to file.
	if next := fmt.Sprint(decodeOne(t, s.stdout.Bytes())["next"]); !strings.Contains(next, "loupe add") {
		t.Errorf("next %s after carrying an empty round; want the agent's steps", next)
	}
	target, err := run.LoadTarget(run.RunDir(f.home, "o", "r", 7, 2))
	if err != nil || target.Source != "gadfly@4.1.0" || target.Model != "anthropic/claude-opus-5-5" {
		t.Fatalf("round 2 source %q, model %q, %v; want round 1's", target.Source, target.Model, err)
	}

	// A flag given empty asks for none, so it is not filled from the round carried.
	f.repo.PushHead(map[string]string{"README.md": "# widgets, again\n"})
	f.setHead()
	if code, s := f.capture(t, nil, "--carry", "--model=", "--json"); code != 0 {
		t.Fatalf("capture --carry --model= exit %d: %s", code, s.stdout.String())
	}
	if target, err := run.LoadTarget(run.RunDir(f.home, "o", "r", 7, 3)); err != nil || target.Model != "" || target.Source != "gadfly@4.1.0" {
		t.Fatalf("round 3 source %q, model %q, %v; want round 2's source and no model", target.Source, target.Model, err)
	}
}

func TestCaptureCarryKeepsTheFlagInItsRetries(t *testing.T) {
	f := newPRFixture(t)
	f.gh.SetPR("o", "r", github.PullRequest{Number: 7, URL: "https://github.com/o/r/pull/7", State: "closed",
		BaseSHA: f.repo.BaseSHA(), HeadSHA: f.repo.HeadSHA()})
	code, s := f.capture(t, nil, "--carry", "--json")
	errObj := errorOf(decodeOne(t, s.stdout.Bytes()))
	if want := "loupe capture https://github.com/o/r/pull/7 --carry --allow-closed"; code != 1 || errObj["fix"] != want {
		t.Fatalf("exit %d error %v; want fix %q", code, errObj, want)
	}
}

func TestCaptureCarryKeepsTheFlagInTheRepoFix(t *testing.T) {
	f := newPRFixture(t)
	decidedRound(t, f)
	rebase(t, f)
	other := t.TempDir()
	f.repo.Git("init", "--quiet", other)
	f.repo.Git("-C", other, "remote", "add", "origin", "https://github.com/someone/else.git")
	code, s := f.capture(t, nil, "--carry", "--repo", other, "--json")
	errObj := errorOf(decodeOne(t, s.stdout.Bytes()))
	if code != 1 || errObj["code"] != string(refusal.Origin) || !strings.HasSuffix(fmt.Sprint(errObj["fix"]), " --carry") {
		t.Fatalf("exit %d error %v; want an origin refusal whose fix keeps --carry", code, errObj)
	}
}

func TestCaptureCarryRefusesAnInstallationToken(t *testing.T) {
	f := newPRFixture(t)
	f.client = installationGitHub{f.gh.Client(t)}
	code, s := f.capture(t, nil, "--carry", "--json")
	errObj := errorOf(decodeOne(t, s.stdout.Bytes()))
	if code != 1 || errObj["code"] != string(refusal.Token) || errObj["fix"] != "loupe capture https://github.com/o/r/pull/7" {
		t.Fatalf("exit %d error %v; want a token refusal with a plain capture fix", code, errObj)
	}
}

func TestCaptureCarryKeepsTheFlagInAnInputFix(t *testing.T) {
	deps, s := testDeps(t, map[string]string{"LOUPE_HOME": t.TempDir()})
	code := Execute(deps, []string{"capture", "not-a-pull-request", "--carry", "--json"})
	if errObj := errorOf(decodeOne(t, s.stdout.Bytes())); code != 1 || !strings.HasSuffix(fmt.Sprint(errObj["fix"]), " --carry") {
		t.Fatalf("exit %d error %v; want a fix that keeps --carry", code, errObj)
	}
}

func TestCaptureCarryNeedsThePreviousRoundItsAssessmentsRead(t *testing.T) {
	f := newPRFixture(t)
	dir := decidedRound(t, f)
	if _, err := draft.Mutate(dir, "assess", nil, os.Getenv, func(d *draft.Draft) error {
		d.Assessments = []draft.Assessment{{Ref: "e-1", Status: draft.StatusAddressed, Finding: draft.EarlierFinding{ID: "f-001", Title: "T"}}}
		d.AssessedAgainst = &draft.AssessedAgainst{From: "github", Round: 1, ReviewURL: "https://github.com/o/r/pull/7#pullrequestreview-1"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	rebase(t, f)
	code, s := f.capture(t, nil, "--carry", "--json")
	errObj := errorOf(decodeOne(t, s.stdout.Bytes()))
	if code != 1 || errObj["code"] != string(refusal.PreviousUnreadable) || !strings.Contains(fmt.Sprint(errObj["fix"]), "--carry command, with the same flags") {
		t.Fatalf("exit %d error %v; want previous-unreadable with a fix that reruns the same carry", code, errObj)
	}
	if _, err := os.Stat(run.RunDir(f.home, "o", "r", 7, 2)); !os.IsNotExist(err) {
		t.Fatalf("round 2 exists after the refusal: %v", err)
	}
	// The window's human typed no capture command, so its fix publishes again, which offers the carry again.
	deps, _ := testDeps(t, map[string]string{"LOUPE_HOME": f.home, "NO_COLOR": "1"})
	client := f.gh.Client(t)
	deps.GitHub = func() (github.Client, error) { return client, nil }
	_, err := capturePR(t.Context(), deps, captureRequest{url: "https://github.com/o/r/pull/7", carry: true, repo: f.repo.Dir, from: 1, head: f.repo.HeadSHA()})
	if r := refusaltest.Want(t, err, refusal.PreviousUnreadable); !strings.HasPrefix(r.Fix, "publish again once GitHub answers") {
		t.Errorf("window fix %q; want publish again", r.Fix)
	}
}

func TestCaptureCarryCopiesTheHandBack(t *testing.T) {
	f := newPRFixture(t)
	dir := decidedRound(t, f)
	if err := os.WriteFile(filepath.Join(dir, draft.HandBackFile), []byte(`{"schema":1,"notes":["n-001"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	rebase(t, f)
	if code, s := f.capture(t, nil, "--carry", "--json"); code != 0 {
		t.Fatalf("capture --carry exit %d: %s", code, s.stdout.String())
	}
	h, err := draft.LoadHandBack(run.RunDir(f.home, "o", "r", 7, 2))
	if err != nil || !reflect.DeepEqual(h.Notes, []string{"n-001"}) {
		t.Fatalf("hand-back %+v, %v; want n-001 carried", h, err)
	}
}

func TestCaptureCarryRefusals(t *testing.T) {
	cases := []struct {
		name    string
		setup   func(t *testing.T, f *prFixture)
		code    refusal.Code
		message string
	}{
		{"no earlier round", func(*testing.T, *prFixture) {}, refusal.NotFound, "has no earlier round"},
		{"a pipeline's round", func(t *testing.T, f *prFixture) {
			dir := decidedRound(t, f)
			target, err := run.LoadTarget(dir)
			if err != nil {
				t.Fatal(err)
			}
			target.Viewer = ""
			if err := run.WriteJSONAtomic(filepath.Join(dir, "target.json"), target); err != nil {
				t.Fatal(err)
			}
			rebase(t, f)
		}, refusal.Viewer, "captured by a pipeline"},
		{"another account's round", func(t *testing.T, f *prFixture) {
			decidedRound(t, f)
			rebase(t, f)
			f.gh.SetViewer("someone-else")
		}, refusal.Viewer, `decided as "reviewer", not "someone-else"`},
		{"a published round", func(t *testing.T, f *prFixture) {
			dir := decidedRound(t, f)
			if err := publish.SaveReceipt(dir, &publish.Receipt{ReviewID: 1}); err != nil {
				t.Fatal(err)
			}
		}, refusal.NotFound, "was published"},
		{"a damaged receipt", func(t *testing.T, f *prFixture) {
			dir := decidedRound(t, f)
			if err := os.WriteFile(filepath.Join(dir, "receipt.json"), []byte("{}"), 0o644); err != nil {
				t.Fatal(err)
			}
			rebase(t, f)
		}, refusal.Record, "receipt.json"},
		{"a source round another command holds", func(t *testing.T, f *prFixture) {
			dir := decidedRound(t, f)
			held, err := run.Lock(dir, "review", os.Getenv)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = held.Unlock() })
			rebase(t, f)
			t.Setenv("LOUPE_LOCK_TIMEOUT_MS", "0")
		}, refusal.Lock, ""},
		{"an unknown attempt", func(t *testing.T, f *prFixture) {
			dir := decidedRound(t, f)
			if err := publish.SaveAttempt(dir, &publish.Attempt{State: publish.StateUnknown}); err != nil {
				t.Fatal(err)
			}
			rebase(t, f)
		}, refusal.Attempt, "outcome is unknown"},
		{"a damaged attempt", func(t *testing.T, f *prFixture) {
			dir := decidedRound(t, f)
			if err := os.WriteFile(filepath.Join(dir, "attempt.json"), []byte("{"), 0o644); err != nil {
				t.Fatal(err)
			}
			rebase(t, f)
		}, refusal.Record, "attempt.json"},
		{"an open review", func(t *testing.T, f *prFixture) {
			dir := decidedRound(t, f)
			session, err := run.HoldSession(dir)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = session.Release() })
			rebase(t, f)
		}, refusal.ReviewOpen, "loupe review is open for o/r#7@1"},
		{"a review session it cannot probe", func(t *testing.T, f *prFixture) {
			dir := decidedRound(t, f)
			if err := os.Symlink(".review", filepath.Join(dir, ".review")); err != nil {
				t.Fatal(err)
			}
			rebase(t, f)
		}, refusal.Internal, ".review"},
		{"a damaged draft", func(t *testing.T, f *prFixture) {
			dir := decidedRound(t, f)
			if err := os.WriteFile(filepath.Join(dir, "draft.json"), []byte("{"), 0o644); err != nil {
				t.Fatal(err)
			}
			rebase(t, f)
		}, refusal.Record, "draft.json"},
		{"a damaged diff", func(t *testing.T, f *prFixture) {
			dir := decidedRound(t, f)
			if err := os.WriteFile(filepath.Join(dir, "pr.diff"), []byte("changed"), 0o644); err != nil {
				t.Fatal(err)
			}
			rebase(t, f)
		}, refusal.Record, "pr.diff"},
		{"an unreadable hand-back", func(t *testing.T, f *prFixture) {
			dir := decidedRound(t, f)
			if err := os.Mkdir(filepath.Join(dir, draft.HandBackFile), 0o755); err != nil {
				t.Fatal(err)
			}
			rebase(t, f)
		}, refusal.Record, draft.HandBackFile},
		{"a damaged hand-back", func(t *testing.T, f *prFixture) {
			dir := decidedRound(t, f)
			if err := os.WriteFile(filepath.Join(dir, draft.HandBackFile), []byte("{"), 0o644); err != nil {
				t.Fatal(err)
			}
			rebase(t, f)
		}, refusal.Record, draft.HandBackFile},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newPRFixture(t)
			c.setup(t, f)
			code, s := f.capture(t, nil, "--carry", "--json")
			errObj := errorOf(decodeOne(t, s.stdout.Bytes()))
			if code != 1 || errObj["code"] != string(c.code) || !strings.Contains(fmt.Sprint(errObj["message"]), c.message) {
				t.Fatalf("exit %d error %v; want %s containing %q", code, errObj, c.code, c.message)
			}
			if fix := fmt.Sprint(errObj["fix"]); strings.HasPrefix(fix, "loupe capture") && strings.Contains(fix, "--carry") && (c.code == refusal.NotFound || c.code == refusal.Viewer) {
				t.Fatalf("fix %q repeats the refused --carry", errObj["fix"])
			}
		})
	}
}

func TestCaptureCarryIsForPullRequestsOnly(t *testing.T) {
	deps, s := testDeps(t, map[string]string{"LOUPE_HOME": t.TempDir()})
	code := Execute(deps, []string{"capture", "--no-files", "--title", "T", "--carry", "--json"})
	if errObj := errorOf(decodeOne(t, s.stdout.Bytes())); code != 2 || !strings.Contains(fmt.Sprint(errObj["message"]), "--carry applies only to a pull request capture") {
		t.Fatalf("exit %d error %v; want a usage refusal", code, errObj)
	}
}

func TestCarriedLinesNameTheAssessmentsToRecheck(t *testing.T) {
	got := carriedLines(map[string]any{"from": 1, "same": false, "recheck": []string{"e-1", "e-2"}, "moved": []string{}, "redecide": []draft.Redecide{}})
	if want := "assess again with loupe assess, since the rewrite may have dropped a fix: e-1, e-2"; !slices.Contains(got, want) {
		t.Fatalf("carriedLines = %q; want a line %q", got, want)
	}
}

func TestCarriedLinesNameEachList(t *testing.T) {
	gone := draft.Redecide{ID: "f-004", Why: draft.WhyGone, Was: &draft.Location{Path: "a.go", Side: draft.SideRight, Line: 31}}
	got := carriedLines(map[string]any{"from": 2, "same": true, "moved": []string{}, "redecide": []draft.Redecide{gone}})
	want := []string{"carried from round 2", "decide again, their lines left the diff, so they are general now: f-004 (was a.go:31)"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("carriedLines = %q; want %q", got, want)
	}
}

func TestCarryNextNamesWhoActsNext(t *testing.T) {
	ref := run.Ref{Owner: "o", Repo: "r", Number: 7, Round: 2}
	filed := &draft.Draft{Summary: "s"}
	human := "the human runs: loupe review o/r#7@2, decides what came back, and publishes with p"
	cases := []struct {
		name string
		d    *draft.Draft
		want []string
	}{
		{"filed", filed, []string{human}},
		{"to recheck", &draft.Draft{Summary: "s", Recheck: []string{"e-1", "e-2"}}, []string{
			"loupe show --previous --run o/r#7@2 --json",
			"loupe assess e-1 e-2 --status open|addressed --run o/r#7@2 --json",
			"then " + human,
		}},
		{"nothing filed", &draft.Draft{}, []string{
			"loupe add --run o/r#7@2 --from <file> --json",
			"loupe summary --run o/r#7@2 --from <file> --expect-findings <n> --json",
			"then the human runs: loupe review o/r#7@2",
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := carryNext(ref, c.d); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("carryNext = %q; want %q", got, c.want)
			}
		})
	}
}

// A human whose publish from review refuses a rewritten head carries the round there, and review then holds its
// session on the new round and names it on exit (specs/067-review-carry-prompt).
func TestReviewCarriesARewrittenHeadFromThePublishRefusal(t *testing.T) {
	f := newPRFixture(t)
	first := decidedRound(t, f)
	rebase(t, f)
	second := run.RunDir(f.home, "o", "r", 7, 2)
	client := f.gh.Client(t)
	sc := screen.Start(t, 100, 30, func(stdin io.Reader, stdout, stderr io.Writer) int {
		deps, _ := testDeps(t, map[string]string{"LOUPE_HOME": f.home, "NO_COLOR": "1"})
		deps.Stdin, deps.Stdout, deps.Stderr = stdin, stdout, stderr
		deps.IsTerminal = func() bool { return true }
		deps.StderrIsTerminal = func() bool { return true }
		deps.Screen = &tui.Screen{Width: 100, Height: 30}
		// The carry fetches into the clone the round was captured from, wherever review was started.
		deps.WorkDir = t.TempDir()
		deps.GitHub = func() (github.Client, error) { return client, nil }
		return Execute(deps, []string{"review", "o/r#7@1", "--json"})
	})
	sc.WaitFor("3/3 decided")
	sc.Press("p")
	sc.WaitFor("> comment")
	sc.Press("enter")
	sc.WaitFor("> none")
	sc.Press("enter")
	sc.WaitFor("Head moved", "y carry")
	sc.Press("y")
	sc.WaitFor("carried to o/r#7@2", "1 moved", "3/3 decided")
	// A handoff of round 1 then finds the human on round 2, not on a round that is never published.
	for dir, want := range map[string]bool{first: false, second: true} {
		if open, err := run.SessionOpen(dir); err != nil || open != want {
			t.Errorf("session open on %s: %v, %v; want %v", dir, open, err, want)
		}
	}
	code, hs := runWithStdin(t, f.home, "", "handoff", "--run", "o/r#7@1", "--json")
	if code == 0 {
		t.Fatalf("handoff of round 1 opened a pane while review runs: %s", hs.stdout.String())
	}
	if details, _ := decodeOne(t, hs.stdout.Bytes())["error"].(map[string]any)["details"].(map[string]any); details["run"] != "o/r#7@2" {
		t.Errorf("handoff refusal details %v; want the open review on o/r#7@2", details)
	}
	if n := f.gh.CreateCount(); n != 0 {
		t.Fatalf("the carry sent %d reviews; want none until the human publishes", n)
	}
	sc.Press("p")
	sc.WaitFor("> comment")
	sc.Press("enter")
	sc.WaitFor("> none")
	sc.Press("enter")
	sc.WaitFor("esc done")
	sc.Press("esc")
	sc.WaitFor("y/p publish")
	sc.Press("y")
	sc.WaitFor("Published")
	var commits []any
	for _, r := range f.gh.Requests() {
		if r.Method == "POST" && strings.HasSuffix(r.Path, "/reviews") {
			commits = append(commits, r.Body.(map[string]any)["commit_id"])
		}
	}
	if len(commits) != 1 || commits[0] != f.repo.HeadSHA() {
		t.Errorf("reviews sent at %v; want one at the new head %s", commits, f.repo.HeadSHA())
	}
	if _, published, err := publish.LoadReceipt(second); err != nil || !published {
		t.Errorf("round 2 receipt: %v, %v; want the published review recorded there", published, err)
	}
	sc.Press("q")
	stdout, stderr, code := sc.Wait()
	if code != 0 {
		t.Fatalf("review exit %d: %s", code, stderr)
	}
	result := decodeOne(t, []byte(stdout))
	if result["run"] != "o/r#7@2" || result["dir"] != second {
		t.Errorf("result names %v at %v; want o/r#7@2 at %s", result["run"], result["dir"], second)
	}
	d, err := draft.Load(second)
	if err != nil {
		t.Fatal(err)
	}
	if line := d.Findings[0].Location.Line; line != 37 {
		t.Errorf("f-001 at line %d; want 37, two lines down with the base", line)
	}
}

// The window's carry names the round and the head the human was shown, and refuses when either is no longer what a
// carry would use (specs/067-review-carry-prompt).
func TestCaptureCarryFromTheWindowKeepsToWhatItOffered(t *testing.T) {
	f := newPRFixture(t)
	decidedRound(t, f)
	rebase(t, f)
	deps, _ := testDeps(t, map[string]string{"LOUPE_HOME": f.home, "NO_COLOR": "1"})
	client := f.gh.Client(t)
	deps.GitHub = func() (github.Client, error) { return client, nil }
	req := captureRequest{url: "https://github.com/o/r/pull/7", carry: true, repo: f.repo.Dir, from: 1, head: "8888888888888888888888888888888888888888"}

	_, err := capturePR(t.Context(), deps, req)
	// The new head may hold the captured commit again, so the refusal sends the human to publish, which decides.
	if r := refusaltest.Want(t, err, refusal.HeadMoved); r.Details != nil || !strings.Contains(r.Fix, "publish again") {
		t.Errorf("details %v fix %q; want no carry details and a fix that publishes again", r.Details, r.Fix)
	}

	// A head back at the captured commit is a moved head to the window too, not a same-head refusal with a shell fix.
	first, err := run.LoadTarget(run.RunDir(f.home, "o", "r", 7, 1))
	if err != nil {
		t.Fatal(err)
	}
	req.head = f.repo.HeadSHA()
	f.gh.SetHead("o", "r", 7, first.HeadSHA)
	_, err = capturePR(t.Context(), deps, req)
	if r := refusaltest.Want(t, err, refusal.HeadMoved); r.Fix != publishAgainFix {
		t.Errorf("fix %q; want %q", r.Fix, publishAgainFix)
	}
	f.setHead()

	if _, err := capturePR(t.Context(), deps, req); err != nil {
		t.Fatalf("carry to the offered head: %v", err)
	}
	// Round 2 now exists, so a window still on round 1 would carry round 2's draft, not the one on screen.
	f.repo.RebaseHead()
	f.setHead()
	req.head = f.repo.HeadSHA()
	_, err = capturePR(t.Context(), deps, req)
	if r := refusaltest.Want(t, err, refusal.Changed); !strings.Contains(r.Fix, "loupe review o/r#7@2") {
		t.Errorf("fix %q; want the review of round 2", r.Fix)
	}
	if _, statErr := os.Stat(run.RunDir(f.home, "o", "r", 7, 3)); !os.IsNotExist(statErr) {
		t.Errorf("round 3 exists: %v", statErr)
	}
}

// cancelOnReviews cancels the capture as it reads the reviews, where a failed read counts as no earlier round.
type cancelOnReviews struct {
	github.Client
	cancel context.CancelFunc
}

func (c cancelOnReviews) ListReviews(ctx context.Context, owner, repo string, number int) ([]github.Review, error) {
	c.cancel()
	return nil, ctx.Err()
}

// A carry the window canceled after its fetch stops before the round, though its reads of reviews and comments only
// came back empty (specs/067-review-carry-prompt).
func TestCaptureCarryCanceledCreatesNoRound(t *testing.T) {
	f := newPRFixture(t)
	decidedRound(t, f)
	rebase(t, f)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	deps, _ := testDeps(t, map[string]string{"LOUPE_HOME": f.home, "NO_COLOR": "1"})
	client := cancelOnReviews{Client: f.gh.Client(t), cancel: cancel}
	deps.GitHub = func() (github.Client, error) { return client, nil }
	_, err := capturePR(ctx, deps, captureRequest{url: "https://github.com/o/r/pull/7", carry: true, repo: f.repo.Dir, from: 1, head: f.repo.HeadSHA()})
	if !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "capture canceled before round 2 was created") {
		t.Fatalf("capture after a cancel: %v; want it stopped before round 2", err)
	}
	if _, statErr := os.Stat(run.RunDir(f.home, "o", "r", 7, 2)); !os.IsNotExist(statErr) {
		t.Errorf("round 2 exists after a canceled carry: %v", statErr)
	}
}

// The window's carry tells a cancel, a cancel that came too late, a lost session and a refusal apart
// (specs/067-review-carry-prompt).
func TestHeldRoundCarryReportsEachWayItStops(t *testing.T) {
	setup := func(t *testing.T) (*prFixture, Deps, *heldRound, string) {
		t.Helper()
		f := newPRFixture(t)
		first := decidedRound(t, f)
		rebase(t, f)
		deps, _ := testDeps(t, map[string]string{"LOUPE_HOME": f.home, "NO_COLOR": "1"})
		client := f.gh.Client(t)
		deps.GitHub = func() (github.Client, error) { return client, nil }
		session, err := run.HoldSession(first)
		if err != nil {
			t.Fatal(err)
		}
		h := &heldRound{dir: first, ref: run.Ref{Owner: "o", Repo: "r", Number: 7, Round: 1}, session: session}
		t.Cleanup(func() { _ = h.release() })
		return f, deps, h, first
	}
	canceled := func(t *testing.T) context.Context {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		return ctx
	}

	t.Run("canceled", func(t *testing.T) {
		f, deps, h, first := setup(t)
		_, err := h.carry(deps)(canceled(t), f.repo.HeadSHA())
		if !errors.Is(err, context.Canceled) || !strings.HasPrefix(err.Error(), "carry canceled") || h.dir != first {
			t.Errorf("carry after a cancel: %v on %s; want a cancel on round 1", err, h.dir)
		}
	})
	t.Run("canceled after the round appeared", func(t *testing.T) {
		f, deps, h, _ := setup(t)
		mkdirAll(t, run.RunDir(f.home, "o", "r", 7, 2))
		_, err := h.carry(deps)(canceled(t), f.repo.HeadSHA())
		if r := refusaltest.Want(t, err, refusal.Changed); errors.Is(err, context.Canceled) || !strings.Contains(r.Fix, "loupe review o/r#7@2") {
			t.Errorf("carry canceled with round 2 present: %v; want a refusal naming round 2, not a clean cancel", err)
		}
	})
	t.Run("session lost in the probe", func(t *testing.T) {
		f, deps, h, _ := setup(t)
		if err := h.session.Release(); err != nil {
			t.Fatal(err)
		}
		_, err := h.carry(deps)(t.Context(), f.repo.HeadSHA())
		if _, isRefusal := refusal.As(err); err == nil || isRefusal || !strings.Contains(err.Error(), "may be lost") {
			t.Errorf("carry with a lost session: %v; want an error that ends review", err)
		}
		h.session = nil
	})
	t.Run("no run", func(t *testing.T) {
		_, deps, h, _ := setup(t)
		h.dir = t.TempDir()
		if _, err := h.carry(deps)(t.Context(), "x"); err == nil {
			t.Error("carry from a directory with no run succeeded")
		}
	})
	t.Run("refused", func(t *testing.T) {
		_, deps, h, first := setup(t)
		_, err := h.carry(deps)(t.Context(), "8888888888888888888888888888888888888888")
		if r := refusaltest.Want(t, err, refusal.HeadMoved); r.Fix != publishAgainFix || h.dir != first {
			t.Errorf("fix %q on %s; want %q on round 1", r.Fix, h.dir, publishAgainFix)
		}
	})
	t.Run("hand-back not recorded", func(t *testing.T) {
		f, deps, h, first := setup(t)
		if err := os.WriteFile(filepath.Join(first, "draft.json"), []byte("{"), 0o644); err != nil {
			t.Fatal(err)
		}
		requests := len(f.gh.Requests())
		if _, err := h.carry(deps)(t.Context(), f.repo.HeadSHA()); err == nil {
			t.Error("carry went on without its hand-back")
		}
		if got := len(f.gh.Requests()); got != requests {
			t.Errorf("the carry made %d requests; want it stopped before GitHub", got-requests)
		}
	})
	t.Run("canceled with no data root", func(t *testing.T) {
		f, deps, h, _ := setup(t)
		deps.Getenv = func(string) string { return "" }
		_, err := h.carry(deps)(canceled(t), f.repo.HeadSHA())
		if err == nil || !strings.Contains(err.Error(), "context canceled") || !strings.Contains(err.Error(), "cannot locate the loupe data root") {
			t.Errorf("carry: %v; want the cancel and the missing data root", err)
		}
	})
	t.Run("canceled with the files staged", func(t *testing.T) {
		f, deps, h, first := setup(t)
		parent, cancel := context.WithCancel(t.Context())
		defer cancel()
		ctx := whenStaged(parent, f, func(string) error {
			cancel()
			return parent.Err()
		})
		_, err := h.carry(deps)(ctx, f.repo.HeadSHA())
		if !errors.Is(err, context.Canceled) || h.dir != first {
			t.Errorf("carry: %v on %s; want a cancel on round 1", err, h.dir)
		}
		if _, statErr := os.Stat(run.RunDir(f.home, "o", "r", 7, 2)); !os.IsNotExist(statErr) {
			t.Errorf("round 2 exists after a canceled carry: %v", statErr)
		}
	})
	t.Run("new session not held", func(t *testing.T) {
		f, deps, h, first := setup(t)
		ctx := whenStaged(t.Context(), f, func(tmp string) error {
			return os.Symlink(filepath.Join(tmp, "missing", "session"), filepath.Join(tmp, ".review"))
		})
		_, err := h.carry(deps)(ctx, f.repo.HeadSHA())
		if err == nil || !strings.Contains(err.Error(), "hold the review session on ") || h.dir != first {
			t.Errorf("carry: %v on %s; want the session's failure on round 1", err, h.dir)
		}
	})
	t.Run("another capture took the round", func(t *testing.T) {
		f, deps, h, first := setup(t)
		second := run.RunDir(f.home, "o", "r", 7, 2)
		ctx := whenStaged(t.Context(), f, func(string) error {
			mkdirAll(t, filepath.Join(second, "taken"))
			return nil
		})
		_, err := h.carry(deps)(ctx, f.repo.HeadSHA())
		_ = refusaltest.Want(t, err, refusal.Lock)
		if open, openErr := run.SessionOpen(first); openErr != nil || !open || h.dir != first {
			t.Errorf("session on round 1: %v, %v, review on %s; want it still held there", open, openErr, h.dir)
		}
	})
	t.Run("old session not released", func(t *testing.T) {
		f, deps, h, _ := setup(t)
		ctx := whenStaged(t.Context(), f, func(string) error { return h.session.Release() })
		_, err := h.carry(deps)(ctx, f.repo.HeadSHA())
		if err == nil || !strings.Contains(err.Error(), "release review session") {
			t.Errorf("carry: %v; want the release's failure", err)
		}
		if open, openErr := run.SessionOpen(run.RunDir(f.home, "o", "r", 7, 2)); openErr != nil || open {
			t.Errorf("session on round 2: %v, %v; want it let go", open, openErr)
		}
	})
}

// stalledCarry stalls the read a carry starts with, until its context ends.
type stalledCarry struct {
	github.Client
	stall   *atomic.Bool
	stalled chan struct{}
}

func (c stalledCarry) PullRequest(ctx context.Context, owner, repo string, number int) (github.PullRequest, error) {
	if !c.stall.CompareAndSwap(true, false) {
		return c.Client.PullRequest(ctx, owner, repo, number)
	}
	close(c.stalled)
	<-ctx.Done()
	return github.PullRequest{}, ctx.Err()
}

// The carry's git runs in a session of its own, where the hangup of a closed terminal does not reach it, so review
// ends the carry itself (specs/067-review-carry-prompt).
func TestReviewEndsItsCarryWhenTheTerminalCloses(t *testing.T) {
	// Without a handler of its own, a review that ignores the hangup would end the test binary.
	caught := make(chan os.Signal, 1)
	signal.Notify(caught, syscall.SIGHUP)
	defer signal.Stop(caught)
	f := newPRFixture(t)
	first := decidedRound(t, f)
	rebase(t, f)
	client := stalledCarry{Client: f.gh.Client(t), stall: &atomic.Bool{}, stalled: make(chan struct{})}
	sc := screen.Start(t, 100, 30, func(stdin io.Reader, stdout, stderr io.Writer) int {
		deps, _ := testDeps(t, map[string]string{"LOUPE_HOME": f.home, "NO_COLOR": "1"})
		deps.Stdin, deps.Stdout, deps.Stderr = stdin, stdout, stderr
		deps.IsTerminal = func() bool { return true }
		deps.StderrIsTerminal = func() bool { return true }
		deps.Screen = &tui.Screen{Width: 100, Height: 30}
		deps.GitHub = func() (github.Client, error) { return client, nil }
		return Execute(deps, []string{"review", "o/r#7@1", "--json"})
	})
	sc.WaitFor("3/3 decided")
	sc.Press("p")
	sc.WaitFor("> comment")
	sc.Press("enter")
	sc.WaitFor("> none")
	sc.Press("enter")
	sc.WaitFor("Head moved", "y carry")
	client.stall.Store(true)
	sc.Press("y")
	<-client.stalled
	if err := syscall.Kill(os.Getpid(), syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	stdout, _, code := sc.Wait()
	if result := decodeOne(t, []byte(stdout)); code != 1 || result["run"] != "o/r#7@1" {
		t.Errorf("review exit %d: %s; want a failure on round 1", code, stdout)
	}
	if open, err := run.SessionOpen(first); err != nil || open {
		t.Errorf("session on round 1: %v, %v; want it released", open, err)
	}
	if _, err := os.Stat(run.RunDir(f.home, "o", "r", 7, 2)); !os.IsNotExist(err) {
		t.Errorf("round 2 exists after the hangup: %v", err)
	}
}

// stagedContext runs hook at capture's last check of a cancel, when the new round's files are staged but not yet the
// round. No other moment between the two is reachable from outside.
type stagedContext struct {
	context.Context
	pattern string
	hook    func(tmp string) error
}

func (c stagedContext) Err() error {
	if staged, _ := filepath.Glob(c.pattern); len(staged) == 1 {
		return c.hook(staged[0])
	}
	return c.Context.Err()
}

func whenStaged(ctx context.Context, f *prFixture, hook func(tmp string) error) context.Context {
	second := run.RunDir(f.home, "o", "r", 7, 2)
	return stagedContext{Context: ctx, pattern: filepath.Join(filepath.Dir(second), ".2.tmp-*"), hook: hook}
}

// A diff loupe cannot read stops the capture and names the refs its fetch left.
func TestCaptureRefusesADiffThatDoesNotParse(t *testing.T) {
	f := newPRFixture(t)
	gitfail.PrintWhenArg(t, "diff", "--- a/x\n+++ b/x\n@@ -1 +1 @@ \n?\n")
	code, s := f.capture(t, nil, "--json")
	if out := s.stdout.String(); code == 0 || !strings.Contains(out, "does not parse") || !strings.Contains(out, "update-ref -d refs/loupe/o/r/7/1/head") {
		t.Errorf("exit %d: %s; want the parse failure and the cleanup", code, out)
	}
}
