package integration

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/secondshift-labs/loupe/internal/selfupdate"
	"github.com/secondshift-labs/loupe/internal/updatecheck"
)

// releasePath is where loupe reads its latest release: that release's checksums.txt, as github.com serves it.
const releasePath = "/" + updatecheck.Owner + "/" + updatecheck.Repo + "/releases/latest/download/checksums.txt"

func (h *harness) releaseLookups() int {
	h.t.Helper()
	n := 0
	for _, r := range h.GH.Requests() {
		if r.Method == "GET" && r.Path == releasePath {
			n++
		}
	}
	return n
}

// seedUpdateCache writes the cache as of the harness's clock, so a command counts it as fresh.
func (h *harness) seedUpdateCache(latest string) {
	h.t.Helper()
	if err := os.MkdirAll(h.Home, 0o755); err != nil {
		h.t.Fatal(err)
	}
	data, err := json.Marshal(map[string]any{"checkedAt": fixedNow(), "latest": latest})
	if err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(updatecheck.CachePath(h.Home), data, 0o644); err != nil {
		h.t.Fatal(err)
	}
}

// installedAs makes the commands run as a binary named loupe in a directory of its own, which update accepts, so the
// lookup after a command can start the background update.
func (h *harness) installedAs() string {
	h.t.Helper()
	path := filepath.Join(h.t.TempDir(), "loupe")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
		h.t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		h.t.Fatal(err)
	}
	h.Executable = path
	return resolved
}

func decodeResult(t *testing.T, stdout string) map[string]any {
	t.Helper()
	var result map[string]any
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("decode %q: %v", stdout, err)
	}
	return result
}

// A loupe that mise installed never updates itself, so the warning names mise's command.
func TestCaptureWarnsAMiseInstallWithMisesCommand(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.Version = "0.19.0"
	h.GH.SetLatestRelease("v0.20.0")
	h.Executable = filepath.Join(t.TempDir(), "mise", "installs", "github-secondshift-labs-loupe", "0.19.0", "loupe")
	if err := os.MkdirAll(filepath.Dir(h.Executable), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.Executable, nil, 0o755); err != nil {
		t.Fatal(err)
	}

	if _, stderr, exit := h.Run("list", "--json"); exit != 0 || stderr != "" {
		t.Fatalf("list: exit %d, stderr %q", exit, stderr)
	}
	_, stderr, exit := h.Run("capture", prURL(), "--json")
	if exit != 0 {
		t.Fatalf("exit %d: %s", exit, stderr)
	}
	if want := "warning: loupe 0.20.0 is available, you have 0.19.0. Ask the human to run mise upgrade --bump github:secondshift-labs/loupe, or mise use -g github:secondshift-labs/loupe@latest where no mise config names loupe\n"; stderr != want {
		t.Errorf("stderr = %q, want %q", stderr, want)
	}
}

