package cli

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/secondshift-labs/loupe/internal/draft"
	"github.com/secondshift-labs/loupe/internal/github"
	"github.com/secondshift-labs/loupe/internal/refusal"
	"github.com/secondshift-labs/loupe/internal/run"
	"github.com/secondshift-labs/loupe/internal/testutil/screen"
	"github.com/secondshift-labs/loupe/internal/tui"
)

func TestReviewRefusesWithoutTerminalBeforeResolving(t *testing.T) {
	home := filepath.Join(t.TempDir(), "loupe-home")
	for _, args := range [][]string{{"review", "not a ref", "--json"}, {"review", "--json"}} {
		deps, s := testDeps(t, map[string]string{"LOUPE_HOME": home})
		if code := Execute(deps, args); code != 1 {
			t.Fatalf("%v: exit %d stderr %q", args, code, s.stderr.String())
		}
		e := errorOf(decodeOne(t, s.stdout.Bytes()))
		if e["code"] != "tty" || e["fix"] != "run loupe review in an interactive terminal" {
			t.Fatalf("%v: got %v", args, e)
		}
		if _, err := os.Stat(home); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%v: LOUPE_HOME was touched or cannot be checked: %v", args, err)
		}
	}
}

// A terminal review cannot draw on refuses with tty before the run is resolved, and names what to run instead.
func TestReviewRefusesATerminalItCannotDrawOn(t *testing.T) {
	for _, c := range []struct {
		name, term, reason string
		screen             *tui.Screen
		regularFile        bool
	}{
		{"TERM=dumb", "dumb", "TERM=dumb", &tui.Screen{Width: 100, Height: 30}, false},
		// A reader that is not a terminal file fails the raw-mode probe, as a terminal that cannot enter raw mode does.
		{"no raw mode", "", "cannot enter raw mode", nil, false},
		// A regular file is a file, but not a terminal, so making it raw fails.
		{"stdin a regular file", "", "cannot enter raw mode: inappropriate ioctl for device", nil, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			home := filepath.Join(t.TempDir(), "loupe-home")
			deps, s := testDeps(t, map[string]string{"LOUPE_HOME": home, "TERM": c.term})
			deps.IsTerminal = func() bool { return true }
			deps.StderrIsTerminal = func() bool { return true }
			deps.Screen = c.screen
			if c.regularFile {
				f, err := os.Create(filepath.Join(t.TempDir(), "stdin"))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = f.Close() })
				deps.Stdin = f
			}
			if code := Execute(deps, []string{"review", "o/r#1", "--json"}); code != 1 {
				t.Fatalf("exit %d stderr %q", code, s.stderr.String())
			}
			e := errorOf(decodeOne(t, s.stdout.Bytes()))
			if e["code"] != "tty" || e["fix"] != "run loupe review in a terminal that can draw full screen" || !strings.Contains(e["message"].(string), c.reason) {
				t.Fatalf("got %v", e)
			}
			if _, err := os.Stat(home); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("LOUPE_HOME was touched or cannot be checked: %v", err)
			}
		})
	}
}

// --plain is a usage error like any unknown flag, not a mode loupe still picks.
func TestPlainFlagIsAUsageError(t *testing.T) {
	for _, args := range [][]string{{"review", "o/r#1", "--plain", "--json"}, {"publish", "o/r#1", "--action", "comment", "--plain", "--json"}} {
		deps, s := testDeps(t, nil)
		if code := Execute(deps, args); code != 2 {
			t.Fatalf("%v: exit %d stderr %q", args, code, s.stderr.String())
		}
		if e := errorOf(decodeOne(t, s.stdout.Bytes())); e["code"] != "usage" {
			t.Fatalf("%v: got %v", args, e)
		}
	}
}

func TestReviewHelpSaysHumanOnly(t *testing.T) {
	deps, s := testDeps(t, nil)
	if code := Execute(deps, []string{"review", "--help"}); code != 0 {
		t.Fatalf("exit %d", code)
	}
	help := s.stdout.String()
	for _, want := range []string{"human-only", "An agent MUST NOT operate it, pipe confirmation into it, drive it", "through a pseudo-terminal, or start loupe publish", "loupe handoff to start it in", "send to, read, resize, close or reuse that", "draws full screen", "60 seconds after each check", "state unknown"} {
		if !strings.Contains(help, want) {
			t.Errorf("review help lacks %q:\n%s", want, help)
		}
	}
}

