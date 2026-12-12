package run

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

const sessionHelperEnv = "LOUPE_TEST_SESSION_HELPER_DIR"

// sessionHelper holds a review session until it is killed, so the test sees what the kernel does with a dead holder.
func sessionHelper(dir string) int {
	if _, err := HoldSession(dir); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println("held")
	_, _ = io.Copy(io.Discard, os.Stdin)
	return 0
}

func wantSessionOpen(t *testing.T, dir string, want bool) {
	t.Helper()
	open, err := SessionOpen(dir)
	if err != nil {
		t.Fatal(err)
	}
	if open != want {
		t.Fatalf("SessionOpen = %v, want %v", open, want)
	}
}

func TestSessionOpenFollowsHolders(t *testing.T) {
	dir := t.TempDir()
	wantSessionOpen(t, dir, false)

	first, err := HoldSession(dir)
	if err != nil {
		t.Fatal(err)
	}
	wantSessionOpen(t, dir, true)
	second, err := HoldSession(dir)
	if err != nil {
		t.Fatalf("a second review session on the run: %v", err)
	}
	if err := first.Release(); err != nil {
		t.Fatal(err)
	}
	wantSessionOpen(t, dir, true)
	if err := second.Release(); err != nil {
		t.Fatal(err)
	}
	wantSessionOpen(t, dir, false)
}

func TestSessionOpenAfterHolderIsKilled(t *testing.T) {
	dir := t.TempDir()
	helper := exec.Command(os.Args[0])
	helper.Env = append(os.Environ(), sessionHelperEnv+"="+dir)
	helper.Stderr = os.Stderr
	stdin, err := helper.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := helper.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := helper.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = helper.Wait()
	})
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || line != "held\n" {
		t.Fatalf("helper did not hold the session: %q, %v", line, err)
	}
	wantSessionOpen(t, dir, true)

	if err := helper.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = helper.Wait()
	wantSessionOpen(t, dir, false)
}

func holdFor(t *testing.T, dir string) *Session {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	s, err := HoldSession(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Release() })
	return s
}

func TestOpenSessionLocalProbesOnlyItsDir(t *testing.T) {
	root := t.TempDir()
	target := sampleLocalTarget()
	dir, ref, err := NextLocal(root, "test", os.Getenv, target, nil, sampleDraftJSON(), nil)
	if err != nil {
		t.Fatal(err)
	}
	// No session held: not open
	open, ok, err := OpenSession(root, ref)
	if err != nil || ok {
		t.Fatalf("no session: open=%v ok=%v err=%v", open, ok, err)
	}
	// Hold a session on the local run dir
	holdFor(t, dir)
	open, ok, err = OpenSession(root, ref)
	if err != nil || !ok || open.Local != ref.Local {
		t.Fatalf("session held: open=%v ok=%v err=%v", open, ok, err)
	}
}

// The guard is per pull request: a new round is a new run, and a batch hands off several pull requests at once.
func TestOpenSessionCoversEveryRoundOfThePullRequest(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{RunDir(root, "o", "r", 1, 1), RunDir(root, "o", "r", 1, 2), RunDir(root, "o", "r", 1, 3), RunDir(root, "o", "r", 2, 1)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	want := func(ref Ref, wantRef string, wantOpen bool) {
		t.Helper()
		open, ok, err := OpenSession(root, ref)
		if err != nil {
			t.Fatal(err)
		}
		if ok != wantOpen || (ok && open.String() != wantRef) {
			t.Fatalf("OpenSession(%s) = %s, %v; want %s, %v", ref, open, ok, wantRef, wantOpen)
		}
	}
	round2 := Ref{Owner: "o", Repo: "r", Number: 1, Round: 2}
	other := Ref{Owner: "o", Repo: "r", Number: 2, Round: 1}
	want(round2, "", false)

	holdFor(t, RunDir(root, "o", "r", 1, 1))
	want(round2, "o/r#1@1", true)
	want(other, "", false)

	holdFor(t, RunDir(root, "o", "r", 1, 3))
	want(round2, "o/r#1@3", true)

	holdFor(t, RunDir(root, "o", "r", 1, 2))
	want(round2, "o/r#1@2", true)
}

func TestHoldSessionReturnsTheOpenFailure(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "missing")
	if _, err := HoldSession(dir); !errors.Is(err, os.ErrNotExist) || !strings.HasPrefix(err.Error(), "open review session ") {
		t.Fatalf("got %v, want not-exist opening the session file", err)
	}
}