// The look after a command asks mise, for a loupe that mise installed, what installs the release, and capture warns
// with that answer without the network. Where mise holds the release back, capture says nothing of it.
func TestCaptureWarnsAMiseInstallWithWhatMiseAnswered(t *testing.T) {
	t.Parallel()
	// elsewhere makes the look run from another directory than capture, whose answer capture does not take.
	for name, c := range map[string]struct {
		outdated, want string
		elsewhere      bool
	}{
		"a release to install":            {`{"loupe":{"bump":"0.20.0","source":{"path":"/home/u/.config/mise/config.toml"}}}`, "warning: loupe 0.20.0 is available, you have 0.19.0. Ask the human to run mise upgrade --global --bump loupe, which installs 0.20.0\n", false},
		"a release mise holds back":       {`{}`, "", false},
		"an answer for another directory": {`{"loupe":{"source":{"path":"/home/u/.config/mise/config.toml"}}}`, "warning: loupe 0.20.0 is available, you have 0.19.0. Ask the human to run mise upgrade --bump loupe, or mise use -g github:secondshift-labs/loupe@latest where no mise config names loupe\n", true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			h.Version = "0.19.0"
			h.GH.SetLatestRelease("v0.20.0")
			tool := filepath.Join(t.TempDir(), "installs", "loupe")
			install := filepath.Join(tool, "0.19.0")
			if err := os.MkdirAll(install, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(tool, ".mise.backend.toml"), []byte("short = \"loupe\"\nfull = \"github:secondshift-labs/loupe\"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			h.Executable = filepath.Join(install, "loupe")
			if err := os.WriteFile(h.Executable, nil, 0o755); err != nil {
				t.Fatal(err)
			}
			resolved, err := filepath.EvalSymlinks(install)
			if err != nil {
				t.Fatal(err)
			}
			h.Env = map[string]string{"HOME": "/home/u"}
			h.Mise = func(args []string) selfupdate.Ran {
				switch {
				case slices.Contains(args, "ls"):
					return selfupdate.Ran{Stdout: []byte(`[{"version":"0.19.0","install_path":"` + resolved + `","source":{"path":"/home/u/.config/mise/config.toml"}}]`)}
				case slices.Contains(args, "outdated"):
					return selfupdate.Ran{Stdout: []byte(c.outdated)}
				}
				return selfupdate.Ran{Err: errors.New("mise was asked " + strings.Join(args, " "))}
			}

			workDir := h.WorkDir
			if c.elsewhere {
				h.WorkDir = t.TempDir()
			}
			if _, stderr, exit := h.Run("list", "--json"); exit != 0 || stderr != "" {
				t.Fatalf("list: exit %d, stderr %q", exit, stderr)
			}
			h.WorkDir = workDir
			stdout, stderr, exit := h.Run("capture", prURL(), "--json")
			if exit != 0 {
				t.Fatalf("exit %d: %s", exit, stderr)
			}
			if stderr != c.want {
				t.Errorf("stderr = %q, want %q", stderr, c.want)
			}
			wantWarnings := 0
			if c.want != "" {
				wantWarnings = 1
			}
			if warnings, _ := decodeResult(t, stdout)["warnings"].([]any); len(warnings) != wantWarnings {
				t.Errorf("warnings = %v", warnings)
			}
		})
	}
}

// The lookup runs after a command's own output, so the capture that follows it is the one that warns.
func TestCaptureWarnsOfTheReleaseAnEarlierLookupFound(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.Version = "0.19.0"
	h.GH.SetLatestRelease("v0.20.0")

	if _, stderr, exit := h.Run("list", "--json"); exit != 0 || stderr != "" {
		t.Fatalf("list: exit %d, stderr %q", exit, stderr)
	}
	if got := updatecheck.Cached(updatecheck.CachePath(h.Home)); got != "0.20.0" {
		t.Fatalf("Cached = %q", got)
	}
	stdout, stderr, exit := h.Run("capture", prURL(), "--json")
	if exit != 0 {
		t.Fatalf("exit %d: %s", exit, stderr)
	}
	if want := "warning: loupe 0.20.0 is available, you have 0.19.0. Ask the human to run loupe update\n"; stderr != want {
		t.Errorf("stderr = %q, want %q", stderr, want)
	}
	warnings, _ := decodeResult(t, stdout)["warnings"].([]any)
	if len(warnings) != 1 || warnings[0] != "update-available" {
		t.Errorf("warnings = %v", warnings)
	}
	if got := h.releaseLookups(); got != 1 {
		t.Errorf("lookups = %d, want the one a day", got)
	}
}

func TestCaptureSaysNothingWithoutANewerRelease(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.Version = "0.20.0"
	h.GH.SetLatestRelease("v0.20.0")

	stdout, stderr, exit := h.Run("capture", prURL(), "--json")
	if exit != 0 || stderr != "" {
		t.Fatalf("exit %d, stderr %q", exit, stderr)
	}
	if _, found := decodeResult(t, stdout)["warnings"]; found {
		t.Errorf("result carries warnings: %s", stdout)
	}
	if got := h.releaseLookups(); got != 1 {
		t.Errorf("lookups = %d, want 1", got)
	}
}

func TestCaptureSurvivesAFailedLookup(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.Version = "0.19.0"
	h.GH.Fail("GET", releasePath, 500)

	if _, stderr, exit := h.Run("capture", prURL(), "--json"); exit != 0 || stderr != "" {
		t.Errorf("exit %d, stderr %q", exit, stderr)
	}
	if got := h.releaseLookups(); got != 1 {
		t.Errorf("lookups = %d, want 1", got)
	}
}

// The command's context ends once the stalled lookup reaches the fake, so the test waits on no timer. selfupdate's
// TestAfterCommandBoundsTheLookup pins the 2s limit itself.
func TestCaptureSurvivesAStalledLookup(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.Version = "0.19.0"
	arrived := h.GH.StallLatestRelease()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-arrived:
			cancel()
		case <-ctx.Done():
		}
	}()
	h.Context = ctx

	start := time.Now()
	_, stderr, exit := h.Run("capture", prURL(), "--json")
	if exit != 0 || stderr != "" {
		t.Errorf("exit %d, stderr %q", exit, stderr)
	}
	if took := time.Since(start); took >= updatecheck.LookupTimeout {
		t.Errorf("capture took %v, so the lookup ran to its limit", took)
	}
	if got := h.releaseLookups(); got != 1 {
		t.Errorf("lookups = %d, want 1", got)
	}
	if got := updatecheck.Cached(updatecheck.CachePath(h.Home)); got != "" {
		t.Errorf("Cached = %q, want nothing from a lookup that never answered", got)
	}
}

