package publish

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/secondshift-labs/loupe/internal/draft"
	"github.com/secondshift-labs/loupe/internal/github"
	"github.com/secondshift-labs/loupe/internal/refusal"
	"github.com/secondshift-labs/loupe/internal/run"
	"github.com/secondshift-labs/loupe/internal/testutil/fakegh"
)

type fixture struct {
	t     *testing.T
	dir   string
	gh    *fakegh.Server
	opts  Options
	draft []byte
	// previews holds what each Confirm call was shown.
	previews []Preview
}

// newRun writes a ready run and returns options that confirm with y unless a test replaces Confirm.
func newRun(t *testing.T, d *draft.Draft) *fixture {
	t.Helper()
	root := t.TempDir()
	target := fixtureTarget()
	dir := run.RunDir(root, target.Owner, target.Repo, target.Number, target.Round)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := run.WriteJSONAtomic(filepath.Join(dir, "target.json"), target); err != nil {
		t.Fatal(err)
	}
	if err := run.WriteJSONAtomic(filepath.Join(dir, "draft.json"), d); err != nil {
		t.Fatal(err)
	}
	gh, client := newFake(t)
	fx := &fixture{t: t, dir: dir, gh: gh}
	fx.draft = fx.readDraft()
	fx.opts = Options{
		Dir: dir, Target: fixtureTarget(), GitHub: func() (github.Client, error) { return client, nil }, IsTerminal: true, Action: "comment", Inline: "all",
		Now: func() time.Time { return fixtureNow },
		Getenv: func(key string) string {
			if key == "LOUPE_HOME" {
				return root
			}
			return ""
		},
	}
	fx.opts.Confirm = fx.confirmWith(true, nil)
	return fx
}

func (fx *fixture) confirmWith(answer bool, during func()) func(Preview) (Confirmation, error) {
	return fx.confirmMessage(answer, "", during)
}

// confirmMessage answers with the opening prose a human typed, which is what an attended review publishes.
func (fx *fixture) confirmMessage(answer bool, message string, during func()) func(Preview) (Confirmation, error) {
	return func(p Preview) (Confirmation, error) {
		fx.previews = append(fx.previews, p)
		if during != nil {
			during()
		}
		return Confirmation{Publish: answer, Message: message}, nil
	}
}

// asInstallation makes the fixture's own client report an installation token, so fx.gh still counts every request.
func (fx *fixture) asInstallation() {
	fx.t.Helper()
	client, err := fx.opts.GitHub()
	if err != nil {
		fx.t.Fatal(err)
	}
	fx.opts.GitHub = func() (github.Client, error) { return tokenKindClient{Client: client, kind: github.Installation}, nil }
}

func (fx *fixture) readDraft() []byte {
	fx.t.Helper()
	data, err := os.ReadFile(filepath.Join(fx.dir, "draft.json"))
	if err != nil {
		fx.t.Fatal(err)
	}
	return data
}

func (fx *fixture) run() (Receipt, error) {
	receipt, _, err := Run(context.Background(), fx.opts)
	return receipt, err
}

// noRecords fails if the run holds an attempt or a receipt.
func (fx *fixture) noRecords() {
	fx.t.Helper()
	for _, name := range []string{"attempt.json", "receipt.json"} {
		if fx.exists(name) {
			fx.t.Errorf("%s exists, want no record", name)
		}
	}
}

func (fx *fixture) exists(name string) bool {
	_, err := os.Stat(filepath.Join(fx.dir, name))
	return err == nil
}

// check asserts the create count, the only-write rule, and that draft.json is byte-identical to when the run was
// written.
func (fx *fixture) check(creates int) {
	fx.t.Helper()
	fx.checkWrites(creates, 0)
}

// checkWrites is check for a sticky round, which may edit a review instead of creating one.
func (fx *fixture) checkWrites(creates, updates int) {
	fx.t.Helper()
	if got := fx.gh.CreateCount(); got != creates {
		fx.t.Errorf("CreateCount %d, want %d", got, creates)
	}
	if got := fx.gh.UpdateCount(); got != updates {
		fx.t.Errorf("UpdateCount %d, want %d", got, updates)
	}
	assertOnlyCreateWrites(fx.t, fx.gh)
	if !bytes.Equal(fx.readDraft(), fx.draft) {
		fx.t.Error("draft.json changed")
	}
}