func TestOpenSessionReturnsTheErrorsOfAPullRequest(t *testing.T) {
	t.Run("rounds", func(t *testing.T) {
		root := t.TempDir()
		prDir := filepath.Dir(RunDir(root, "o", "r", 5, 1))
		mkdirs(t, filepath.Dir(prDir))
		if err := os.WriteFile(prDir, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, _, err := OpenSession(root, Ref{Owner: "o", Repo: "r", Number: 5, Round: 1}); !errors.Is(err, syscall.ENOTDIR) {
			t.Fatalf("got %v, want ENOTDIR listing the rounds", err)
		}
	})
	t.Run("probe", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root ignores file permissions")
		}
		root := t.TempDir()
		dir := RunDir(root, "o", "r", 5, 1)
		mkdirs(t, dir)
		if err := os.WriteFile(sessionPath(dir), nil, 0); err != nil {
			t.Fatal(err)
		}
		if _, _, err := OpenSession(root, Ref{Owner: "o", Repo: "r", Number: 5, Round: 1}); !errors.Is(err, os.ErrPermission) {
			t.Fatalf("got %v, want the permission error opening the session file", err)
		}
	})
}

func TestSessionAloneSeesOnlyOtherReviewsAndKeepsItsLock(t *testing.T) {
	dir := t.TempDir()
	own, err := HoldSession(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = own.Release() }()
	if alone, err := own.Alone(); err != nil || !alone {
		t.Errorf("Alone with no other review: %v, %v; want true", alone, err)
	}
	if open, err := SessionOpen(dir); err != nil || !open {
		t.Errorf("SessionOpen after Alone: %v, %v; want the session still held", open, err)
	}
	other, err := HoldSession(dir)
	if err != nil {
		t.Fatal(err)
	}
	if alone, err := own.Alone(); err != nil || alone {
		t.Errorf("Alone beside another review: %v, %v; want false", alone, err)
	}
	if err := other.Release(); err != nil {
		t.Fatal(err)
	}
	if open, err := SessionOpen(dir); err != nil || !open {
		t.Errorf("SessionOpen after a failed upgrade: %v, %v; want the session held again", open, err)
	}
}

// A session taken on a run's files before they appear is held at the run from its first moment, so no probe of the
// run ever finds it closed (specs/067-review-carry-prompt).
func TestSessionStagedIsHeldWhenTheRunAppears(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "o", "r", "7", "2")
	var held *Session
	err := CreateRunStaged(dir, Target{Owner: "o", Repo: "r", Number: 7, Round: 2}, nil, []byte("{}\n"), nil, func(tmp string) error {
		if _, statErr := os.Lstat(dir); !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("run exists before its session is held: %v", statErr)
		}
		var err error
		held, err = HoldSession(tmp)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Release() }()
	if open, err := SessionOpen(dir); err != nil || !open {
		t.Errorf("SessionOpen on the new run: %v, %v; want held", open, err)
	}
}

// A carry holds round 2 before it lets go of round 1. A scan that listed the rounds before round 2 appeared lists them
// again, so it finds round 2 held rather than round 1 let go and nothing else (specs/067-review-carry-prompt).
func TestOpenSessionFindsARoundThatAppearedDuringTheScan(t *testing.T) {
	root := t.TempDir()
	first := RunDir(root, "o", "r", 1, 1)
	mkdirs(t, first)
	old, err := HoldSession(first)
	if err != nil {
		t.Fatal(err)
	}
	once := false
	roundsListed = func() {
		if once {
			return
		}
		once = true
		second := RunDir(root, "o", "r", 1, 2)
		mkdirs(t, second)
		holdFor(t, second)
		if err := old.Release(); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { roundsListed = func() {} })
	open, ok, err := OpenSession(root, Ref{Owner: "o", Repo: "r", Number: 1, Round: 1})
	if err != nil || !ok || open.Round != 2 {
		t.Errorf("OpenSession = %s, %v, %v; want round 2 open", open, ok, err)
	}
}

func TestSessionAloneReportsAProbeItCannotMake(t *testing.T) {
	s, err := HoldSession(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Release(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Alone(); err == nil || !strings.HasPrefix(err.Error(), "probe review session ") {
		t.Errorf("Alone on a released session: %v; want the probe's failure", err)
	}
}

func TestCreateRunStagedKeepsNoRunWhenStagedFails(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "o", "r", "7", "2")
	err := CreateRunStaged(dir, Target{Owner: "o", Repo: "r", Number: 7, Round: 2}, nil, []byte("{}\n"), nil, func(string) error {
		return errors.New("no session")
	})
	if err == nil || err.Error() != "no session" {
		t.Fatalf("CreateRunStaged: %v; want the staged failure", err)
	}
	if _, statErr := os.Lstat(dir); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("run exists after its staging failed: %v", statErr)
	}
}