// pendingRun stores a run whose two general findings are pending with no notes, so a review decides both.
func pendingRun(t *testing.T) (home, dir string) {
	t.Helper()
	home = t.TempDir()
	d := draft.NewEmpty()
	d.Findings = []draft.Finding{
		{ID: "f-001", Rev: 1, Title: "One", Body: "Body.", General: true, By: draft.ByAgent, Included: true, History: []draft.HistoryEntry{}},
		{ID: "f-002", Rev: 1, Title: "Two", Body: "Body.", General: true, By: draft.ByAgent, Included: true, History: []draft.HistoryEntry{}},
	}
	draftJSON, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	dir = run.RunDir(home, "o", "r", 1, 1)
	if err := run.CreateRun(dir, run.Target{Schema: run.TargetSchema, Owner: "o", Repo: "r", Number: 1, Round: 1, DiffSHA256: run.DiffSHA256(nil)}, nil, draftJSON, nil); err != nil {
		t.Fatal(err)
	}
	return home, dir
}

// screenReview runs review at a terminal: steps drive the open list, then end, a key that ends the session, is pressed.
func screenReview(t *testing.T, home string, jsonMode bool, end string, steps func(*screen.Screen)) (int, *streams) {
	t.Helper()
	args := []string{"review", "o/r#1"}
	if jsonMode {
		args = append(args, "--json")
	}
	sc := screen.Start(t, 100, 30, func(stdin io.Reader, stdout, stderr io.Writer) int {
		deps, _ := testDeps(t, map[string]string{"LOUPE_HOME": home, "NO_COLOR": "1"})
		deps.Stdin, deps.Stdout, deps.Stderr = stdin, stdout, stderr
		deps.IsTerminal = func() bool { return true }
		deps.StderrIsTerminal = func() bool { return true }
		deps.Screen = &tui.Screen{Width: 100, Height: 30}
		// As on a machine with no credentials: the pull request watch fails, and review still works.
		deps.GitHub = func() (github.Client, error) {
			return nil, refusal.New(refusal.Auth, "no GitHub token", "gh auth login")
		}
		return Execute(deps, args)
	})
	sc.WaitFor("q quit")
	steps(sc)
	sc.Press(end)
	stdout, stderr, code := sc.Wait()
	s := &streams{}
	s.stdout.WriteString(stdout)
	s.stderr.WriteString(stderr)
	return code, s
}

// sendBack sends the first finding back with a note, which opens the second.
func sendBack(s *screen.Screen) {
	s.Press("enter", "s")
	s.Type("Needs work.")
	s.Press("enter")
	s.WaitFor("f-001 sent back as n-001")
}

// endKeys are the two ways a human leaves review: q, and ctrl+c, which is what a signal or a closed pane amounts to.
var endKeys = []string{"q", "ctrl+c"}

func handBackNotes(t *testing.T, dir string) []string {
	t.Helper()
	h, err := draft.LoadHandBack(dir)
	if err != nil {
		t.Fatal(err)
	}
	return h.Notes
}

func TestReviewHandsBackASendBackAsItIsWritten(t *testing.T) {
	for _, end := range endKeys {
		t.Run(end, func(t *testing.T) {
			home, dir := pendingRun(t)
			code, s := screenReview(t, home, false, end, sendBack)
			if code != 0 {
				t.Fatalf("exit %d stderr %s", code, s.stderr.String())
			}
			if got := handBackNotes(t, dir); len(got) != 1 || got[0] != "n-001" {
				t.Fatalf("handback notes %v", got)
			}
			if strings.Contains(s.stdout.String(), "note sent back;") {
				t.Fatalf("exit reported a hand-back the send-back already made:\n%s", s.stdout.String())
			}
		})
	}
}

// seedUnhandedNote writes an open note the way an older binary left it: in the draft, not in the hand-back set.
func seedUnhandedNote(t *testing.T, dir string) {
	t.Helper()
	d, err := draft.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	d.Notes = append(d.Notes, draft.Note{ID: draft.NextNoteID(d), FindingID: d.Findings[0].ID, Body: "Older.", Status: draft.NoteOpen})
	if err := run.WriteJSONAtomic(filepath.Join(dir, "draft.json"), d); err != nil {
		t.Fatal(err)
	}
}