func TestCaptureUsesAFreshCacheWithoutALookup(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.Version = "0.19.0"
	h.seedUpdateCache("0.20.0")

	_, stderr, exit := h.Run("capture", prURL(), "--json")
	if exit != 0 {
		t.Fatalf("exit %d: %s", exit, stderr)
	}
	if got := h.releaseLookups(); got != 0 {
		t.Errorf("lookups = %d, want 0", got)
	}
	if !strings.Contains(stderr, "warning: loupe 0.20.0 is available") {
		t.Errorf("stderr = %q", stderr)
	}
}

func TestCommandsSkipTheCheck(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		arrange func(h *harness)
	}{
		{"a dev build", func(h *harness) { h.Version = "" }},
		{"LOUPE_NO_UPDATE_CHECK", func(h *harness) { h.Env["LOUPE_NO_UPDATE_CHECK"] = "1" }},
		{"CI", func(h *harness) { h.Env["CI"] = "true" }},
		{"an installation token", func(h *harness) { h.UseInstallationToken() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			h.Version = "0.19.0"
			h.GH.SetLatestRelease("v0.20.0")
			h.installedAs()
			tc.arrange(h)

			_, stderr, exit := h.Run("capture", prURL(), "--json")
			if exit != 0 || stderr != "" {
				t.Errorf("exit %d, stderr %q", exit, stderr)
			}
			if got := h.releaseLookups(); got != 0 {
				t.Errorf("lookups = %d, want 0", got)
			}
			if got := h.Started(); len(got) != 0 {
				t.Errorf("started %v", got)
			}
		})
	}
}

// A refusal is still a command whose own code ran (FR-001), so the lookup follows it. A usage refusal is not.
func TestARefusedCaptureStillLooks(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.Version = "0.19.0"
	h.GH.SetLatestRelease("v0.20.0")
	h.setPRState("closed")

	_, stderr, exit := h.Run("capture", prURL(), "--json")
	if exit == 0 {
		t.Fatal("capture of a closed pull request exited 0")
	}
	if strings.Contains(stderr, "warning:") || h.releaseLookups() != 1 {
		t.Errorf("stderr %q, lookups %d", stderr, h.releaseLookups())
	}
}