// The terminal check answers first, before the draft is read and when there is no client to ask about the token.
func TestRunRefusesTTYBeforeReadingDraftOrCredentials(t *testing.T) {
	fx := newRun(t, readyDraft())
	fx.opts.IsTerminal = false
	fx.opts.GitHub = func() (github.Client, error) { return nil, errors.New("no GitHub token found") }
	if err := os.WriteFile(filepath.Join(fx.dir, "draft.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := fx.run()
	wantRefusal(t, err, refusal.TTY)
}

func TestRunRefusesAtGatesWithoutConfirming(t *testing.T) {
	fx := newRun(t, readyDraft())
	fx.opts.IsTerminal = false
	_, err := fx.run()
	wantRefusal(t, err, refusal.TTY)
	if len(fx.gh.Requests()) != 0 {
		t.Fatalf("requests %+v", fx.gh.Requests())
	}

	fx.opts.IsTerminal = true
	fx.gh.SetHead("acme", "widgets", 42, "3333333333333333333333333333333333333333")
	_, err = fx.run()
	wantRefusal(t, err, refusal.HeadMoved, "loupe capture "+prLink)

	if len(fx.previews) != 0 || fx.exists("attempt.json") || fx.exists("receipt.json") {
		t.Fatalf("previews %d attempt %v receipt %v", len(fx.previews), fx.exists("attempt.json"), fx.exists("receipt.json"))
	}
	fx.check(0)
}

func TestRunRefusesMarkdownAndLimitBeforeConfirming(t *testing.T) {
	d := readyDraft()
	d.Findings[0].Body = "<script>x</script>"
	fx := newRun(t, d)
	_, err := fx.run()
	wantRefusal(t, err, refusal.Markdown, "loupe edit f-001 --from -")

	d = readyDraft()
	long := strings.Repeat(strings.Repeat("a", 99)+"\n", 600)
	d.Summary = long
	for _, i := range []int{0, 1, 4} {
		d.Findings[i].Body, d.Findings[i].SuggestedFix = long, long
	}
	limit := newRun(t, d)
	_, err = limit.run()
	wantRefusal(t, err, refusal.Markdown, "exclude a finding in loupe review or shorten bodies with loupe edit <id> --from -")

	if len(fx.previews)+len(limit.previews) != 0 || fx.exists("attempt.json") || limit.exists("attempt.json") {
		t.Fatal("confirmation shown or attempt written")
	}
	fx.check(0)
	limit.check(0)
}

// TestRunPublishesTheHumansMessage is FR-001 and FR-004: the review opens on what the human typed, the agent's
// summary is nowhere in it, and the bytes GitHub received are the bytes the confirmation last composed.
func TestRunPublishesTheHumansMessage(t *testing.T) {
	const message = "I read every one of these before sending them."
	fx := newRun(t, readyDraft())
	var approved Envelope
	fx.opts.Confirm = func(p Preview) (Confirmation, error) {
		fx.previews = append(fx.previews, p)
		env, _, err := p.Compose(message)
		if err != nil {
			t.Fatal(err)
		}
		approved = env
		return Confirmation{Publish: true, Message: message}, nil
	}
	receipt, err := fx.run()
	if err != nil {
		t.Fatal(err)
	}
	fx.check(1)
	if !strings.Contains(receipt.Envelope.Body, message) {
		t.Fatalf("the review does not open on the message:\n%s", receipt.Envelope.Body)
	}
	if strings.Contains(receipt.Envelope.Body, "Looks mostly fine.") {
		t.Fatalf("the draft summary reached an attended review:\n%s", receipt.Envelope.Body)
	}
	// The reconciliation marker included: a second composition minting its own id would make an interrupted publish
	// unreconcilable.
	if !reflect.DeepEqual(approved, receipt.Envelope) {
		t.Fatalf("what was approved is not what was sent:\n%s\n%s", approved.Body, receipt.Envelope.Body)
	}
	var posted string
	for _, r := range fx.gh.Requests() {
		if body, ok := r.Body.(map[string]any); r.Method == "POST" && ok {
			posted, _ = body["body"].(string)
		}
	}
	if posted != approved.Body {
		t.Fatalf("GitHub received a different body:\n%s", posted)
	}
}

// TestRunWithoutAMessagePublishes is FR-005 and FR-006: an empty message is the common case and refuses nothing,
// and the opening slot is simply left out.
func TestRunWithoutAMessagePublishes(t *testing.T) {
	fx := newRun(t, readyDraft())
	receipt, err := fx.run()
	if err != nil {
		t.Fatal(err)
	}
	fx.check(1)
	if strings.Contains(receipt.Envelope.Body, "Looks mostly fine.") {
		t.Fatalf("the draft summary reached an attended review:\n%s", receipt.Envelope.Body)
	}
	if first, _, _ := strings.Cut(receipt.Envelope.Body, "\n"); !strings.Contains(first, "blocking") {
		t.Fatalf("the body does not begin at the chips row: %q", first)
	}
}

// TestRunRefusesAReviewWithNothingInIt closes the hole the message opened in the empty gate: that gate reads the
// draft's summary, which an attended review does not post, so it passes a draft whose findings were all excluded.
// With no message there is then nothing to send (FR-006).
func TestRunRefusesAReviewWithNothingInIt(t *testing.T) {
	d := draft.NewEmpty()
	d.Version = 7
	d.Summary = "Nothing to flag."
	d.Findings = []draft.Finding{finding("f-001", "issue", false, nil)}
	d.Decisions["f-001"] = draft.Decision{FindingID: "f-001", Decision: draft.DecisionExcluded, FindingRev: 1, At: fixtureNow}

	fx := newRun(t, d)
	_, err := fx.run()
	wantRefusal(t, err, refusal.Empty, "write a message")
	fx.noRecords()
	fx.check(0)

	// The human's own words are enough to publish on: the review then says something the summary never did.
	typed := newRun(t, d)
	typed.opts.Confirm = typed.confirmMessage(true, "Nothing to flag; I read the diff.", nil)
	receipt, err := typed.run()
	if err != nil {
		t.Fatal(err)
	}
	typed.check(1)
	if !strings.Contains(receipt.Envelope.Body, "Nothing to flag; I read the diff.") {
		t.Fatalf("the review does not carry the message:\n%s", receipt.Envelope.Body)
	}
}

func TestRunDeclinedSendsAndWritesNothing(t *testing.T) {
	fx := newRun(t, readyDraft())
	fx.opts.Confirm = fx.confirmWith(false, nil)
	_, err := fx.run()
	if !errors.Is(err, ErrDeclined) {
		t.Fatalf("err %v", err)
	}
	if len(fx.previews) != 1 || fx.exists("attempt.json") || fx.exists("receipt.json") {
		t.Fatalf("previews %d attempt %v receipt %v", len(fx.previews), fx.exists("attempt.json"), fx.exists("receipt.json"))
	}
	fx.check(0)
}

func TestRunConfirmErrorSendsNothing(t *testing.T) {
	fx := newRun(t, readyDraft())
	boom := errors.New("terminal went away")
	fx.opts.Confirm = func(Preview) (Confirmation, error) { return Confirmation{Publish: true}, boom }
	if _, err := fx.run(); !errors.Is(err, boom) {
		t.Fatalf("err %v", err)
	}
	fx.check(0)
}

func TestRunRefusesDraftChangedDuringConfirmation(t *testing.T) {
	fx := newRun(t, readyDraft())
	fx.opts.Confirm = fx.confirmWith(true, func() {
		if _, err := draft.Mutate(fx.dir, "reply", nil, fx.opts.Getenv, func(d *draft.Draft) error { return nil }); err != nil {
			t.Error(err)
		}
	})
	_, err := fx.run()
	wantRefusal(t, err, refusal.Changed, "loupe review", "loupe publish")
	fx.noRecords()
	fx.draft = fx.readDraft()
	fx.check(0)
}

// Each change is written without advancing the version, so only the digest or the readiness check can notice it.
func TestRunRefusesDigestOrReadinessChangedDuringConfirmation(t *testing.T) {
	cases := map[string]func(d *draft.Draft){
		"digest": func(d *draft.Draft) { d.Findings[0].Body = "Rewritten while confirming." },
		"readiness": func(d *draft.Draft) {
			d.Notes = append(d.Notes, draft.Note{ID: "n-001", FindingID: "f-001", Body: "why?", At: fixtureNow, Status: draft.NoteOpen})
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			fx := newRun(t, readyDraft())
			fx.opts.Confirm = fx.confirmWith(true, func() {
				d, err := draft.Load(fx.dir)
				if err != nil {
					t.Fatal(err)
				}
				change(d)
				if err := run.WriteJSONAtomic(filepath.Join(fx.dir, "draft.json"), d); err != nil {
					t.Fatal(err)
				}
			})
			_, err := fx.run()
			wantRefusal(t, err, refusal.Changed, "loupe review")
			fx.noRecords()
			fx.draft = fx.readDraft()
			fx.check(0)
		})
	}
}

func TestRunRefusesViewerChangedDuringConfirmation(t *testing.T) {
	fx := newRun(t, readyDraft())
	fx.opts.Confirm = fx.confirmWith(true, func() { fx.gh.SetViewer("someone-else") })
	_, err := fx.run()
	msg := wantRefusal(t, err, refusal.Viewer, "loupe publish")
	if !strings.Contains(msg, "reviewer") || !strings.Contains(msg, "someone-else") {
		t.Fatalf("viewer message %q", msg)
	}
	fx.noRecords()
	fx.check(0)
}

func TestRunRefusesHeadMovedDuringConfirmation(t *testing.T) {
	fx := newRun(t, readyDraft())
	fx.opts.Confirm = fx.confirmWith(true, func() { fx.gh.SetHead("acme", "widgets", 42, "3333333333333333333333333333333333333333") })
	_, err := fx.run()
	wantRefusal(t, err, refusal.HeadMoved)
	if fx.exists("attempt.json") {
		t.Fatal("attempt written")
	}
	fx.check(0)
}

const (
	movedSHA = "4444444444444444444444444444444444444444"
	laterSHA = "5555555555555555555555555555555555555555"
)

// moveHead makes head the live head, which the pull request lists after the captured head and GitHub compares as the
// captured head plus commits changing files. The fake answers only refs qualified with the head repository, because
// GitHub answers bare fork shas with 404.
func (fx *fixture) moveHead(head string, commits int, files ...github.ComparedFile) {
	fx.t.Helper()
	fx.moveHeadIn("acme:widgets:", head, commits, files...)
}

func (fx *fixture) moveHeadIn(qualifier, head string, commits int, files ...github.ComparedFile) {
	fx.t.Helper()
	cmp := github.Comparison{Status: "ahead", AheadBy: commits, Files: files}
	for i := range commits {
		cmp.Commits = append(cmp.Commits, github.Commit{SHA: fmt.Sprintf("%02d%038d", i+1, 0), Message: fmt.Sprintf("commit %d\n\nbody", i+1)})
	}
	fx.gh.SetComparison("acme", "widgets", qualifier+headSHA, qualifier+head, cmp)
	fx.gh.SetCommits("acme", "widgets", 42, append([]github.Commit{{SHA: headSHA, Message: "captured"}}, cmp.Commits...)...)
	fx.gh.SetHead("acme", "widgets", 42, head)
}

// fillCommits lists n commits on the pull request, none of them the captured head.
func (fx *fixture) fillCommits(n int) {
	fx.t.Helper()
	commits := make([]github.Commit, n)
	for i := range commits {
		commits[i] = github.Commit{SHA: fmt.Sprintf("c%039d", i), Message: fmt.Sprintf("commit %d", i)}
	}
	fx.gh.SetCommits("acme", "widgets", 42, commits...)
}

// compared reports whether publish called the compare API.
func (fx *fixture) compared() bool {
	for _, r := range fx.gh.Requests() {
		if strings.HasPrefix(r.Path, "/repos/acme/widgets/compare/") {
			return true
		}
	}
	return false
}

func TestRunPublishesAtCapturedHeadWhenHeadMovedForward(t *testing.T) {
	fx := newRun(t, readyDraft())
	fx.moveHead(movedSHA, 23, github.ComparedFile{Filename: "z.go"}, github.ComparedFile{Filename: "b.go", PreviousFilename: "a.go"})
	if _, err := fx.run(); err != nil {
		t.Fatal(err)
	}
	if len(fx.previews) != 1 || fx.previews[0].HeadMoved == nil {
		t.Fatalf("previews %+v", fx.previews)
	}
	moved := *fx.previews[0].HeadMoved
	if moved.Captured != headSHA || moved.Live != movedSHA || moved.AheadBy != 23 || moved.FilesTruncated {
		t.Errorf("moved %+v", moved)
	}
	// The newest commits are kept, since a base-branch merge can fill the list with older base commits.
	if len(moved.Commits) != 20 || moved.Commits[0] != (MovedCommit{SHA: "0400000", Subject: "commit 4"}) ||
		moved.Commits[19] != (MovedCommit{SHA: "2300000", Subject: "commit 23"}) {
		t.Errorf("commits %+v", moved.Commits)
	}
	// f-003 is excluded, f-004 withdrawn and f-005 general, so none of them is shown as touched.
	if !reflect.DeepEqual(moved.Touched, []string{"f-001", "f-002"}) {
		t.Errorf("touched %v", moved.Touched)
	}
	fx.check(1)
	for _, r := range fx.gh.Requests() {
		if body, ok := r.Body.(map[string]any); r.Method == "POST" && (!ok || body["commit_id"] != headSHA) {
			t.Errorf("review sent at %v, want the captured head", r.Body)
		}
	}
}

func TestRunComparesForkHeadInItsOwnRepository(t *testing.T) {
	fx := newRun(t, readyDraft())
	pr := github.PullRequest{Number: 42, URL: prLink, Title: "Add widgets", State: "open", Author: "author", BaseRef: "main",
		BaseSHA: "2222222222222222222222222222222222222222", HeadSHA: headSHA, HeadOwner: "forker", HeadRepo: "widgets-fork"}
	fx.gh.SetPR("acme", "widgets", pr)
	fx.moveHeadIn("forker:widgets-fork:", movedSHA, 1, github.ComparedFile{Filename: "a.go"})
	if _, err := fx.run(); err != nil {
		t.Fatal(err)
	}
	if moved := fx.previews[0].HeadMoved; moved == nil || moved.Live != movedSHA {
		t.Fatalf("moved %+v", moved)
	}
	fx.check(1)
}

func TestRunHeadMovedMarksTruncatedFileList(t *testing.T) {
	fx := newRun(t, readyDraft())
	files := make([]github.ComparedFile, 300)
	for i := range files {
		files[i] = github.ComparedFile{Filename: fmt.Sprintf("f%03d.go", i)}
	}
	fx.moveHead(movedSHA, 1, files...)
	fx.opts.Confirm = fx.confirmWith(false, nil)
	if _, err := fx.run(); !errors.Is(err, ErrDeclined) {
		t.Fatalf("got %v", err)
	}
	if moved := fx.previews[0].HeadMoved; moved == nil || !moved.FilesTruncated || len(moved.Touched) != 0 || moved.Files != 300 {
		t.Fatalf("moved %+v", moved)
	}
}

// specs/056-approve-moved-head FR-005: the confirmation shows the push's size, summed over the compared files.
func TestRunHeadMovedSumsTheComparedFiles(t *testing.T) {
	fx := newRun(t, readyDraft())
	fx.moveHead(movedSHA, 2, github.ComparedFile{Filename: "a.go", Additions: 40, Deletions: 5},
		github.ComparedFile{Filename: "new.go", PreviousFilename: "old.go"}, github.ComparedFile{Filename: "z.go", Additions: 2, Deletions: 2})
	fx.opts.Confirm = fx.confirmWith(false, nil)
	if _, err := fx.run(); !errors.Is(err, ErrDeclined) {
		t.Fatalf("got %v", err)
	}
	moved := fx.previews[0].HeadMoved
	if moved == nil || moved.Files != 3 || moved.Additions != 42 || moved.Deletions != 7 || moved.FilesTruncated {
		t.Fatalf("moved %+v", moved)
	}
}

// A captured commit missing from the list is compared, since the list also leaves out commits the base branch holds.
func TestRunRefusesWhenCapturedHeadLeftHistory(t *testing.T) {
	for _, unattended := range []bool{false, true} {
		for _, status := range []string{"diverged", "behind", "not found", "forbidden"} {
			t.Run(fmt.Sprintf("unattended=%v/%s", unattended, status), func(t *testing.T) {
				fx := newRun(t, readyDraft())
				if unattended {
					fx = newUnattendedRun(t, readyDraft())
				}
				// A pipeline's run has no human decisions to carry.
				recapture := "loupe capture " + prLink + " --carry"
				if unattended {
					recapture = "loupe capture " + prLink + ","
				}
				fx.gh.SetHead("acme", "widgets", 42, movedSHA)
				fx.fillCommits(3)
				switch status {
				case "forbidden":
					fx.gh.Fail("GET", "/repos/acme/widgets/compare/acme:widgets:"+headSHA+"...acme:widgets:"+movedSHA, http.StatusForbidden)
				case "not found":
				default:
					fx.gh.SetComparison("acme", "widgets", "acme:widgets:"+headSHA, "acme:widgets:"+movedSHA, github.Comparison{Status: status, AheadBy: 1})
				}
				_, err := fx.run()
				if status == "forbidden" {
					msg := wantRefusal(t, err, refusal.HeadMoved, recapture, "contents: read")
					if !strings.Contains(msg, "HTTP 403") {
						t.Errorf("message %q", msg)
					}
				} else if msg := wantRefusal(t, err, refusal.HeadMoved, strings.TrimSuffix(recapture, ",")); !strings.Contains(msg, "no longer in the pull request's history") {
					t.Errorf("message %q", msg)
				}
				if !fx.compared() {
					t.Error("compare not called for a missing captured commit")
				}
				if len(fx.previews) != 0 {
					t.Error("confirmation shown")
				}
				fx.check(0)
			})
		}
	}
}

// A stacked pull request's base can take the captured commit in, which drops it from the list while the head only
// gained commits.
func TestRunPublishesWhenBaseTookCapturedCommitIn(t *testing.T) {
	for _, unattended := range []bool{false, true} {
		t.Run(fmt.Sprintf("unattended=%v", unattended), func(t *testing.T) {
			fx := newRun(t, readyDraft())
			if unattended {
				fx = newUnattendedRun(t, readyDraft())
			}
			fx.gh.SetHead("acme", "widgets", 42, movedSHA)
			// Two listed commits, so a preview built from the list would say 2.
			fx.gh.SetCommits("acme", "widgets", 42, github.Commit{SHA: laterSHA}, github.Commit{SHA: movedSHA, Message: "gained"})
			fx.gh.SetComparison("acme", "widgets", "acme:widgets:"+headSHA, "acme:widgets:"+movedSHA, github.Comparison{Status: "ahead", AheadBy: 1,
				Commits: []github.Commit{{SHA: movedSHA, Message: "gained"}}, Files: []github.ComparedFile{{Filename: "a.go"}}})
			if _, err := fx.run(); err != nil {
				t.Fatal(err)
			}
			if !unattended {
				if len(fx.previews) != 1 || fx.previews[0].HeadMoved == nil || fx.previews[0].HeadMoved.AheadBy != 1 {
					t.Fatalf("previews %+v", fx.previews)
				}
			}
			fx.check(1)
		})
	}
}

// The list does not hold the captured commit, so only compare can count what an approval would cover.
func TestRunPublishesApproveWhenBaseTookCapturedCommitIn(t *testing.T) {
	d := readyDraft()
	d.Findings[0].Blocking = false
	fx := newRun(t, d)
	fx.opts.Action = "approve"
	fx.gh.SetHead("acme", "widgets", 42, movedSHA)
	// Three listed commits, so a count from the list would say 3.
	fx.gh.SetCommits("acme", "widgets", 42, github.Commit{SHA: "3333333333333333333333333333333333333333"}, github.Commit{SHA: laterSHA}, github.Commit{SHA: movedSHA})
	fx.gh.SetComparison("acme", "widgets", "acme:widgets:"+headSHA, "acme:widgets:"+movedSHA, github.Comparison{Status: "ahead", AheadBy: 2})
	if _, err := fx.run(); err != nil {
		t.Fatal(err)
	}
	if len(fx.previews) != 1 || fx.previews[0].HeadMoved == nil || fx.previews[0].HeadMoved.AheadBy != 2 {
		t.Fatalf("previews %+v", fx.previews)
	}
	fx.check(1)
	wantApprovedAtCapturedHead(t, fx)
}

// At GitHub's cap the list may have stopped before the captured commit, so compare decides.
func TestRunComparesWhenCommitListIsAtCap(t *testing.T) {
	for _, status := range []string{"ahead", "diverged", "behind", "not found"} {
		t.Run(status, func(t *testing.T) {
			fx := newUnattendedRun(t, readyDraft())
			fx.gh.SetHead("acme", "widgets", 42, movedSHA)
			fx.fillCommits(prCommitCap + 5)
			if status != "not found" {
				fx.gh.SetComparison("acme", "widgets", "acme:widgets:"+headSHA, "acme:widgets:"+movedSHA, github.Comparison{Status: status, AheadBy: 300})
			}
			_, err := fx.run()
			if !fx.compared() {
				t.Error("compare not called at the cap")
			}
			if status == "ahead" {
				if err != nil {
					t.Fatal(err)
				}
				fx.check(1)
				return
			}
			wantRefusal(t, err, refusal.HeadMoved, "loupe capture "+prLink)
			fx.check(0)
		})
	}
}

// A list at the cap can stop between the captured commit and the head, so only compare can count what an approval
// would cover.
func TestRunCountsFromCompareWhenCapturedCommitIsListedAtCap(t *testing.T) {
	d := readyDraft()
	d.Findings[0].Blocking = false
	fx := newRun(t, d)
	fx.opts.Action = "approve"
	fx.gh.SetHead("acme", "widgets", 42, movedSHA)
	commits := make([]github.Commit, prCommitCap)
	for i := range commits {
		commits[i] = github.Commit{SHA: fmt.Sprintf("c%039d", i)}
	}
	commits[200] = github.Commit{SHA: headSHA}
	fx.gh.SetCommits("acme", "widgets", 42, commits...)
	fx.gh.SetComparison("acme", "widgets", "acme:widgets:"+headSHA, "acme:widgets:"+movedSHA, github.Comparison{Status: "ahead", AheadBy: 99})
	if _, err := fx.run(); err != nil {
		t.Fatal(err)
	}
	if moved := fx.previews[0].HeadMoved; moved == nil || moved.AheadBy != 99 {
		t.Fatalf("moved %+v", moved)
	}
	fx.check(1)
}

// The list and compare disagree only if GitHub does, and a compare that is not ahead refuses as a left history.
func TestRunRefusesWhenListedHeadDoesNotCompareAhead(t *testing.T) {
	for _, status := range []string{"diverged", "behind", "not found"} {
		t.Run(status, func(t *testing.T) {
			fx := newRun(t, readyDraft())
			fx.gh.SetHead("acme", "widgets", 42, movedSHA)
			fx.gh.SetCommits("acme", "widgets", 42, github.Commit{SHA: headSHA}, github.Commit{SHA: movedSHA})
			if status != "not found" {
				fx.gh.SetComparison("acme", "widgets", "acme:widgets:"+headSHA, "acme:widgets:"+movedSHA, github.Comparison{Status: status, AheadBy: 1})
			}
			_, err := fx.run()
			wantRefusal(t, err, refusal.HeadMoved, "loupe capture "+prLink)
			if !fx.compared() {
				t.Error("an attended run compares a listed head")
			}
			if len(fx.previews) != 0 {
				t.Error("confirmation shown")
			}
			fx.check(0)
		})
	}
}

func TestRunUnattendedPublishesWhenHeadGainedCommitsWithoutCompare(t *testing.T) {
	fx := newUnattendedRun(t, readyDraft())
	fx.moveHead(movedSHA, 2, github.ComparedFile{Filename: "a.go"})
	// A token narrowed to pull-requests: write gets 403 from compare.
	fx.gh.Fail("GET", "/repos/acme/widgets/compare/acme:widgets:"+headSHA+"...acme:widgets:"+movedSHA, http.StatusForbidden)
	if _, err := fx.run(); err != nil {
		t.Fatal(err)
	}
	if fx.compared() {
		t.Error("compare called although the commit list answered")
	}
	fx.check(1)
}

func TestRunNamesContentsPermissionWhenCompareIsForbidden(t *testing.T) {
	comparePath := "/repos/acme/widgets/compare/acme:widgets:" + headSHA + "...acme:widgets:" + movedSHA
	cases := []struct {
		name  string
		setup func(t *testing.T) *fixture
	}{
		{"unattended at the cap", func(t *testing.T) *fixture {
			fx := newUnattendedRun(t, readyDraft())
			fx.gh.SetHead("acme", "widgets", 42, movedSHA)
			fx.fillCommits(prCommitCap)
			return fx
		}},
		{"attended confirmation", func(t *testing.T) *fixture {
			fx := newRun(t, readyDraft())
			fx.moveHead(movedSHA, 1, github.ComparedFile{Filename: "a.go"})
			return fx
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fx := c.setup(t)
			fx.gh.Fail("GET", comparePath, http.StatusForbidden)
			_, err := fx.run()
			msg := wantRefusal(t, err, refusal.GitHub, "contents: read", "loupe capture "+prLink)
			if !strings.Contains(msg, "HTTP 403") || !strings.Contains(msg, "contents: read") {
				t.Errorf("message %q", msg)
			}
			if len(fx.previews) != 0 {
				t.Error("confirmation shown")
			}
			fx.check(0)
		})
	}
}

// specs/056-approve-moved-head FR-001, FR-004: an attended approve at a moved head confirms and is sent at the
// captured commit, as comment and request-changes are.
func TestRunPublishesApproveAtMovedHead(t *testing.T) {
	for _, commits := range []int{1, 2} {
		t.Run(fmt.Sprint(commits), func(t *testing.T) {
			d := readyDraft()
			d.Findings[0].Blocking = false
			fx := newRun(t, d)
			fx.opts.Action = "approve"
			fx.moveHead(movedSHA, commits, github.ComparedFile{Filename: "a.go", Additions: 3, Deletions: 1})
			if _, err := fx.run(); err != nil {
				t.Fatal(err)
			}
			if len(fx.previews) != 1 || fx.previews[0].HeadMoved == nil || fx.previews[0].HeadMoved.AheadBy != commits {
				t.Fatalf("previews %+v", fx.previews)
			}
			if !fx.compared() {
				t.Error("the attended confirmation reads the files the commits changed")
			}
			fx.check(1)
			wantApprovedAtCapturedHead(t, fx)
		})
	}
}

// specs/056-approve-moved-head FR-003: a moved head no longer refuses approve first, so the blocking gate must still.
func TestRunRefusesBlockingApproveAtMovedHead(t *testing.T) {
	fx := newRun(t, readyDraft())
	fx.opts.Action = "approve"
	fx.moveHead(movedSHA, 1, github.ComparedFile{Filename: "a.go"})
	_, err := fx.run()
	wantRefusal(t, err, refusal.Blocking, "--action comment")
	if len(fx.previews) != 0 {
		t.Error("confirmation shown")
	}
	fx.check(0)
}

// wantApprovedAtCapturedHead checks that the one review sent is an approval pinned to the captured commit.
func wantApprovedAtCapturedHead(t *testing.T, fx *fixture) {
	t.Helper()
	for _, r := range fx.gh.Requests() {
		if r.Method != "POST" {
			continue
		}
		if body, ok := r.Body.(map[string]any); !ok || body["event"] != "APPROVE" || body["commit_id"] != headSHA {
			t.Errorf("review sent %v, want APPROVE at the captured head", r.Body)
		}
	}
}

func TestRunRefusesAGitHubFailureWhileReadingTheMovedHead(t *testing.T) {
	comparePath := "/repos/acme/widgets/compare/acme:widgets:" + headSHA + "...acme:widgets:" + movedSHA
	for _, path := range []string{"/repos/acme/widgets/pulls/42/commits", comparePath} {
		t.Run(path, func(t *testing.T) {
			fx := newRun(t, readyDraft())
			fx.moveHead(movedSHA, 1, github.ComparedFile{Filename: "a.go"})
			fx.gh.Fail("GET", path, http.StatusInternalServerError)
			_, err := fx.run()
			wantReadRefusal(t, err, http.StatusInternalServerError)
			if len(fx.previews) != 0 {
				t.Error("confirmation shown")
			}
			fx.check(0)
		})
	}
}

// The second move is itself ahead, so only comparing against the head the confirmation showed catches it.
func TestRunRefusesHeadMovedAgainDuringConfirmation(t *testing.T) {
	fx := newRun(t, readyDraft())
	fx.moveHead(movedSHA, 1, github.ComparedFile{Filename: "a.go"})
	fx.opts.Confirm = fx.confirmWith(true, func() { fx.moveHead(laterSHA, 2, github.ComparedFile{Filename: "a.go"}) })
	_, err := fx.run()
	msg := wantRefusal(t, err, refusal.HeadMoved, "loupe publish")
	if !strings.Contains(msg, laterSHA) {
		t.Errorf("message %q", msg)
	}
	if fx.exists("attempt.json") {
		t.Fatal("attempt written")
	}
	fx.check(0)
}

func TestRunUnmovedHeadDoesNotCompare(t *testing.T) {
	fx := newRun(t, readyDraft())
	if _, err := fx.run(); err != nil {
		t.Fatal(err)
	}
	if fx.previews[0].HeadMoved != nil {
		t.Errorf("moved %+v", fx.previews[0].HeadMoved)
	}
	for _, r := range fx.gh.Requests() {
		if strings.Contains(r.Path, "/compare/") {
			t.Errorf("compared at an unmoved head: %s", r.Path)
		}
	}
}

// A record written from inside Confirm stands in for a second publisher that passed the first check while the lock
// was released.
func TestRunRefusesRecordAppearedDuringConfirmation(t *testing.T) {
	for _, name := range []string{"receipt.json", "attempt.json"} {
		t.Run(name, func(t *testing.T) {
			fx := newRun(t, readyDraft())
			env, err := Build(buildInput(fixtureTarget(), readyDraft(), "comment", "all", false))
			if err != nil {
				t.Fatal(err)
			}
			fx.opts.Confirm = fx.confirmWith(true, func() {
				var err error
				if name == "receipt.json" {
					err = SaveReceipt(fx.dir, &Receipt{Schema: RecordSchema, ReviewID: 1, ReviewURL: prLink + "#pullrequestreview-1", Action: "comment", PostedAt: fixtureNow, Envelope: env})
				} else {
					err = SaveAttempt(fx.dir, &Attempt{Schema: RecordSchema, State: StateInFlight, StartedAt: fixtureNow, UpdatedAt: fixtureNow, Envelope: env})
				}
				if err != nil {
					t.Error(err)
				}
			})
			_, err = fx.run()
			wantRefusal(t, err, refusal.Attempt, "loupe publish")
			if name == "receipt.json" {
				if r, found, err := LoadReceipt(fx.dir); err != nil || !found || r.ReviewID != 1 {
					t.Fatalf("receipt %+v found %v err %v", r, found, err)
				}
			} else if a, found, err := LoadAttempt(fx.dir); err != nil || !found || a.Confirmed.Version != 0 {
				t.Fatalf("attempt was overwritten: %+v found %v err %v", a, found, err)
			}
			fx.check(0)
		})
	}
}

func TestRunPublishesOnceThenReplays(t *testing.T) {
	fx := newRun(t, readyDraft())
	fx.opts.Action = "request-changes"
	receipt, replayed, err := Run(context.Background(), fx.opts)
	if err != nil || replayed {
		t.Fatalf("replayed %v err %v", replayed, err)
	}
	fx.check(1)
	if len(fx.previews) != 1 {
		t.Fatalf("previews %d", len(fx.previews))
	}
	p := fx.previews[0]
	d := readyDraft()
	if p.Version != 7 || p.Digest != draft.Digest(d) || !reflect.DeepEqual(p.Dispositions, draft.Dispositions(d)) {
		t.Fatalf("preview %+v", p)
	}

	var post *fakegh.Request
	for _, r := range fx.gh.Requests() {
		if r.Method == "POST" {
			post = &r
		}
	}
	body, _ := post.Body.(map[string]any)
	comments, _ := body["comments"].([]any)
	if body["commit_id"] != headSHA || body["event"] != "REQUEST_CHANGES" || body["body"] != p.Body || len(comments) != 2 {
		t.Fatalf("POST body %v", body)
	}
	ranged, _ := comments[1].(map[string]any)
	if ranged["path"] != "a.go" || ranged["line"] != float64(12) || ranged["start_line"] != float64(10) || ranged["side"] != "RIGHT" ||
		ranged["start_side"] != "RIGHT" || ranged["body"] != p.Comments[1].Body {
		t.Fatalf("comment %v", ranged)
	}
	assertOnlyAccepted(t, mustJSON(t, post.Body))
	if !strings.Contains(p.EnvelopeJSON, `"publicationId": "`+receipt.Envelope.PublicationID+`"`) {
		t.Fatalf("preview JSON is not the sent envelope:\n%s", p.EnvelopeJSON)
	}

	if fx.exists("attempt.json") {
		t.Fatal("attempt.json remains")
	}
	saved, found, err := LoadReceipt(fx.dir)
	if err != nil || !found || !reflect.DeepEqual(saved, receipt) {
		t.Fatalf("receipt %+v found %v err %v", saved, found, err)
	}
	if receipt.ReviewID == 0 || !strings.HasPrefix(receipt.ReviewURL, prLink+"#pullrequestreview-") || receipt.Action != "request-changes" ||
		!receipt.PostedAt.Equal(fixtureNow) || receipt.Envelope.Body != p.Body {
		t.Fatalf("receipt %+v", receipt)
	}
	assertOnlyAccepted(t, mustJSON(t, receipt))

	requests := len(fx.gh.Requests())
	fx.opts.IsTerminal = false
	fx.opts.GitHub = func() (github.Client, error) { return nil, errors.New("no GitHub credentials") }
	again, replayed, err := Run(context.Background(), fx.opts)
	if err != nil || !replayed || !reflect.DeepEqual(again, receipt) {
		t.Fatalf("replay %+v replayed %v err %v", again, replayed, err)
	}
	if len(fx.gh.Requests()) != requests || len(fx.previews) != 1 {
		t.Fatalf("replay contacted GitHub or confirmed: %d requests, %d previews", len(fx.gh.Requests())-requests, len(fx.previews))
	}
	fx.check(1)
}

// newUnattendedRun is newRun for the unattended path: an installation-token client, no terminal, and a Confirm that
// fails the test if it is ever called.
func newUnattendedRun(t *testing.T, d *draft.Draft) *fixture {
	t.Helper()
	fx := newRun(t, d)
	fx.opts.IsTerminal = false
	fx.opts.Unattended = true
	// An installation-captured run.
	fx.opts.Target.Viewer = ""
	fx.asInstallation()
	fx.opts.Confirm = func(Preview) (Confirmation, error) {
		t.Fatal("Confirm must not be called when unattended")
		return Confirmation{}, nil
	}
	return fx
}

func TestRunUnattendedSendsWithoutConfirmViewerOrRecheckThenReplays(t *testing.T) {
	d := readyDraft()
	delete(d.Decisions, "f-002")
	fx := newUnattendedRun(t, d)
	receipt, replayed, err := Run(context.Background(), fx.opts)
	if err != nil || replayed {
		t.Fatalf("replayed %v err %v", replayed, err)
	}
	fx.check(1)
	if len(fx.previews) != 0 {
		t.Fatalf("Confirm must not be called, previews %d", len(fx.previews))
	}
	var post fakegh.Request
	sent := false
	for _, r := range fx.gh.Requests() {
		if r.Path == "/user" {
			t.Fatalf("Viewer must not be called: %+v", r)
		}
		if r.Method == "POST" {
			post, sent = r, true
		}
	}
	if !sent {
		t.Fatal("no review request sent")
	}
	body, _ := post.Body.(map[string]any)
	if body["event"] != "COMMENT" {
		t.Fatalf("event %v, want COMMENT", body["event"])
	}
	if !strings.Contains(fmt.Sprint(body["body"]), "f-002") {
		t.Fatalf("pending finding f-002 must be in the body: %v", body["body"])
	}
	saved, found, err := LoadReceipt(fx.dir)
	if err != nil || !found || !reflect.DeepEqual(saved, receipt) {
		t.Fatalf("receipt %+v found %v err %v", saved, found, err)
	}

	requests := len(fx.gh.Requests())
	again, replayed, err := Run(context.Background(), fx.opts)
	if err != nil || !replayed || !reflect.DeepEqual(again, receipt) {
		t.Fatalf("replay %+v replayed %v err %v", again, replayed, err)
	}
	if len(fx.gh.Requests()) != requests {
		t.Fatalf("replay contacted GitHub")
	}
	fx.check(1)
}

func TestRunDefinite4xxRemovesAttempt(t *testing.T) {
	fx := newRun(t, readyDraft())
	fx.gh.QueueCreate(fakegh.Reject422("Unprocessable: line must be part of the diff"))
	_, err := fx.run()
	msg := wantRefusal(t, err, refusal.GitHub)
	if !strings.Contains(msg, "line must be part of the diff") {
		t.Fatalf("message %q", msg)
	}
	fx.noRecords()
	fx.check(1)
}

func TestRunAmbiguousOutcomeKeepsUnknownAttempt(t *testing.T) {
	fx := newRun(t, readyDraft())
	fx.gh.QueueCreate(fakegh.ServerErrorDrop())
	_, err := fx.run()
	wantRefusal(t, err, refusal.Attempt, prLink, "--retry-unknown")
	a, found, loadErr := LoadAttempt(fx.dir)
	if loadErr != nil || !found || a.State != StateUnknown || a.LastError == "" || a.Envelope.CommitID != headSHA ||
		a.Confirmed.Version != 7 || a.Confirmed.Dispositions["f-003"] != draft.DispositionExcluded {
		t.Fatalf("attempt %+v found %v err %v", a, found, loadErr)
	}
	if fx.exists("receipt.json") {
		t.Fatal("receipt written")
	}

	_, err = fx.run()
	wantRefusal(t, err, refusal.Attempt, prLink, "--retry-unknown")
	if len(fx.previews) != 1 {
		t.Fatalf("previews %d", len(fx.previews))
	}
	fx.check(1)
}

func TestRunWritesInFlightAttemptBeforeSending(t *testing.T) {
	fx := newRun(t, readyDraft())
	marker := regexp.MustCompile(`<!-- loupe digest=[0-9a-f]+ publication=([0-9a-f-]+) -->`)
	seen := false
	fx.gh.OnCreate(func(r *http.Request) {
		seen = true
		var body struct {
			Body string `json:"body"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
			return
		}
		m := marker.FindStringSubmatch(body.Body)
		if m == nil {
			t.Errorf("request body has no publication marker:\n%s", body.Body)
			return
		}
		a, found, err := LoadAttempt(fx.dir)
		if err != nil || !found || a.State != StateInFlight || a.Envelope.PublicationID != m[1] {
			t.Errorf("attempt at send time %+v found %v err %v, marker publication %s", a, found, err, m[1])
		}
	})
	if _, err := fx.run(); err != nil {
		t.Fatal(err)
	}
	if !seen {
		t.Fatal("the create hook did not run")
	}
	fx.check(1)
}

func TestRunReceiptWriteFailureKeepsReviewIdentity(t *testing.T) {
	for _, attemptFails := range []bool{false, true} {
		t.Run(fmt.Sprintf("attempt update fails %v", attemptFails), func(t *testing.T) {
			fx := newRun(t, readyDraft())
			fx.gh.OnCreate(func(*http.Request) {
				// A directory in place of a record makes the rename onto it fail.
				names := []string{"receipt.json"}
				if attemptFails {
					if err := os.Remove(filepath.Join(fx.dir, "attempt.json")); err != nil {
						t.Error(err)
					}
					names = append(names, "attempt.json")
				}
				for _, name := range names {
					if err := os.Mkdir(filepath.Join(fx.dir, name), 0o755); err != nil {
						t.Error(err)
					}
				}
			})
			_, err := fx.run()
			reviewURL := prLink + "#pullrequestreview-1001"
			msg := wantRefusal(t, err, refusal.Record, "inspect "+reviewURL+"; the review was posted")
			want := "review 1001 was created at " + reviewURL + " but receipt.json could not be written: "
			if !strings.HasPrefix(msg, want) {
				t.Fatalf("message %q, want prefix %q", msg, want)
			}
			if attemptFails {
				if !strings.Contains(msg, "attempt.json") {
					t.Fatalf("message lacks the attempt error: %q", msg)
				}
			} else {
				a, found, loadErr := LoadAttempt(fx.dir)
				if loadErr != nil || !found || a.LastError != msg {
					t.Fatalf("attempt %+v found %v err %v, want lastError %q", a, found, loadErr, msg)
				}
			}
			fx.check(1)
		})
	}
}

func TestRunHoldsSignalsFromAttemptToOutcome(t *testing.T) {
	fx := newRun(t, readyDraft())
	holds, releases := 0, 0
	fx.opts.HoldSignals = func(signals []os.Signal) func() {
		holds++
		if !reflect.DeepEqual(signals, []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}) {
			t.Errorf("held signals %v", signals)
		}
		if fx.exists("attempt.json") || fx.gh.CreateCount() != 0 {
			t.Error("signals were held after the attempt was written or the review was sent")
		}
		return func() {
			releases++
			if !fx.exists("receipt.json") || fx.exists("attempt.json") {
				t.Error("signals were released before the outcome was recorded")
			}
		}
	}
	if _, err := fx.run(); err != nil {
		t.Fatal(err)
	}
	if holds != 1 || releases != 1 {
		t.Fatalf("holds %d releases %d", holds, releases)
	}

	declined := newRun(t, readyDraft())
	declined.opts.Confirm = declined.confirmWith(false, nil)
	declined.opts.HoldSignals = func([]os.Signal) func() {
		t.Error("signals were held for a declined publish")
		return func() {}
	}
	if _, err := declined.run(); !errors.Is(err, ErrDeclined) {
		t.Fatalf("err %v", err)
	}
	fx.check(1)
}

// saveMarkedAttempt stores an attempt in state for the ready draft, and returns it.
func (fx *fixture) saveMarkedAttempt(state string) Attempt {
	fx.t.Helper()
	env, err := Build(buildInput(fixtureTarget(), readyDraft(), "comment", "all", false))
	if err != nil {
		fx.t.Fatal(err)
	}
	a := Attempt{Schema: RecordSchema, State: state, StartedAt: fixtureNow, UpdatedAt: fixtureNow, Envelope: env}
	if err := SaveAttempt(fx.dir, &a); err != nil {
		fx.t.Fatal(err)
	}
	return a
}

func TestRunReconcilesInFlightAttemptWithoutTerminal(t *testing.T) {
	fx := newRun(t, readyDraft())
	a := fx.saveMarkedAttempt(StateInFlight)
	fx.gh.AddReview("acme", "widgets", 42, github.Review{User: "reviewer", CommitID: headSHA, State: "COMMENTED", Body: a.Envelope.Body})
	fx.opts.IsTerminal = false
	receipt, replayed, err := Run(context.Background(), fx.opts)
	if err != nil || !replayed || receipt.ReviewID != 1001 || !reflect.DeepEqual(receipt.Envelope, a.Envelope) {
		t.Fatalf("receipt %+v replayed %v err %v", receipt, replayed, err)
	}
	if saved, found, err := LoadReceipt(fx.dir); err != nil || !found || !reflect.DeepEqual(saved, receipt) {
		t.Fatalf("saved %+v found %v err %v", saved, found, err)
	}
	if fx.exists("attempt.json") || len(fx.previews) != 0 {
		t.Fatal("attempt remains or confirmation shown")
	}
	fx.check(0)
}

func TestRunReconcileListFailureKeepsAttempt(t *testing.T) {
	fx := newRun(t, readyDraft())
	a := fx.saveMarkedAttempt(StateUnknown)
	fx.gh.Fail("GET", "/repos/acme/widgets/pulls/42/reviews", 503)
	fx.opts.RetryUnknown = true
	_, err := fx.run()
	wantRefusal(t, err, refusal.GitHub)
	if saved, found, err := LoadAttempt(fx.dir); err != nil || !found || !reflect.DeepEqual(saved, a) {
		t.Fatalf("attempt %+v found %v err %v", saved, found, err)
	}
	if len(fx.previews) != 0 {
		t.Fatal("confirmation shown")
	}
	fx.check(0)
}

func TestRunNoMatchMarksInFlightUnknown(t *testing.T) {
	fx := newRun(t, readyDraft())
	fx.saveMarkedAttempt(StateInFlight)
	_, err := fx.run()
	wantRefusal(t, err, refusal.Attempt, prLink, "--retry-unknown")
	if a, found, err := LoadAttempt(fx.dir); err != nil || !found || a.State != StateUnknown {
		t.Fatalf("attempt %+v found %v err %v", a, found, err)
	}
	fx.check(0)
}

func TestRunRetryUnknownRefusesWhenRecordsChangeDuringConfirmation(t *testing.T) {
	changes := map[string]func(fx *fixture){
		"receipt appeared": func(fx *fixture) {
			env, _ := Build(buildInput(fixtureTarget(), readyDraft(), "comment", "all", false))
			if err := SaveReceipt(fx.dir, &Receipt{Schema: RecordSchema, ReviewID: 1, ReviewURL: prLink + "#pullrequestreview-1", Action: "comment", PostedAt: fixtureNow, Envelope: env}); err != nil {
				fx.t.Error(err)
			}
		},
		"attempt replaced": func(fx *fixture) { fx.saveMarkedAttempt(StateUnknown) },
		"attempt in flight": func(fx *fixture) {
			a, _, _ := LoadAttempt(fx.dir)
			a.State = StateInFlight
			if err := SaveAttempt(fx.dir, &a); err != nil {
				fx.t.Error(err)
			}
		},
		"attempt removed": func(fx *fixture) {
			if err := DeleteAttempt(fx.dir); err != nil {
				fx.t.Error(err)
			}
		},
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			fx := newRun(t, readyDraft())
			fx.saveMarkedAttempt(StateUnknown)
			fx.opts.RetryUnknown = true
			fx.opts.Confirm = fx.confirmWith(true, func() { change(fx) })
			_, err := fx.run()
			wantRefusal(t, err, refusal.Attempt, "loupe publish")
			if len(fx.previews) != 1 {
				t.Fatalf("previews %d", len(fx.previews))
			}
			fx.check(0)
		})
	}
}

func TestRunRetryUnknownSendsNewPublication(t *testing.T) {
	fx := newRun(t, readyDraft())
	old := fx.saveMarkedAttempt(StateUnknown)
	fx.opts.RetryUnknown = true
	var atSend Attempt
	fx.gh.OnCreate(func(*http.Request) {
		atSend, _, _ = LoadAttempt(fx.dir)
	})
	receipt, replayed, err := Run(context.Background(), fx.opts)
	if err != nil || replayed {
		t.Fatalf("replayed %v err %v", replayed, err)
	}
	if atSend.State != StateInFlight || atSend.Envelope.PublicationID == old.Envelope.PublicationID ||
		receipt.Envelope.PublicationID != atSend.Envelope.PublicationID || len(fx.previews) != 1 {
		t.Fatalf("attempt at send %+v receipt %+v", atSend, receipt)
	}
	if fx.exists("attempt.json") {
		t.Fatal("attempt remains")
	}
	fx.check(1)
}

func TestRunRetryUnknownRechecksForReviewUnderLock(t *testing.T) {
	fx := newRun(t, readyDraft())
	old := fx.saveMarkedAttempt(StateUnknown)
	fx.opts.RetryUnknown = true
	var stderr bytes.Buffer
	fx.opts.Stderr = &stderr
	fx.opts.Confirm = fx.confirmWith(true, func() {
		fx.gh.AddReview("acme", "widgets", 42, github.Review{User: "reviewer", CommitID: headSHA, State: "COMMENTED", Body: old.Envelope.Body})
	})
	receipt, replayed, err := Run(context.Background(), fx.opts)
	if err != nil || !replayed || receipt.ReviewID != 1001 || !reflect.DeepEqual(receipt.Envelope, old.Envelope) {
		t.Fatalf("receipt %+v replayed %v err %v", receipt, replayed, err)
	}
	if saved, found, err := LoadReceipt(fx.dir); err != nil || !found || !reflect.DeepEqual(saved, receipt) {
		t.Fatalf("saved %+v found %v err %v", saved, found, err)
	}
	if fx.exists("attempt.json") {
		t.Fatal("attempt remains")
	}
	if got := stderr.String(); got != "the earlier attempt's review was found on GitHub; nothing was sent\n" {
		t.Fatalf("stderr %q", got)
	}
	fx.check(0)
}

func TestRunRetryUnknownRecheckListFailureKeepsAttempt(t *testing.T) {
	fx := newRun(t, readyDraft())
	old := fx.saveMarkedAttempt(StateUnknown)
	fx.opts.RetryUnknown = true
	fx.opts.Confirm = fx.confirmWith(true, func() {
		fx.gh.Fail("GET", "/repos/acme/widgets/pulls/42/reviews", 503)
	})
	_, err := fx.run()
	wantRefusal(t, err, refusal.GitHub)
	if saved, found, err := LoadAttempt(fx.dir); err != nil || !found || !reflect.DeepEqual(saved, old) {
		t.Fatalf("attempt %+v found %v err %v", saved, found, err)
	}
	if fx.exists("receipt.json") {
		t.Fatal("receipt written")
	}
	fx.check(0)
}

// An installation token refuses with the code and fix that name --unattended, whether or not a terminal is there.
// Without this the terminal check answers first and sends a CI caller to a terminal it does not have.
func TestRunRefusesInstallationTokenAheadOfTheTerminal(t *testing.T) {
	fx := newRun(t, readyDraft())
	fx.opts.IsTerminal = false
	fx.asInstallation()
	_, err := fx.run()
	wantRefusal(t, err, refusal.Token, "--unattended")
	fx.check(0)
}

// Constitution 2.0.0 II holds an unattended review to COMMENT. The CLI refuses the other actions as usage, and the
// package refuses them too, so no caller can send an approval nobody read.
func TestRunRefusesUnattendedActionOtherThanComment(t *testing.T) {
	for _, action := range []string{"approve", "request-changes"} {
		t.Run(action, func(t *testing.T) {
			fx := newRun(t, readyDraft())
			fx.opts.IsTerminal = false
			fx.opts.Unattended = true
			fx.opts.Action = action
			fx.asInstallation()
			_, err := fx.run()
			wantRefusal(t, err, refusal.Usage, "--action comment")
			fx.check(0)
		})
	}
}
