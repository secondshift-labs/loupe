package selfupdate

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/secondshift-labs/loupe/internal/updatecheck"
)

type started struct {
	path      string
	args      []string
	dir, log  string
	startings int
}

// background is a fixture whose release is newer, and whose starts are recorded instead of run.
func background(t *testing.T) (*fixture, *started, After) {
	t.Helper()
	f := newFixture(t, "0.21.0")
	f.rel.publish(t, "0.22.0", standIn("0.22.0", 0))
	s := &started{}
	a := After{Auto: true, Tell: true, Start: func(path string, args []string, dir, log string) error {
		s.path, s.args, s.dir, s.log = path, args, dir, log
		s.startings++
		return nil
	}}
	return f, s, a
}

func (f *fixture) after(a After) []string {
	return AfterCommand(context.Background(), f.env, a)
}

func (f *fixture) later(d time.Duration) {
	at := f.env.now().Add(d)
	f.env.Now = func() time.Time { return at }
}

func TestAfterCommandMakesTheDataRoot(t *testing.T) {
	f, s, a := background(t)
	f.env.Root = filepath.Join(t.TempDir(), "new", "root")
	f.after(a)
	if f.rel.lookups() != 1 || s.startings != 1 {
		t.Errorf("%d lookups, %d starts", f.rel.lookups(), s.startings)
	}
}

func TestAfterCommandLooksOnceADay(t *testing.T) {
	f := newFixture(t, "0.21.0")
	f.rel.publish(t, "0.21.0", standIn("0.21.0", 0))
	a := After{Auto: true, Tell: true}
	if lines := f.after(a); len(lines) != 0 {
		t.Errorf("lines = %q", lines)
	}
	cache := updatecheck.Read(updatecheck.CachePath(f.env.Root))
	if cache.Latest != "0.21.0" || !cache.CheckedAt.Equal(f.env.now()) {
		t.Errorf("cache = %+v", cache)
	}
	f.later(updatecheck.CheckInterval - time.Second)
	f.after(a)
	if n := f.rel.lookups(); n != 1 {
		t.Fatalf("lookups within a day = %d, want 1", n)
	}
	f.later(time.Second)
	f.after(a)
	if n := f.rel.lookups(); n != 2 {
		t.Errorf("lookups after a day = %d, want 2", n)
	}
	// A clock set back MUST NOT silence the lookup until the clock catches up.
	f.later(-time.Hour)
	f.after(a)
	if n := f.rel.lookups(); n != 3 {
		t.Errorf("lookups after the clock went back = %d, want 3", n)
	}
}

// A lookup that fails still counts as the day's, so a machine with no network waits at most once a day.
func TestAfterCommandRecordsAFailedLookup(t *testing.T) {
	f := newFixture(t, "0.21.0")
	if err := updatecheck.Write(updatecheck.CachePath(f.env.Root), updatecheck.Cache{Latest: "0.20.0"}); err != nil {
		t.Fatal(err)
	}
	a := After{Auto: true, Tell: true}
	f.after(a)
	f.after(a)
	if n := f.rel.lookups(); n != 1 {
		t.Errorf("lookups = %d, want 1", n)
	}
	if got := updatecheck.Cached(updatecheck.CachePath(f.env.Root)); got != "0.20.0" {
		t.Errorf("the failed lookup lost the cached version: %q", got)
	}
}

func TestAfterCommandBoundsTheLookup(t *testing.T) {
	f := newFixture(t, "0.21.0")
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	t.Cleanup(srv.Close)
	f.env.Releases = srv.URL + "/releases"
	start := time.Now()
	f.after(After{Auto: true, Tell: true})
	if took := time.Since(start); took > updatecheck.LookupTimeout+time.Second {
		t.Errorf("the lookup took %v, want at most about %v", took, updatecheck.LookupTimeout)
	}
}