func TestNoLookupFollows(t *testing.T) {
	t.Parallel()
	local := owner + "/" + repo + ":local#1"
	for _, c := range []struct {
		args []string
		env  map[string]string
		// own says that the command reads the latest release itself, so only the lookup's record counts.
		own bool
	}{
		{args: []string{"--version"}},
		{args: []string{"--version", "--json"}},
		{args: []string{"help"}},
		{args: []string{"capture", "--help"}},
		{args: []string{"list", "--bogus"}},
		// A usage refusal from the command's own code, after cobra has parsed the flags.
		{args: []string{"assess", "--json"}},
		{args: []string{"__complete", ""}},
		{args: []string{"show", "--run", local, "--json"}},
		{args: []string{"show", local, "--json"}},
		{args: []string{"show", "--json"}, env: map[string]string{"LOUPE_RUN": local}},
		{args: []string{"capture", "--changed", "--json"}},
		{args: []string{"update", "--json"}, own: true},
		{args: []string{"uninstall", "--json"}},
	} {
		t.Run(strings.Join(c.args, " "), func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			h.Version = "0.19.0"
			h.GH.SetLatestRelease("v0.20.0")
			h.installedAs()
			for k, v := range c.env {
				h.Env[k] = v
			}

			h.Run(c.args...)
			if got := h.releaseLookups(); got != 0 && !c.own {
				t.Errorf("lookups = %d, want 0", got)
			}
			if _, err := os.Stat(updatecheck.CachePath(h.Home)); !os.IsNotExist(err) {
				t.Errorf("the lookup's record was written: %v", err)
			}
			if got := h.Started(); len(got) != 0 {
				t.Errorf("started %v", got)
			}
		})
	}
}

func TestLookupStartsTheBackgroundUpdate(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.Version = "0.19.0"
	h.GH.SetLatestRelease("v0.20.0")
	binary := h.installedAs()
	h.IsTerminal = true

	_, stderr, exit := h.Run("list")
	if exit != 0 {
		t.Fatalf("exit %d: %s", exit, stderr)
	}
	if want := "update: loupe 0.20.0 is out, and this is 0.19.0; it is being installed in the background\n"; !strings.HasSuffix(stderr, want) {
		t.Errorf("stderr = %q, want it to end %q", stderr, want)
	}
	if got, want := h.Started(), [][]string{{binary, "update", "--background"}}; !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("started %q, want %q", got, want)
	}
	if _, err := os.Stat(filepath.Join(h.Home, "update.json")); err != nil {
		t.Errorf("no record of the update: %v", err)
	}
}

// A relative LOUPE_HOME reaches the background update as the absolute root, since it runs in another directory. Not
// parallel: it changes the working directory.
func TestARelativeDataRootStaysTheSameRoot(t *testing.T) {
	h := newHarness(t)
	h.Version = "0.19.0"
	h.GH.SetLatestRelease("v0.20.0")
	h.installedAs()
	t.Chdir(filepath.Dir(h.Home))
	h.Env["LOUPE_HOME"] = filepath.Base(h.Home)

	if _, stderr, exit := h.Run("list"); exit != 0 {
		t.Fatalf("exit %d: %s", exit, stderr)
	}
	if got := h.StartedIn(); !slices.Equal(got, []string{h.Home}) {
		t.Errorf("started in %q, want %q", got, h.Home)
	}
}