func TestReviewRecordsUnhandedNoteOnQuit(t *testing.T) {
	for _, end := range endKeys {
		t.Run(end, func(t *testing.T) {
			home, dir := pendingRun(t)
			seedUnhandedNote(t, dir)
			code, s := screenReview(t, home, false, end, func(*screen.Screen) {})
			if code != 0 {
				t.Fatalf("exit %d stderr %s", code, s.stderr.String())
			}
			if got := handBackNotes(t, dir); len(got) != 1 || got[0] != "n-001" {
				t.Fatalf("handback notes %v", got)
			}
			if !strings.Contains(s.stdout.String(), "1 note sent back; a waiting agent picks them up with loupe feedback") {
				t.Fatalf("stdout:\n%s", s.stdout.String())
			}
		})
	}
}

func TestReviewHandBackLineGoesToStderrUnderJSON(t *testing.T) {
	home, dir := pendingRun(t)
	seedUnhandedNote(t, dir)
	code, s := screenReview(t, home, true, "q", func(*screen.Screen) {})
	if code != 0 {
		t.Fatalf("exit %d stderr %s", code, s.stderr.String())
	}
	if env := decodeOne(t, s.stdout.Bytes()); env["ok"] != true || env["command"] != "review" {
		t.Fatalf("envelope %v", env)
	}
	if !strings.Contains(s.stderr.String(), "1 note sent back") {
		t.Fatalf("stderr:\n%s", s.stderr.String())
	}
	if got := handBackNotes(t, dir); len(got) != 1 {
		t.Fatalf("handback notes %v", got)
	}
}

func TestReviewWithoutSendBackRecordsNothing(t *testing.T) {
	home, dir := pendingRun(t)
	code, s := screenReview(t, home, false, "q", func(s *screen.Screen) {
		s.Press("enter", "a")
		s.WaitFor("f-001 accepted")
	})
	if code != 0 {
		t.Fatalf("exit %d stderr %s", code, s.stderr.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "handback.json")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("handback.json exists or cannot be checked: %v", err)
	}
	if strings.Contains(s.stdout.String(), "sent back") {
		t.Fatalf("stdout:\n%s", s.stdout.String())
	}
}

// US4: with no credentials the pull request watch tags the header state unknown, and review works as before.
func TestReviewWorksWithoutCredentials(t *testing.T) {
	home, dir := pendingRun(t)
	code, s := screenReview(t, home, false, "q", func(s *screen.Screen) {
		s.Press("enter", "a")
		s.WaitFor("f-001 accepted", "state unknown")
	})
	if code != 0 {
		t.Fatalf("exit %d stderr %s", code, s.stderr.String())
	}
	d, err := draft.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := d.Decisions["f-001"].Decision; got != draft.DecisionAccepted {
		t.Fatalf("f-001 decision %q", got)
	}
}

const testReviewURL = "https://github.com/o/r/pull/1#pullrequestreview-7"