func TestAfterCommandStartsTheUpdate(t *testing.T) {
	f, s, a := background(t)
	lines := f.after(a)
	want := []string{"loupe 0.22.0 is out, and this is 0.21.0; it is being installed in the background"}
	if strings.Join(lines, "\n") != want[0] {
		t.Errorf("lines = %q, want %q", lines, want)
	}
	target, err := filepath.EvalSymlinks(f.target)
	if err != nil {
		t.Fatal(err)
	}
	if s.path != target || strings.Join(s.args, " ") != "update --background" || s.dir != f.env.Root || s.log != LogPath(f.env.Root) {
		t.Errorf("started %+v", s)
	}
	b := readState(f.env.Root).Background
	if b == nil || b.From != "0.21.0" || b.To != "0.22.0" || !b.StartedAt.Equal(f.env.now()) || b.Outcome != "" {
		t.Fatalf("record = %+v", b)
	}
	if log := readFile(t, LogPath(f.env.Root)); log != "2026-12-06T12:00:00Z loupe 0.21.0 starts `loupe update --background` for 0.22.0\n" {
		t.Errorf("log = %q", log)
	}

	// Within half an hour a second lookup starts nothing, since the first update may still be at work.
	if err := updatecheck.Write(updatecheck.CachePath(f.env.Root), updatecheck.Cache{}); err != nil {
		t.Fatal(err)
	}
	f.later(29 * time.Minute)
	if lines := f.after(a); len(lines) != 0 || s.startings != 1 {
		t.Errorf("a second start within half an hour: lines %q, %d starts", lines, s.startings)
	}

	// Past half an hour the record holds no start back. Without Tell, no command clears it first.
	if err := updatecheck.Write(updatecheck.CachePath(f.env.Root), updatecheck.Cache{}); err != nil {
		t.Fatal(err)
	}
	f.later(2 * time.Minute)
	a.Tell = false
	if f.after(a); s.startings != 2 {
		t.Errorf("no second start after half an hour: %d starts", s.startings)
	}
}

// A command that outlived an update runs the old binary. It starts nothing, since the binary in place has nothing to
// install, and leaves the record of that update for the new binary to report.
func TestAfterCommandStartsNothingFromAnOutlivedBinary(t *testing.T) {
	f, s, a := background(t)
	writeFile(t, f.target, standIn("0.22.0", 0), 0o755)
	record := Background{StartedAt: f.env.now().Add(-25 * time.Hour), From: "0.21.0", To: "0.22.0", Outcome: Installed}
	if err := writeState(f.env.Root, State{Background: &record}); err != nil {
		t.Fatal(err)
	}
	if lines := f.after(a); len(lines) != 0 || s.startings != 0 {
		t.Errorf("lines %q, %d starts", lines, s.startings)
	}
	if b := readState(f.env.Root).Background; b == nil || b.Outcome != Installed || b.From != "0.21.0" {
		t.Errorf("record = %+v, want the install kept for the new binary", b)
	}
}

func TestAfterCommandStartsQuietlyForAnAgent(t *testing.T) {
	f, s, a := background(t)
	a.Tell = false
	if lines := f.after(a); len(lines) != 0 || s.startings != 1 {
		t.Errorf("lines %q, %d starts", lines, s.startings)
	}
}

func TestAfterCommandStartsNothing(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, f *fixture, a *After)
	}{
		{"with auto off", func(_ *testing.T, _ *fixture, a *After) { a.Auto = false }},
		{"for a version on the skip list", func(t *testing.T, f *fixture, _ *After) {
			if err := writeState(f.env.Root, State{Skip: []string{"0.22.0"}}); err != nil {
				t.Fatal(err)
			}
		}},
		{"for a binary that update would refuse", func(t *testing.T, f *fixture, _ *After) {
			renamed := filepath.Join(f.dir, "loupe-old")
			writeFile(t, renamed, standIn("0.21.0", 0), 0o755)
			f.env.Executable = func() (string, error) { return renamed, nil }
		}},
		{"for no newer release", func(t *testing.T, f *fixture, _ *After) {
			f.rel.publish(t, "0.21.0", standIn("0.21.0", 0))
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, s, a := background(t)
			c.setup(t, f, &a)
			if lines := f.after(a); len(lines) != 0 || s.startings != 0 {
				t.Errorf("lines %q, %d starts", lines, s.startings)
			}
			if readState(f.env.Root).Background != nil {
				t.Error("a record was made for an update that did not start")
			}
			if f.rel.lookups() != 1 {
				t.Error("the lookup was not made")
			}
		})
	}
}