func TestNoAutoUpdateKeepsTheLookupAndTheWarnings(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.Version = "0.19.0"
	h.GH.SetLatestRelease("v0.20.0")
	h.installedAs()
	h.Env["LOUPE_NO_AUTO_UPDATE"] = "1"
	h.IsTerminal = true

	if _, stderr, exit := h.Run("list"); exit != 0 || strings.Contains(stderr, "update:") {
		t.Fatalf("exit %d, stderr %q", exit, stderr)
	}
	if h.releaseLookups() != 1 || len(h.Started()) != 0 {
		t.Errorf("lookups %d, started %v", h.releaseLookups(), h.Started())
	}
	if _, stderr, _ := h.Run("capture", prURL(), "--json"); !strings.Contains(stderr, "warning: loupe 0.20.0 is available") {
		t.Errorf("stderr = %q", stderr)
	}
}

// An agent's command, whose stderr is a pipe, leaves the word for the next command a person runs, which says it once.
func TestTheNextTerminalCommandSaysHowTheUpdateEnded(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.Version = "0.20.0"
	h.seedUpdateCache("0.20.0")
	record := map[string]any{"background": map[string]any{
		"startedAt": fixedNow().Add(-time.Hour), "from": "0.19.0", "to": "0.20.0", "outcome": "installed",
	}}
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.Home, "update.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}

	if _, stderr, exit := h.Run("list", "--json"); exit != 0 || stderr != "" {
		t.Fatalf("an agent's command: exit %d, stderr %q", exit, stderr)
	}
	h.IsTerminal = true
	_, stderr, exit := h.Run("list")
	if exit != 0 || !strings.HasSuffix(stderr, "update: loupe updated itself from 0.19.0 to 0.20.0\n") {
		t.Errorf("exit %d, stderr %q", exit, stderr)
	}
	if _, stderr, _ := h.Run("list"); strings.Contains(stderr, "update:") {
		t.Errorf("said it twice: %q", stderr)
	}
}

func TestUpdateCacheLeavesTheDataRootReadersAlone(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.capture()
	h.seedUpdateCache("0.20.0")

	for _, command := range []string{"list", "stats"} {
		stdout, stderr, exit := h.Run(command, "--json")
		if exit != 0 {
			t.Fatalf("%s exit %d: %s", command, exit, stderr)
		}
		if command == "list" && !strings.Contains(stdout, runRef) {
			t.Errorf("list does not show the run: %s", stdout)
		}
	}
	if _, err := os.Stat(filepath.Join(h.Home, "update-check.json")); err != nil {
		t.Errorf("the cache is not at the data root: %v", err)
	}
}

func TestReviewShowsTheCachedUpdate(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.capture()
	h.Version = "0.19.0"
	h.seedUpdateCache("0.20.0")
	h.Env["LANG"] = "en_US.UTF-8"
	before := h.releaseLookups()

	s := h.Start("review", runRef)
	s.WaitFor("↑ loupe 0.20.0 is available, you have 0.19.0: run loupe update")
	s.Press("q")
	if _, stderr, exit := s.Wait(); exit != 0 {
		t.Fatalf("exit %d: %s", exit, stderr)
	}
	// Review reads the pull request for its state (specs/050-pr-state-awareness), but the notice comes from the cache.
	if got := h.releaseLookups(); got != before {
		t.Errorf("review made %d release lookups, want none", got-before)
	}
}

func TestReviewShowsNoNoticeWhenCurrent(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		arrange func(h *harness)
	}{
		{"no cache", func(*harness) {}},
		{"the latest release", func(h *harness) { h.seedUpdateCache("0.19.0") }},
		{"turned off", func(h *harness) {
			h.seedUpdateCache("0.20.0")
			h.Env["LOUPE_NO_UPDATE_CHECK"] = "1"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			h.capture()
			h.Version = "0.19.0"
			tc.arrange(h)

			s := h.Start("review", runRef)
			view := s.WaitFor("Add widgets")
			if strings.Contains(view, "is available") {
				t.Errorf("review shows a notice:\n%s", view)
			}
			s.Press("q")
			if _, stderr, exit := s.Wait(); exit != 0 {
				t.Fatalf("exit %d: %s", exit, stderr)
			}
		})
	}
}