// The published screen's link goes away with the alternate screen, so review names the review again on the way out.
func TestReviewDoneNamesThePublishedReview(t *testing.T) {
	_, dir := sendBackRun(t)
	deps, s := testDeps(t, map[string]string{"NO_COLOR": "1"})
	if err := reviewDone(nil, deps, dir, false, deps.Stdout, testReviewURL, false, nil); err != nil {
		t.Fatal(err)
	}
	if got := s.stdout.String(); !strings.HasPrefix(got, "+ Published "+testReviewURL+"\n") {
		t.Fatalf("stdout %q", got)
	}

	// A replay sent nothing, so the line after the window says so rather than claim a new review.
	deps, s = testDeps(t, map[string]string{"NO_COLOR": "1"})
	if err := reviewDone(nil, deps, dir, false, deps.Stdout, testReviewURL, true, nil); err != nil {
		t.Fatal(err)
	}
	if got := s.stdout.String(); !strings.HasPrefix(got, "+ Already published "+testReviewURL+"; nothing was sent\n") {
		t.Fatalf("stdout %q", got)
	}

	deps, s = testDeps(t, map[string]string{"NO_COLOR": "1"})
	if err := reviewDone(nil, deps, dir, false, deps.Stdout, "", false, nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(s.stdout.String(), "Published") {
		t.Fatalf("a session that sent nothing names a review: %q", s.stdout.String())
	}
}

// A return quits review, so the one line it leaves names the applier and the counts.
func TestReviewDoneNamesTheReturn(t *testing.T) {
	_, dir := sendBackRun(t)
	deps, s := testDeps(t, map[string]string{"NO_COLOR": "1"})
	if err := reviewDone(nil, deps, dir, false, deps.Stdout, "", false, &tui.Returned{Applier: "Claude", Accepted: 6, Rejected: 2}); err != nil {
		t.Fatal(err)
	}
	if got := s.stdout.String(); !strings.HasPrefix(got, "+ Returned to Claude: 6 accepted, 2 rejected.\n") {
		t.Fatalf("stdout %q", got)
	}
}

// The URL comes from GitHub by way of the receipt, so only a plain https link reaches the platform's handler.
func TestOpenURLRefusesAnythingButAnHTTPSLink(t *testing.T) {
	for _, url := range []string{"file:///tmp/x.command", "-a Calculator", "github.com/o/r", "https://github.com/o/r" + "\n-a"} {
		if err := OpenURL("linux")(url); !errors.Is(err, errUnsafeURL) {
			t.Errorf("OpenURL(%q) = %v, want the URL refused before the handler runs", url, err)
		}
	}
}

// fakeHandler writes a URL handler called name into dir. It records the argument it ran with in the returned file, or
// exits 3 when fail is set.
func fakeHandler(t *testing.T, dir, name string, fail bool) string {
	t.Helper()
	log := filepath.Join(t.TempDir(), name+".log")
	script := "#!/bin/sh\nprintf '%s' \"$1\" > '" + log + "'\n"
	if fail {
		script = "#!/bin/sh\nexit 3\n"
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return log
}

// macOS opens with open whatever else is on PATH; elsewhere xdg-open wins, and wslview stands in where it is missing.
func TestOpenURLRunsThePlatformsHandler(t *testing.T) {
	const url = "https://github.com/o/r/pull/1#pullrequestreview-9"
	for _, tc := range []struct {
		goos, want string
		onPath     []string
	}{
		{"darwin", "open", []string{"open", "xdg-open"}},
		{"linux", "xdg-open", []string{"xdg-open", "wslview", "open"}},
		{"linux", "wslview", []string{"wslview", "open"}},
	} {
		t.Run(tc.goos+"/"+tc.want, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("PATH", dir)
			logs := map[string]string{}
			for _, name := range tc.onPath {
				logs[name] = fakeHandler(t, dir, name, false)
			}
			if err := OpenURL(tc.goos)(url); err != nil {
				t.Fatal(err)
			}
			for name, log := range logs {
				got, err := os.ReadFile(log)
				switch {
				case name == tc.want && string(got) != url:
					t.Errorf("%s ran with %q, %v; want %q", name, got, err, url)
				case name != tc.want && !errors.Is(err, fs.ErrNotExist):
					t.Errorf("%s ran (%q, %v), want only %s to", name, got, err, tc.want)
				}
			}
		})
	}
}

func TestOpenURLNamesTheHandlerThatFailed(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	fakeHandler(t, dir, "xdg-open", true)
	err := OpenURL("linux")("https://github.com/o/r/pull/1")
	if err == nil || err.Error() != "xdg-open: exit status 3" {
		t.Fatalf("OpenURL = %v, want xdg-open: exit status 3", err)
	}
}

func TestOpenURLRefusesWithNoHandlerOnPATH(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	err := OpenURL("linux")("https://github.com/o/r/pull/1")
	if err == nil || err.Error() != "found neither xdg-open nor wslview on PATH" {
		t.Fatalf("OpenURL = %v, want found neither xdg-open nor wslview on PATH", err)
	}
}

func TestUpdateNoticeIsEmptyWithoutADataRoot(t *testing.T) {
	deps := Deps{Version: "0.19.0", Getenv: func(string) string { return "" }}
	if got := updateNotice(deps); got != "" {
		t.Errorf("updateNotice = %q, want nothing", got)
	}
}

// terminalDeps are deps for review at a terminal of a fixed size that the test does not type into.
func terminalDeps(t *testing.T, home string) (Deps, *streams) {
	t.Helper()
	deps, s := testDeps(t, map[string]string{"LOUPE_HOME": home, "NO_COLOR": "1"})
	deps.IsTerminal = func() bool { return true }
	deps.StderrIsTerminal = func() bool { return true }
	deps.Screen = &tui.Screen{Width: 100, Height: 30}
	// As on a machine with no credentials, so the pull request watch, which may start before the program ends, fails.
	deps.GitHub = func() (github.Client, error) {
		return nil, refusal.New(refusal.Auth, "no GitHub token", "gh auth login")
	}
	return deps, s
}

// A run directory review cannot write its session file into is reported before the interface opens.
func TestReviewReportsASessionItCannotHold(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into any directory")
	}
	home, dir := pendingRun(t)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	deps, s := terminalDeps(t, home)
	code := Execute(deps, []string{"review", "o/r#1", "--json"})
	if errObj := wantCode(t, code, s, refusal.Internal); !strings.Contains(errObj["message"].(string), "open review session") {
		t.Fatalf("error %v", errObj)
	}
}