func TestAfterCommandUndoesAStartThatFailed(t *testing.T) {
	f, _, a := background(t)
	earlier := &Background{StartedAt: f.env.now().Add(-time.Hour), From: "0.20.0", To: "0.21.0", Outcome: Installed}
	if err := writeState(f.env.Root, State{Background: earlier}); err != nil {
		t.Fatal(err)
	}
	a.Tell = false
	a.Start = func(string, []string, string, string) error { return errors.New("fork failed") }
	if lines := f.after(a); len(lines) != 0 {
		t.Errorf("lines = %q", lines)
	}
	if b := readState(f.env.Root).Background; b == nil || *b != *earlier {
		t.Errorf("record = %+v, want the earlier one back", b)
	}
}

func TestAfterCommandCutsALongLog(t *testing.T) {
	f, _, a := background(t)
	writeFile(t, LogPath(f.env.Root), strings.Repeat("x", logLimit+1), 0o600)
	f.after(a)
	if log := readFile(t, LogPath(f.env.Root)); !strings.HasPrefix(log, "2026-12-06T12:00:00Z loupe 0.21.0 starts") {
		t.Errorf("log starts %q", log[:min(len(log), 40)])
	}
}

func TestAfterCommandSaysHowTheUpdateEnded(t *testing.T) {
	log := "update.log"
	started := time.Date(2026, 12, 6, 11, 0, 0, 0, time.UTC)
	cases := []struct {
		name    string
		running string
		record  Background
		since   time.Duration
		line    string
		over    bool
	}{
		{"installed", "0.22.0", Background{Outcome: Installed}, 0, "loupe updated itself from 0.21.0 to 0.22.0", true},
		{"installed without the plugins", "0.22.0", Background{Outcome: PluginsFailed}, 0, "loupe updated itself from 0.21.0 to 0.22.0, but could not set up the agent plugins; run loupe update, which sets them up again, or read " + log, true},
		{"failed", "0.21.0", Background{Outcome: Failed, Error: "the attestation did not pass"}, 0, "loupe could not update itself to 0.22.0: the attestation did not pass; read " + log, true},
		{"another release since", "0.23.0", Background{Outcome: Installed}, 0, "", true},
		{"the old binary's command, through the swap", "0.21.0", Background{Outcome: Installed}, 0, "", false},
		{"the old binary's command, through a swap without the plugins", "0.21.0", Background{Outcome: PluginsFailed}, 31 * time.Minute, "", false},
		{"at work", "0.21.0", Background{}, 29 * time.Minute, "", false},
		{"at work on the plugins", "0.22.0", Background{}, 29 * time.Minute, "", false},
		{"a plugin step that said nothing", "0.22.0", Background{}, 31 * time.Minute, "loupe updated itself from 0.21.0 to 0.22.0, but did not say how its plugin step ended; run loupe update, which sets up the plugins again, or read " + log, true},
		{"an update that said nothing", "0.21.0", Background{}, 31 * time.Minute, "loupe could not update itself to 0.22.0 and did not say why; run loupe update, which says why, or read " + log, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t, c.running)
			at := started.Add(c.since)
			f.env.Now = func() time.Time { return at }
			// A fresh cache, so that the record is the only thing to do.
			if err := updatecheck.Write(updatecheck.CachePath(f.env.Root), updatecheck.Cache{CheckedAt: at}); err != nil {
				t.Fatal(err)
			}
			record := c.record
			record.StartedAt, record.From, record.To = started, "0.21.0", "0.22.0"
			if err := writeState(f.env.Root, State{Background: &record, Skip: []string{"0.19.0"}}); err != nil {
				t.Fatal(err)
			}
			line := strings.ReplaceAll(c.line, log, LogPath(f.env.Root))

			// An agent's command leaves the word for a person's.
			if lines := f.after(After{Tell: false}); len(lines) != 0 || readState(f.env.Root).Background == nil {
				t.Fatalf("an agent's command: lines %q, record %+v", lines, readState(f.env.Root).Background)
			}
			lines := f.after(After{Tell: true})
			if got := strings.Join(lines, "\n"); got != line {
				t.Errorf("line = %q, want %q", got, line)
			}
			st := readState(f.env.Root)
			if gone := st.Background == nil; gone != c.over {
				t.Errorf("record gone = %v, want %v", gone, c.over)
			}
			if len(st.Skip) != 1 {
				t.Errorf("the skip list changed to %v", st.Skip)
			}
			if again := f.after(After{Tell: true}); c.over && len(again) != 0 {
				t.Errorf("said it twice: %q", again)
			}
			if f.rel.lookups() != 0 {
				t.Error("looked up with a fresh cache")
			}
		})
	}
}

