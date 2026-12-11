package run

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/secondshift-labs/loupe/internal/refusal"
	"github.com/secondshift-labs/loupe/internal/testutil/refusaltest"
)

func sampleLocalTarget() Target {
	return Target{
		Kind:       KindLocal,
		Title:      "test run",
		Applier:    "claude",
		Source:     "tool@1.0",
		Model:      "anthropic/claude",
		CapturedAt: time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC),
		DiffSHA256: DiffSHA256(nil),
		Local: &LocalTarget{
			Prefix:  "myrepo",
			Capture: "files",
			Root:    "/root",
			Files:   []LocalFile{{Path: "foo.go", Abs: "/root/foo.go"}},
			Skipped: []LocalSkipped{},
		},
	}
}

func sampleDraftJSON() []byte { return []byte(`{"schema":1}`) }

func TestNextLocalCreatesRun(t *testing.T) {
	root := t.TempDir()
	target := sampleLocalTarget()
	dir, ref, err := NextLocal(root, "test", os.Getenv, target, nil, sampleDraftJSON(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if ref.Local != 1 || ref.Prefix != "myrepo" {
		t.Fatalf("got ref %+v", ref)
	}
	if dir != LocalDir(root, 1) {
		t.Fatalf("got dir %q, want %q", dir, LocalDir(root, 1))
	}
	// local/ directory created
	if _, err := os.Stat(LocalRoot(root)); err != nil {
		t.Fatalf("LocalRoot not created: %v", err)
	}
	// lock file created
	if _, err := os.Stat(filepath.Join(LocalRoot(root), ".lock")); err != nil {
		t.Fatalf("lock file not created: %v", err)
	}
	// next counter written as 2
	data, err := os.ReadFile(filepath.Join(LocalRoot(root), "next"))
	if err != nil || string(data) != "2" {
		t.Fatalf("next=%q err=%v", data, err)
	}
	// run directory created with target.json, its Local.N set to the run's number
	loaded, err := LoadTarget(dir)
	if err != nil {
		t.Fatalf("LoadTarget: %v", err)
	}
	if loaded.Local == nil || loaded.Local.N != 1 {
		t.Fatalf("loaded.Local = %+v, want N 1", loaded.Local)
	}
}

func TestNextLocalDoesNotReuseDeletedN(t *testing.T) {
	root := t.TempDir()
	target := sampleLocalTarget()
	dir1, ref1, err := NextLocal(root, "test", os.Getenv, target, nil, sampleDraftJSON(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if ref1.Local != 1 {
		t.Fatalf("first run is %d, want 1", ref1.Local)
	}
	// delete local/1
	if err := os.RemoveAll(dir1); err != nil {
		t.Fatal(err)
	}
	_, ref2, err := NextLocal(root, "test", os.Getenv, target, nil, sampleDraftJSON(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if ref2.Local != 2 {
		t.Fatalf("second run is %d, want 2 (1 was deleted but must not be reused)", ref2.Local)
	}
}

func TestNextLocalRefusesUnparsableNext(t *testing.T) {
	root := t.TempDir()
	localRoot := LocalRoot(root)
	if err := os.MkdirAll(localRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localRoot, "next"), []byte("bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	target := sampleLocalTarget()
	_, _, err := NextLocal(root, "test", os.Getenv, target, nil, sampleDraftJSON(), nil)
	r, ok := refusal.As(err)
	if !ok || r.Code != refusal.Record {
		t.Fatalf("got %v", err)
	}
}

// A counter lost while local runs remain names a run that exists. Each call refuses it the same way.
// The fix names the number after the last run, since a lost counter leaves no file to inspect. The data root has a
// space, which the printed command MUST quote.
func TestNextLocalRefusesACounterBehindTheRuns(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Review Data")
	for range 2 {
		if _, _, err := NextLocal(root, "test", os.Getenv, sampleLocalTarget(), nil, sampleDraftJSON(), nil); err != nil {
			t.Fatal(err)
		}
	}
	next := filepath.Join(LocalRoot(root), "next")
	if err := os.Remove(next); err != nil {
		t.Fatal(err)
	}
	var fix string
	for range 2 {
		_, _, err := NextLocal(root, "test", os.Getenv, sampleLocalTarget(), nil, sampleDraftJSON(), nil)
		r, ok := refusal.As(err)
		if !ok || r.Code != refusal.Record || !strings.Contains(r.Message, next) {
			t.Fatalf("got %v, want a record refusal naming %s", err, next)
		}
		fix = r.Fix
	}
	command, ok := strings.CutPrefix(fix, "set the counter past the last run with: ")
	if !ok || !strings.HasPrefix(command, "echo 3 > ") {
		t.Fatalf("fix %q, want the command that writes 3", fix)
	}
	if out, err := exec.Command("sh", "-c", command).CombinedOutput(); err != nil {
		t.Fatalf("the printed fix failed: %v\n%s", err, out)
	}
	if _, ref, err := NextLocal(root, "test", os.Getenv, sampleLocalTarget(), nil, sampleDraftJSON(), nil); err != nil || ref.Local != 3 {
		t.Fatalf("after the fix got run %d, %v; want run 3", ref.Local, err)
	}
}

// A directory that can be searched but not listed hides the last run, so no number is safe to name.
func TestNextLocalRefusesACounterBehindRunsItCannotList(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	root := t.TempDir()
	for range 2 {
		if _, _, err := NextLocal(root, "test", os.Getenv, sampleLocalTarget(), nil, sampleDraftJSON(), nil); err != nil {
			t.Fatal(err)
		}
	}
	localRoot := LocalRoot(root)
	if err := os.Remove(filepath.Join(localRoot, "next")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(localRoot, 0o311); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(localRoot, 0o755) })
	_, _, err := NextLocal(root, "test", os.Getenv, sampleLocalTarget(), nil, sampleDraftJSON(), nil)
	r := refusaltest.Want(t, err, refusal.Record)
	if want := "make " + shellQuote(localRoot) + " readable, then run the command again"; r.Fix != want || !strings.Contains(r.Message, "cannot be listed") {
		t.Fatalf("refusal %q fix %q, want the listing failure and fix %q", r.Message, r.Fix, want)
	}
}

// patientLock waits the longest the lock allows, because five run creations queue behind one lock and a slow
// filesystem can take longer than the default for them.
func patientLock(key string) string {
	if key == "LOUPE_LOCK_TIMEOUT_MS" {
		return "60000"
	}
	return ""
}

func TestNextLocalConcurrentCallsGetDistinctN(t *testing.T) {
	root := t.TempDir()
	target := sampleLocalTarget()
	const workers = 5
	ns := make([]int, workers)
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := range workers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, ref, err := NextLocal(root, "test", patientLock, target, nil, sampleDraftJSON(), nil)
			ns[i] = ref.Local
			errs[i] = err
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d: %v", i, err)
		}
	}
	seen := map[int]bool{}
	for _, n := range ns {
		if seen[n] {
			t.Fatalf("n %d was used by two goroutines: %v", n, ns)
		}
		seen[n] = true
	}
}

func TestWalkLocal(t *testing.T) {
	root := t.TempDir()
	localRoot := LocalRoot(root)
	if err := os.MkdirAll(localRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	// create numeric dirs, non-numeric, and .tmp dir
	for _, name := range []string{"1", "3", "10", "text", ".tmp-abc"} {
		if err := os.MkdirAll(filepath.Join(localRoot, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// create a file (should be skipped since it's not a dir)
	if err := os.WriteFile(filepath.Join(localRoot, "next"), []byte("11"), 0o644); err != nil {
		t.Fatal(err)
	}
	entries, err := WalkLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	var ns []int
	for _, e := range entries {
		ns = append(ns, e.N)
		if e.Dir != LocalDir(root, e.N) {
			t.Fatalf("entry %d: dir %q, want %q", e.N, e.Dir, LocalDir(root, e.N))
		}
	}
	want := []int{1, 3, 10}
	sort.Ints(ns)
	if fmt.Sprint(ns) != fmt.Sprint(want) {
		t.Fatalf("WalkLocal ns %v, want %v", ns, want)
	}
}

func TestWalkLocalEmptyRoot(t *testing.T) {
	root := t.TempDir()
	entries, err := WalkLocal(root)
	if err != nil || len(entries) != 0 {
		t.Fatalf("got %v %v", entries, err)
	}
}

func TestHasReturn(t *testing.T) {
	dir := t.TempDir()
	ok, err := HasReturn(dir)
	if err != nil || ok {
		t.Fatalf("HasReturn: %v %v", ok, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "return.json"), []byte(`{"schema":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	ok, err = HasReturn(dir)
	if err != nil || !ok {
		t.Fatalf("HasReturn after write: %v %v", ok, err)
	}
}

func TestNextLocalFailsWhenLocalRootIsAFile(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(LocalRoot(root), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, err := NextLocal(root, "test", os.Getenv, sampleLocalTarget(), nil, sampleDraftJSON(), nil)
	if !errors.Is(err, syscall.ENOTDIR) || !strings.HasPrefix(err.Error(), "create local runs directory ") {
		t.Fatalf("got %v, want ENOTDIR creating the local runs directory", err)
	}
}

func TestNextLocalRefusesWhileTheLockIsHeld(t *testing.T) {
	root := t.TempDir()
	localRoot := LocalRoot(root)
	if err := os.MkdirAll(localRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	held, err := Lock(localRoot, "other", os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Unlock() }()
	noWait := func(key string) string {
		if key == "LOUPE_LOCK_TIMEOUT_MS" {
			return "0"
		}
		return ""
	}
	_, _, err = NextLocal(root, "test", noWait, sampleLocalTarget(), nil, sampleDraftJSON(), nil)
	_ = refusaltest.Want(t, err, refusal.Lock)
}

func TestNextLocalRefusesAnUnreadableNext(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(LocalRoot(root), "next"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, _, err := NextLocal(root, "test", os.Getenv, sampleLocalTarget(), nil, sampleDraftJSON(), nil)
	_ = refusaltest.Want(t, err, refusal.Record)
}

func TestNextLocalFailsWhenTheCounterCannotBeWritten(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	root := t.TempDir()
	localRoot := LocalRoot(root)
	if err := os.MkdirAll(localRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	// Lock creates its file on demand, so the file must exist before the directory goes read-only.
	if err := os.WriteFile(filepath.Join(localRoot, ".lock"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(localRoot, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(localRoot, 0o755) })
	_, _, err := NextLocal(root, "test", os.Getenv, sampleLocalTarget(), nil, sampleDraftJSON(), nil)
	if !errors.Is(err, os.ErrPermission) || !strings.Contains(err.Error(), "local/next") {
		t.Fatalf("got %v, want a permission error writing local/next", err)
	}
}

func TestNextLocalFailsWhenTheRunDirectoryCannotBeCreated(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(LocalRoot(root), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(LocalDir(root, 1), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, err := NextLocal(root, "test", os.Getenv, sampleLocalTarget(), nil, sampleDraftJSON(), nil)
	if r := refusaltest.Want(t, err, refusal.Record); !strings.HasSuffix(r.Message, "local run 1, which already exists") {
		t.Fatalf("message %q, want local run 1, which already exists", r.Message)
	}
}

func TestResolveLocalRefRefusesACorruptTarget(t *testing.T) {
	root := t.TempDir()
	dir, ref, err := NextLocal(root, "test", os.Getenv, sampleLocalTarget(), nil, sampleDraftJSON(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "target.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, err = ResolveRef(root, Ref{Local: ref.Local})
	if r := refusaltest.Want(t, err, refusal.Record); !strings.Contains(r.Message, "target.json") {
		t.Fatalf("message %q, want target.json named", r.Message)
	}
}

func TestOpenSessionReturnsTheProbeErrorForALocalRef(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permissions")
	}
	root := t.TempDir()
	dir, ref, err := NextLocal(root, "test", os.Getenv, sampleLocalTarget(), nil, sampleDraftJSON(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sessionPath(dir), nil, 0o000); err != nil {
		t.Fatal(err)
	}
	if _, _, err := OpenSession(root, ref); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("got %v, want the permission error opening the session file", err)
	}
}

func TestWalkLocalFailsWhenLocalRootIsAFile(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(LocalRoot(root), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := WalkLocal(root); !errors.Is(err, syscall.ENOTDIR) {
		t.Fatalf("got %v, want ENOTDIR listing local/", err)
	}
}