// Input that fails ends the interface with an error, which review reports.
func TestReviewReportsAnInterfaceThatFails(t *testing.T) {
	home, _ := pendingRun(t)
	deps, s := terminalDeps(t, home)
	deps.Stdin = iotest.ErrReader(errors.New("input gone"))
	code := Execute(deps, []string{"review", "o/r#1", "--json"})
	if errObj := wantCode(t, code, s, refusal.Internal); !strings.HasPrefix(errObj["message"].(string), "review interface: ") ||
		!strings.Contains(errObj["message"].(string), "input gone") {
		t.Fatalf("error %v", errObj)
	}
}

// The hand-back is recorded after a clean exit, so one that cannot be read is reported then.
func TestReviewReportsAHandBackItCannotRecord(t *testing.T) {
	home, dir := pendingRun(t)
	mkdirAll(t, filepath.Join(dir, "handback.json"))
	code, s := screenReview(t, home, true, "q", func(*screen.Screen) {})
	if errObj := wantCode(t, code, s, refusal.Record); !strings.Contains(errObj["message"].(string), "handback.json") {
		t.Fatalf("error %v", errObj)
	}
}

func TestCloseAfterReadsLOUPE_CLOSE_SECONDS(t *testing.T) {
	for v, want := range map[string]time.Duration{"": 15 * time.Second, "0": 0, "off": 0, "OFF": 0, "30": 30 * time.Second, "3600": time.Hour} {
		deps, _ := testDeps(t, map[string]string{"LOUPE_CLOSE_SECONDS": v})
		got, err := closeAfter(deps.Getenv)
		if err != nil || got != want {
			t.Errorf("%q: got %v, %v; want %v", v, got, err, want)
		}
	}
}

// A bad value refuses with usage before the run is resolved, so nothing is drawn and the data root is untouched.
func TestReviewRefusesABadLOUPE_CLOSE_SECONDS(t *testing.T) {
	for _, v := range []string{"abc", "-1", "3601", "1.5", "15s"} {
		home := filepath.Join(t.TempDir(), "loupe-home")
		deps, s := testDeps(t, map[string]string{"LOUPE_HOME": home, "LOUPE_CLOSE_SECONDS": v, "TERM": "xterm-256color"})
		deps.IsTerminal = func() bool { return true }
		deps.StderrIsTerminal = func() bool { return true }
		deps.Screen = &tui.Screen{Width: 100, Height: 30}
		if code := Execute(deps, []string{"review", "o/r#1", "--json"}); code != 2 {
			t.Fatalf("%q: exit %d stderr %q", v, code, s.stderr.String())
		}
		e := errorOf(decodeOne(t, s.stdout.Bytes()))
		if e["code"] != "usage" || !strings.Contains(e["message"].(string), "LOUPE_CLOSE_SECONDS") || !strings.Contains(e["fix"].(string), "off") {
			t.Fatalf("%q: got %v", v, e)
		}
		if _, err := os.Stat(home); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%q: LOUPE_HOME was touched or cannot be checked: %v", v, err)
		}
	}
}

// Without a terminal review refuses with tty whatever LOUPE_CLOSE_SECONDS holds, so an agent is told the command is
// not for it rather than how to fix a variable.
func TestReviewRefusesWithTTYBeforeABadLOUPE_CLOSE_SECONDS(t *testing.T) {
	deps, s := testDeps(t, map[string]string{"LOUPE_HOME": filepath.Join(t.TempDir(), "loupe-home"), "LOUPE_CLOSE_SECONDS": "abc"})
	if code := Execute(deps, []string{"review", "o/r#1", "--json"}); code != 1 {
		t.Fatalf("exit %d stderr %q", code, s.stderr.String())
	}
	if e := errorOf(decodeOne(t, s.stdout.Bytes())); e["code"] != "tty" {
		t.Fatalf("got %v", e)
	}
}

// The window's own session is open on the round it carries from, so its probe answers for other reviews only and
// leaves its session held (specs/067-review-carry-prompt).
func TestHeldRoundProbeSeesOnlyOtherReviews(t *testing.T) {
	_, dir := pendingRun(t)
	session, err := run.HoldSession(dir)
	if err != nil {
		t.Fatal(err)
	}
	h := &heldRound{dir: dir, session: session}
	t.Cleanup(func() { _ = h.release() })
	if open, err := h.probe(dir); err != nil || open {
		t.Errorf("probe with only this review: %v, %v; want closed", open, err)
	}
	other, err := run.HoldSession(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Release() }()
	if open, err := h.probe(dir); err != nil || !open {
		t.Errorf("probe with another review: %v, %v; want open", open, err)
	}
}