func TestAfterCommandIsSilentOnFailures(t *testing.T) {
	t.Run("a data root that cannot be created", func(t *testing.T) {
		f, s, a := background(t)
		file := filepath.Join(t.TempDir(), "file")
		writeFile(t, file, "", 0o600)
		f.env.Root = filepath.Join(file, "root")
		if lines := f.after(a); len(lines) != 0 || s.startings != 0 || f.rel.lookups() != 0 {
			t.Errorf("lines %q, %d starts, %d lookups", lines, s.startings, f.rel.lookups())
		}
	})
	t.Run("a state lock that another command holds", func(t *testing.T) {
		f, s, a := background(t)
		release, err := lock(filepath.Join(f.env.Root, stateLock), 0)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		start := time.Now()
		if lines := f.after(a); len(lines) != 0 || s.startings != 0 || f.rel.lookups() != 0 {
			t.Errorf("lines %q, %d starts, %d lookups", lines, s.startings, f.rel.lookups())
		}
		// The command does not wait for the lock: another command that holds it does the work.
		if took := time.Since(start); took > time.Second {
			t.Errorf("the command waited %v for the lock", took)
		}
	})
	t.Run("a cache that cannot take the release found", func(t *testing.T) {
		f, s, a := background(t)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			blockWrites(t, f.env.Root)
			_, _ = w.Write(f.rel.files["latest/download/checksums.txt"])
		}))
		t.Cleanup(srv.Close)
		f.env.Releases = srv.URL + "/releases"
		if lines := f.after(a); len(lines) != 0 || s.startings != 0 {
			t.Errorf("lines %q, %d starts", lines, s.startings)
		}
	})
	t.Run("a state lock held through the lookup", func(t *testing.T) {
		f, s, a := background(t)
		lowerStateWait(t)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			holdStateLock(t, f.env.Root)
			_, _ = w.Write(f.rel.files["latest/download/checksums.txt"])
		}))
		t.Cleanup(srv.Close)
		f.env.Releases = srv.URL + "/releases"
		if lines := f.after(a); len(lines) != 0 || s.startings != 0 {
			t.Errorf("lines %q, %d starts", lines, s.startings)
		}
	})
	t.Run("a state lock held as the update starts", func(t *testing.T) {
		f, s, a := background(t)
		lowerStateWait(t)
		// The update finds the binary first, so the lock taken there is held when it records the start.
		f.env.Executable = func() (string, error) {
			holdStateLock(t, f.env.Root)
			return f.target, nil
		}
		if lines := f.after(a); len(lines) != 0 || s.startings != 0 {
			t.Errorf("lines %q, %d starts", lines, s.startings)
		}
	})
	t.Run("a record that cannot be written", func(t *testing.T) {
		f, s, a := background(t)
		if err := os.Mkdir(filepath.Join(f.env.Root, stateFile), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(f.env.Root, stateFile, "keep"), "", 0o644)
		if lines := f.after(a); len(lines) != 0 || s.startings != 0 {
			t.Errorf("lines %q, %d starts", lines, s.startings)
		}
	})
	t.Run("a record that cannot be cleared", func(t *testing.T) {
		f := newFixture(t, "0.22.0")
		record := Background{StartedAt: f.env.now(), From: "0.21.0", To: "0.22.0", Outcome: Installed}
		if err := writeState(f.env.Root, State{Background: &record}); err != nil {
			t.Fatal(err)
		}
		// A directory where the state's temporary file would go makes the write fail.
		blockWrites(t, f.env.Root)
		if lines := f.after(After{Tell: true}); len(lines) != 0 {
			t.Errorf("said %q, though the record stays", lines)
		}
	})
}

func lowerStateWait(t *testing.T) {
	wait := stateWait
	stateWait = 10 * time.Millisecond
	t.Cleanup(func() { stateWait = wait })
}