// A fix that runs capture again works from the shell only once review is closed, and names the clone.
func TestWindowFixQuitsReviewFirst(t *testing.T) {
	r := refusal.New(refusal.PR, "pull request o/r#7 is closed, not open", "loupe capture https://github.com/o/r/pull/7 --allow-closed --carry")
	got, _ := refusal.As(windowFix(&cleanupError{err: r, cleanup: []string{"git -C /src update-ref -d refs/loupe/o/r/7/2/base"}}, "/src/my repo"))
	if want := "quit loupe review, then loupe capture https://github.com/o/r/pull/7 --allow-closed --carry, in the clone at '/src/my repo'"; got.Fix != want {
		t.Errorf("fix %q; want %q", got.Fix, want)
	}
	var ce *cleanupError
	if errors.As(windowFix(&cleanupError{err: r, cleanup: []string{"x"}}, "/src"), &ce) {
		t.Error("the window kept the cleanup, which would delete a retried round's refs")
	}
	retry := refusal.New(refusal.GitHub, "connection reset", "retry loupe capture https://github.com/o/r/pull/7 --carry; check network access to api.github.com")
	if got, _ := refusal.As(windowFix(retry, "/src")); !strings.HasPrefix(got.Fix, "quit loupe review, then retry loupe capture") {
		t.Errorf("fix %q; want the retry after quitting review", got.Fix)
	}
	open := refusal.New(refusal.ReviewOpen, "loupe review is open for o/r#7@1", "finish or quit loupe review of o/r#7@1, then run loupe capture https://github.com/o/r/pull/7 --carry again")
	if got, _ := refusal.As(windowFix(open, "/src")); got.Fix != "close the other loupe review of the round, then press p here again" {
		t.Errorf("fix %q; want the other review closed and the carry offered again here", got.Fix)
	}
	origin := refusal.New(refusal.Origin, "origin is not o/r", "loupe capture <url> --repo <path>")
	if got, _ := refusal.As(windowFix(origin, "/src")); got.Fix != "quit loupe review, then loupe capture <url> --repo <path>" {
		t.Errorf("fix %q; want its own --repo kept and no second clone", got.Fix)
	}
	other := refusal.New(refusal.HeadMoved, "moved again", publishAgainFix)
	if got, _ := refusal.As(windowFix(other, "/src")); got.Fix != publishAgainFix {
		t.Errorf("fix %q; want a fix that is not a capture kept", got.Fix)
	}
}

// On a case-insensitive volume the round review opened and the round capture names can differ in case alone.
func TestHeldRoundProbeTakesTheSameDirectoryInAnyCase(t *testing.T) {
	_, dir := pendingRun(t)
	session, err := run.HoldSession(dir)
	if err != nil {
		t.Fatal(err)
	}
	h := &heldRound{dir: dir, session: session}
	t.Cleanup(func() { _ = h.release() })
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(dir, alias); err != nil {
		t.Fatal(err)
	}
	if _, err := h.probe(alias); err != nil {
		t.Errorf("probe of the same directory by another name: %v", err)
	}
	missing := filepath.Join(t.TempDir(), "missing")
	if _, err := h.probe(missing); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("probe of a missing directory: %v; want not-exist", err)
	}
	if _, err := (&heldRound{dir: missing}).probe(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("probe while review's own round is missing: %v; want not-exist", err)
	}
	if _, err := h.probe(t.TempDir()); err == nil {
		t.Error("probe of another directory succeeded")
	}
}

// After a cancel, only the refusals a cut-short read gives read as the cancel; any other keeps its fix.
func TestCutShortKnowsTheRefusalsACancelGives(t *testing.T) {
	for code, want := range map[refusal.Code]bool{refusal.GitHub: true, refusal.PreviousUnreadable: true, refusal.ReviewOpen: false, refusal.PR: false} {
		if got := cutShort(refusal.New(code, "m", "f")); got != want {
			t.Errorf("cutShort(%s) = %v; want %v", code, got, want)
		}
	}
	if cutShort(errors.New("disk full")) {
		t.Error("cutShort took a write failure for a cut-short read")
	}
}