// holdStateLock takes the state lock, once, and keeps it until the test ends.
func holdStateLock(t *testing.T, root string) {
	path := filepath.Join(root, stateLock)
	if _, err := os.Stat(path + ".held"); err == nil {
		return
	}
	release, err := lock(path, 0)
	if err != nil {
		t.Error(err)
		return
	}
	writeFile(t, path+".held", "", 0o644)
	t.Cleanup(release)
}

// The default start is Detach, which here runs the stand-in binary in its own session.
func TestAfterCommandStartsWithDetach(t *testing.T) {
	f, _, a := background(t)
	a.Start = nil
	if lines := f.after(a); len(lines) != 1 {
		t.Fatalf("lines %q, want the start", lines)
	}
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(readFile(t, LogPath(f.env.Root)), "loupe version 0.21.0") {
		if time.Now().After(deadline) {
			t.Fatalf("the update wrote nothing to its log: %q", readFile(t, LogPath(f.env.Root)))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// blockWrites makes every atomic write in root fail, by taking away the directory's write permission.
func blockWrites(t *testing.T, root string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root writes into any directory")
	}
	// The lock file has to exist first, since it cannot be created afterwards.
	release, err := lock(filepath.Join(root, stateLock), 0)
	if err != nil {
		t.Fatal(err)
	}
	release()
	if err := os.Chmod(root, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0o755) })
}

func TestFinish(t *testing.T) {
	f := newFixture(t, "0.21.0")
	record := func() *Background {
		return &Background{StartedAt: f.env.now(), From: "0.21.0", To: "0.22.0"}
	}
	for _, c := range []struct {
		name               string
		start              *Background
		to, outcome, error string
		want               *Background
	}{
		{"installed", record(), "0.22.1", Installed, "", &Background{StartedAt: f.env.now(), From: "0.21.0", To: "0.22.1", Outcome: Installed}},
		{"failed before a swap", record(), "", Failed, "boom", &Background{StartedAt: f.env.now(), From: "0.21.0", To: "0.22.0", Outcome: Failed, Error: "boom"}},
		{"nothing to install", record(), "", "", "", nil},
		{"no record", nil, "0.22.0", Installed, "", nil},
		{"another binary's record", &Background{From: "0.20.0", To: "0.22.0"}, "0.22.0", Installed, "", &Background{From: "0.20.0", To: "0.22.0"}},
		{"a record that has ended", &Background{From: "0.21.0", To: "0.22.0", Outcome: Failed}, "0.22.0", Installed, "", &Background{From: "0.21.0", To: "0.22.0", Outcome: Failed}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if err := writeState(f.env.Root, State{Background: c.start}); err != nil {
				t.Fatal(err)
			}
			if err := Finish(f.env, c.to, c.outcome, c.error); err != nil {
				t.Fatal(err)
			}
			got := readState(f.env.Root).Background
			if (got == nil) != (c.want == nil) || got != nil && *got != *c.want {
				t.Errorf("record = %+v, want %+v", got, c.want)
			}
		})
	}
	if err := Forget(f.env); err != nil || readState(f.env.Root).Background != nil {
		t.Errorf("Forget: %v, record %+v", err, readState(f.env.Root).Background)
	}
	f.env.Root = filepath.Join(t.TempDir(), "missing")
	if err := Finish(f.env, "", Failed, "x"); err == nil {
		t.Error("recorded into a data root that is not there")
	}
}

func TestDetach(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(t.TempDir(), "update.log")
	if err := Detach("/bin/sh", []string{"-c", `pwd; echo "home=$LOUPE_HOME"; echo detached`}, dir, log); err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		data, _ := os.ReadFile(log)
		if strings.Contains(string(data), "detached") {
			if !strings.Contains(string(data), resolved) && !strings.Contains(string(data), dir) {
				t.Errorf("the child ran outside %s: %q", resolved, data)
			}
			if !strings.Contains(string(data), "home="+dir+"\n") {
				t.Errorf("the child's LOUPE_HOME is not %s: %q", dir, data)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the child wrote nothing to its log: %q", data)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := Detach(filepath.Join(dir, "missing"), nil, dir, log); err == nil {
		t.Error("started a command that is not there")
	}
	if err := Detach("/bin/sh", nil, dir, filepath.Join(dir, "missing", "update.log")); err == nil {
		t.Error("started a command whose log cannot be opened")
	}
}

// For a loupe that mise installed, the lookup asks mise what installs the release, within the lookup's own deadline,
// and keeps the answer with the binary and the directory that it holds for.
func TestAfterCommandKeepsWhatMiseAnswers(t *testing.T) {
	f, _, a := background(t)
	tool := filepath.Join(t.TempDir(), "tools", "loupe")
	path := filepath.Join(tool, "0.21.0", "loupe")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, standIn("0.21.0", 0), 0o755)
	writeFile(t, filepath.Join(tool, ".mise.backend.toml"), "short = \"loupe\"\nfull = \"github:secondshift-labs/loupe\"\n", 0o644)
	f.env.Executable = func() (string, error) { return path, nil }
	f.env.Dir = "/work/project"
	getenv := f.env.getenv
	f.env.Getenv = func(name string) string {
		if name == "HOME" {
			return "/home/u"
		}
		return getenv(name)
	}
	install, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	run := f.env.Run
	f.env.Run = func(ctx context.Context, name string, args ...string) Ran {
		if filepath.Base(name) != "mise" {
			return run(ctx, name, args...)
		}
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > updatecheck.LookupTimeout {
			t.Errorf("mise %q ran past the lookup's deadline", args)
		}
		switch {
		case strings.Contains(strings.Join(args, " "), " ls ") && slices.Contains(args, "/home/u"):
			return Ran{Stdout: []byte(`[]`)}
		case strings.Contains(strings.Join(args, " "), " ls "):
			return Ran{Stdout: []byte(`[{"version":"0.21.0","install_path":"` + install + `","source":{"path":"/work/project/mise.toml"}}]`)}
		case strings.Contains(strings.Join(args, " "), " outdated "):
			return Ran{Stdout: []byte(`{"loupe":{"bump":"0.21.5","source":{"path":"/work/project/mise.toml"}}}`)}
		}
		return Ran{Err: errors.New("mise was asked " + strings.Join(args, " "))}
	}
	f.after(a)
	want := updatecheck.MiseAnswer{Path: path, Dir: "/work/project", Home: "/home/u", Command: "mise upgrade --bump loupe", Config: "/work/project/mise.toml", Version: "0.21.5"}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		want.Path = resolved
	}
	if got := updatecheck.Read(updatecheck.CachePath(f.env.Root)).Mise; got == nil || *got != want {
		t.Errorf("kept %+v, want %+v", got, want)
	}
}

// The claim of a lookup drops mise's answer from an earlier look, so a lookup that fails leaves the warnings to the
// guess, and never to a hold from a day before.
func TestAFailedLookupDropsAnEarlierMiseAnswer(t *testing.T) {
	f := newFixture(t, "0.21.0")
	stale := &updatecheck.MiseAnswer{Path: f.target, Command: "mise upgrade --bump loupe", Held: true}
	if err := os.MkdirAll(f.env.Root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := updatecheck.Write(updatecheck.CachePath(f.env.Root), updatecheck.Cache{Latest: "0.22.0", Mise: stale}); err != nil {
		t.Fatal(err)
	}
	f.after(After{Auto: true, Tell: true})
	if c := updatecheck.Read(updatecheck.CachePath(f.env.Root)); c.CheckedAt.IsZero() || c.Mise != nil {
		t.Errorf("cache = %+v, mise %+v; want the claimed lookup and no answer", c, c.Mise)
	}
}

// The lookup drops mise's answer from an earlier look in the same write that records the release, so a look that
// stops before mise answers never pairs a new release with an old answer.
func TestAfterCommandDropsAnEarlierMiseAnswer(t *testing.T) {
	f := newFixture(t, "0.22.0")
	f.rel.publish(t, "0.22.0", standIn("0.22.0", 0))
	stale := &updatecheck.MiseAnswer{Path: f.target, Command: "mise upgrade --bump loupe", Held: true}
	if err := os.MkdirAll(f.env.Root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := updatecheck.Write(updatecheck.CachePath(f.env.Root), updatecheck.Cache{Latest: "0.21.0", Mise: stale}); err != nil {
		t.Fatal(err)
	}
	f.after(After{Auto: true, Tell: true})
	if c := updatecheck.Read(updatecheck.CachePath(f.env.Root)); c.Latest != "0.22.0" || c.Mise != nil {
		t.Errorf("cache = %+v, mise %+v; want the new release and no answer", c, c.Mise)
	}
}
