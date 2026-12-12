package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/secondshift-labs/loupe/internal/refusal"
	"github.com/secondshift-labs/loupe/internal/run"
	"github.com/secondshift-labs/loupe/internal/selfupdate"
	"github.com/secondshift-labs/loupe/internal/updatecheck"
)

// releaseServer serves release files by their path under /releases/, as github.com does.
type releaseServer struct {
	t     *testing.T
	files map[string][]byte
	url   string
}

func newReleaseServer(t *testing.T) *releaseServer {
	t.Helper()
	r := &releaseServer{t: t, files: map[string][]byte{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, ok := r.files[strings.TrimPrefix(req.URL.Path, "/releases/")]
		if !ok {
			http.NotFound(w, req)
			return
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	r.url = srv.URL + "/releases"
	return r
}

func platformArchive(version string) string {
	return fmt.Sprintf("loupe_%s_%s_%s.tar.gz", version, runtime.GOOS, runtime.GOARCH)
}

// publish makes version the latest release, with script, an archive for this platform whose binary reports version
// and which carries script too, and a checksums.txt that covers both.
func (r *releaseServer) publish(version, script string) {
	r.publishBinary(version, script, standInBinary(version))
}

// publishBinary is publish with binary in the archive.
func (r *releaseServer) publishBinary(version, script, binary string) {
	sum := sha256.Sum256([]byte(script))
	archive := standInArchiveOf(r.t, binary, append([]archiveFile{{"install.sh", script, 0o755}}, standInSkills...)...)
	sums := fmt.Sprintf("%s  install.sh\n%s  %s\n", hex.EncodeToString(sum[:]), sha256Hex(archive), platformArchive(version))
	r.files["download/v"+version+"/install.sh"] = []byte(script)
	r.files["download/v"+version+"/"+platformArchive(version)] = archive
	r.files["download/v"+version+"/checksums.txt"] = []byte(sums)
	r.files["latest/download/checksums.txt"] = []byte(sums)
}

// stubScript records the variables it ran with in out, prints a line and exits with status.
func stubScript(out string, status int) string {
	return fmt.Sprintf("#!/bin/sh\nprintf '%%s|%%s|%%s|%%s\\n' \"$LOUPE_VERSION\" \"$LOUPE_INSTALL_DIR\" \"${LOUPE_UNINSTALL:-}\" \"${LOUPE_PLUGINS_ONLY:-}\" > '%s'\necho 'stub script ran'\nexit %d\n", out, status)
}

type selfUpdateFixture struct {
	releases *releaseServer
	deps     Deps
	streams  *streams
	// dir is the resolved directory of the running binary.
	dir string
	// ran is where the stub script records its variables.
	ran     string
	cleanup func()
}

// newSelfUpdateFixture runs loupe as version from a symlink, so a test sees the symlink resolved.
func newSelfUpdateFixture(t *testing.T, version string) *selfUpdateFixture {
	t.Helper()
	root := t.TempDir()
	real := filepath.Join(root, "real")
	link := filepath.Join(root, "link")
	for _, dir := range []string{real, link} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeExecutable(t, filepath.Join(real, "loupe"), standInBinary(version))
	if err := os.Symlink(filepath.Join(real, "loupe"), filepath.Join(link, "loupe")); err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(real)
	if err != nil {
		t.Fatal(err)
	}
	// uninstall looks for loupe on PATH, so a developer's own install MUST NOT reach the test.
	t.Setenv("PATH", "/usr/bin:/bin")
	f := &selfUpdateFixture{releases: newReleaseServer(t), dir: resolved, ran: filepath.Join(root, "ran")}
	f.deps, f.streams = testDeps(t, map[string]string{"LOUPE_HOME": filepath.Join(root, "home")})
	f.deps.Version = version
	f.deps.Releases = f.releases.url
	f.deps.Executable = func() (string, error) { return filepath.Join(link, "loupe"), nil }
	f.deps.UpdateRun = noGitHub(t)
	return f
}

// noGitHub runs a new binary as it is, answers that no archive has an attestation, and fails a test that would run
// codesign, so that no test asks GitHub through gh.
func noGitHub(t *testing.T) selfupdate.Runner {
	return func(ctx context.Context, name string, args ...string) selfupdate.Ran {
		switch filepath.Base(name) {
		case "gh":
			return selfupdate.Ran{Status: 1, Stderr: []byte("HTTP 404")}
		case "codesign":
			t.Errorf("codesign ran: %v", args)
			return selfupdate.Ran{Status: 1}
		case "mise":
			// A mise on the host must not answer for the fixture's install, which then takes the guess.
			return selfupdate.Ran{Status: 1, Stderr: []byte("mise ERROR the test runs no mise")}
		}
		return selfupdate.Exec(ctx, name, args...)
	}
}

// skipAsRoot skips a test that relies on a directory being unwritable, which it never is for root.
func skipAsRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root writes into any directory")
	}
}

func (f *selfUpdateFixture) ranWith(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(f.ran)
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSuffix(string(data), "\n")
}

func TestUpdateRunsTheLatestReleasesScript(t *testing.T) {
	f := newSelfUpdateFixture(t, "0.21.0")
	f.releases.publish("0.22.0", stubScript(f.ran, 0))

	code := Execute(f.deps, []string{"update", "--json"})
	if code != 0 {
		t.Fatalf("exit %d; stdout %q stderr %q", code, f.streams.stdout.String(), f.streams.stderr.String())
	}
	env := decodeOne(t, f.streams.stdout.Bytes())
	if env["command"] != "update" || env["from"] != "0.21.0" || env["to"] != "0.22.0" {
		t.Errorf("result = %v", env)
	}
	if got, want := f.ranWith(t), "0.22.0|"+f.dir+"||1"; got != want {
		t.Errorf("script ran with %q, want %q", got, want)
	}
	if got := mustRead(t, filepath.Join(f.dir, "loupe")); got != standInBinary("0.22.0") {
		t.Errorf("the binary is %q", got)
	}
	if got := mustRead(t, filepath.Join(f.dir, "loupe.previous")); got != standInBinary("0.21.0") {
		t.Errorf("loupe.previous is %q", got)
	}
	if !strings.Contains(f.streams.stderr.String(), "stub script ran") {
		t.Errorf("stderr does not carry the script's output: %q", f.streams.stderr.String())
	}
}

// After a swap the plugins come from the install.sh inside the checked archive, which is handed that archive, so the
// release's own install.sh is never fetched.
func TestUpdateRunsTheScriptInsideTheArchive(t *testing.T) {
	f := newSelfUpdateFixture(t, "0.21.0")
	kept, named := filepath.Join(t.TempDir(), "archive"), filepath.Join(t.TempDir(), "named")
	f.releases.publish("0.22.0", fmt.Sprintf("#!/bin/sh\nprintf '%%s' \"$LOUPE_ARCHIVE\" > '%s'\ncp \"$LOUPE_ARCHIVE\" '%s'\n", named, kept))
	delete(f.releases.files, "download/v0.22.0/install.sh")
	if code := Execute(f.deps, []string{"update"}); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, f.streams.stderr.String())
	}
	if mustRead(t, kept) != string(f.releases.files["download/v0.22.0/"+platformArchive("0.22.0")]) {
		t.Error("the script was not handed the checked archive")
	}
	if _, err := os.Stat(mustRead(t, named)); !os.IsNotExist(err) {
		t.Errorf("the archive handed to the script is still there: %v", err)
	}
}

// A current loupe in a directory the user cannot write, as with sudo into /usr/local/bin, is refused before update
// takes either install lock, so the lock beside the binary never turns the refusal into an error about a lock file.
func TestUpdateRefusesAnUnwritableDirectoryBeforeAnyLock(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	f := newSelfUpdateFixture(t, "0.22.0")
	f.releases.publish("0.22.0", stubScript(f.ran, 0))
	if err := os.Chmod(f.dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(f.dir, 0o755) })
	code := Execute(f.deps, []string{"update", "--json"})
	e, _ := decodeOne(t, f.streams.stdout.Bytes())["error"].(map[string]any)
	details, _ := e["details"].(map[string]any)
	if code != 1 || e["code"] != string(refusal.UpdateUnsupported) || details["reason"] != "not-writable" {
		t.Fatalf("exit %d, error %v; want the not-writable refusal", code, e)
	}
	for _, lock := range []string{filepath.Join(f.dir, "loupe.lock"), filepath.Join(f.deps.Getenv("LOUPE_HOME"), "update-install.lock")} {
		if _, err := os.Stat(lock); !os.IsNotExist(err) {
			t.Errorf("update reached %s: %v", lock, err)
		}
	}
}

func TestUpdateRunsTheScriptWhenAlreadyCurrent(t *testing.T) {
	f := newSelfUpdateFixture(t, "0.22.0")
	f.releases.publish("0.22.0", stubScript(f.ran, 0))
	if code := Execute(f.deps, []string{"update"}); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, f.streams.stderr.String())
	}
	if f.ranWith(t) == "" {
		t.Error("the script did not run")
	}
	if !strings.Contains(f.streams.stdout.String(), "0.22.0") {
		t.Errorf("stdout = %q", f.streams.stdout.String())
	}
}

// The line on stdout names a version change only when one happened.
func TestUpdateSaysWhatItDid(t *testing.T) {
	for _, c := range []struct {
		name, running, inPlace string
		args                   []string
		skip                   bool
		line                   string
	}{
		{name: "installed", running: "0.21.0", args: []string{"update"}, line: "Updated loupe from 0.21.0 to 0.22.0\n"},
		{name: "already current", running: "0.22.0", args: []string{"update"}, line: "loupe 0.22.0 is up to date\n"},
		{name: "another update", running: "0.21.0", inPlace: "0.22.0", args: []string{"update"}, line: "Updated loupe from 0.21.0 to 0.22.0\n"},
		{name: "background, already current", running: "0.22.0", args: []string{"update", "--background"}, line: "loupe 0.22.0 stays in place\n"},
		{name: "background, skipped", running: "0.21.0", args: []string{"update", "--background"}, skip: true, line: "loupe 0.21.0 stays in place\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newSelfUpdateFixture(t, c.running)
			f.releases.publish("0.22.0", stubScript(f.ran, 0))
			if c.inPlace != "" {
				writeExecutable(t, filepath.Join(f.dir, "loupe"), standInBinary(c.inPlace))
			}
			if c.skip {
				f.startedBackground(t, c.running, map[string]any{"skip": []string{"0.22.0"}})
			}
			if code := Execute(f.deps, c.args); code != 0 {
				t.Fatalf("exit %d; stderr %q", code, f.streams.stderr.String())
			}
			if got := f.streams.stdout.String(); got != c.line {
				t.Errorf("stdout = %q, want %q", got, c.line)
			}
		})
	}
}

// miseMarked puts a loupe in a directory of mise's own layout, outside any directory named for mise, with mise's
// marker beside it, and returns the executable that finds it.
func miseMarked(f *selfUpdateFixture, marker string) func() (string, error) {
	tool := filepath.Join(f.dir, "opt", "tools", "loupe-1a2b3c")
	dir := filepath.Join(tool, "0.21.0")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		panic(err)
	}
	if err := os.WriteFile(filepath.Join(tool, ".mise.backend.toml"), []byte(marker), 0o644); err != nil {
		panic(err)
	}
	path := filepath.Join(dir, "loupe")
	if err := os.WriteFile(path, nil, 0o755); err != nil {
		panic(err)
	}
	return func() (string, error) { return path, nil }
}

// misePlays makes the fixture's mise answer for its loupe: global, project and home are the configs that mise ls
// names from home with --global, from the working directory, and from home without it, which finds home's own
// mise.toml. outdated is what mise outdated prints, with stderr beside it, or a failure where failed.
func misePlays(t *testing.T, f *selfUpdateFixture, global, project, home, outdated, stderr string, failed bool) {
	t.Helper()
	path, err := f.deps.Executable()
	if err != nil {
		t.Fatal(err)
	}
	install, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	ls := func(source string) []byte {
		if source == "" {
			return []byte(`[{"version":"0.21.0","install_path":"` + install + `"}]`)
		}
		return []byte(`[{"version":"0.21.0","install_path":"` + install + `","source":{"path":"` + source + `"}}]`)
	}
	run, getenv := f.deps.UpdateRun, f.deps.Getenv
	f.deps.Getenv = func(key string) string {
		if key == "HOME" {
			return "/home/u"
		}
		return getenv(key)
	}
	f.deps.UpdateRun = func(ctx context.Context, name string, args ...string) selfupdate.Ran {
		if filepath.Base(name) != "mise" {
			return run(ctx, name, args...)
		}
		fromHome := len(args) > 1 && args[0] == "-C" && args[1] == "/home/u"
		switch {
		case slices.Contains(args, "ls") && fromHome && slices.Contains(args, "--global"):
			return selfupdate.Ran{Stdout: ls(global)}
		case slices.Contains(args, "ls") && fromHome:
			return selfupdate.Ran{Stdout: ls(home)}
		case slices.Contains(args, "ls"):
			return selfupdate.Ran{Stdout: ls(project)}
		case slices.Contains(args, "outdated") && failed:
			return selfupdate.Ran{Status: 1, Stderr: []byte("mise ERROR offline")}
		case slices.Contains(args, "outdated"):
			return selfupdate.Ran{Stdout: []byte(outdated), Stderr: []byte(stderr)}
		}
		return selfupdate.Ran{Err: errors.New("mise was asked " + strings.Join(args, " "))}
	}
}

// update --check asks mise, for a loupe that it installed, which config asks for it and what installs the release
// there, and names that. Where mise holds the release back, it says so.
func TestUpdateCheckSaysWhatMiseAnswers(t *testing.T) {
	const global = "/home/u/.config/mise/config.toml"
	for name, c := range map[string]struct {
		global, project, home, outdated, stderr string
		failed                                  bool
		line                                    string
	}{
		"the global config":  {global, "", "", `{"node":{"source":{"path":"/other/mise.toml"}},"loupe":{"bump":"0.22.0","source":{"path":"` + global + `"}}}`, "", false, "run mise upgrade --global --bump loupe, which installs 0.22.0"},
		"a project's config": {"", "/proj/mise.toml", "", `{"loupe":{"bump":"0.21.5","source":{"path":"/proj/mise.toml"}}}`, "", false, "run mise upgrade --bump loupe, which installs 0.21.5 and edits /proj/mise.toml"},
		// bump is the request at the config's precision, and latest the release, which the line names.
		"a request of a minor": {global, "", "", `{"loupe":{"bump":"0.22","latest":"0.22.0","source":{"path":"` + global + `"}}}`, "", false, "run mise upgrade --global --bump loupe, which installs 0.22.0"},
		// A project config whose path holds a control character is left out of the line.
		"a config path with a control character": {"", "/proj\\u001b[2Jx/mise.toml", "", `{"loupe":{"latest":"0.22.0","source":{"path":"/proj\u001b[2Jx/mise.toml"}}}`, "", false, "run mise upgrade --bump loupe, which installs 0.22.0"},
		// A request of latest has no bump, and mise names the release in latest.
		"a request of latest": {global, "", "", `{"loupe":{"bump":null,"latest":"0.21.5","source":{"path":"` + global + `"}}}`, "", false, "run mise upgrade --global --bump loupe, which installs 0.21.5"},
		"a held release":      {global, "", "", `{}`, "", false, selfupdate.HeldBack},
		// mise lists loupe from another config than the one that ls named, as where the config changed between
		// the two calls. That is no answer, and the command stands with no release.
		"another config in outdated": {global, "", "", `{"loupe":{"latest":"0.22.0","source":{"path":"/proj/mise.toml"}}}`, "", false, "run mise upgrade --global --bump loupe"},
		// For a project, the line names no config either: the one that ls named may not be the one that the
		// command edits.
		"another config in outdated, for a project": {"", "/proj/mise.toml", "", `{"loupe":{"latest":"0.22.0","source":{"path":"/other/mise.toml"}}}`, "", false, "run mise upgrade --bump loupe"},
		"no config": {"", "", "", `{}`, "", false, "run mise use -g github:secondshift-labs/loupe@latest"},
		// mise prints {} and exits 0 when it could not look the tool up, and says so on stderr in either of two ways.
		// The config that it named still stands, with no release, as it does where mise outdated fails.
		"a lookup that mise could not make":          {global, "", "", `{}`, "mise WARN  Could not check 1 tool for updates: loupe\n", false, "run mise upgrade --global --bump loupe"},
		"a lookup of the latest version that failed": {global, "", "", `{}`, "mise WARN  Error getting latest version for loupe: offline\n", false, "run mise upgrade --global --bump loupe"},
		"an outdated that failed":                    {global, "", "", ``, "", true, "run mise upgrade --global --bump loupe"},
		// From a working directory inside home, mise finds home's own mise.toml itself, and the plain command
		// edits it.
		"a working directory inside home": {"", "/home/u/mise.toml", "", `{"loupe":{"latest":"0.22.0","source":{"path":"/home/u/mise.toml"}}}`, "", false, "run mise upgrade --bump loupe, which installs 0.22.0 and edits /home/u/mise.toml"},
		// Home's own mise.toml, for a working directory outside home, is upgraded there.
		"a mise.toml in home": {"", "", "/home/u/mise.toml", `{"loupe":{"bump":"0.22.0","source":{"path":"/home/u/mise.toml"}}}`, "", false, "run mise -C /home/u upgrade --bump loupe, which installs 0.22.0 and edits /home/u/mise.toml"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSelfUpdateFixture(t, "0.21.0")
			f.releases.publish("0.22.0", stubScript(f.ran, 0))
			f.deps.Executable = miseMarked(f, "short = \"loupe\"\nfull = \"github:secondshift-labs/loupe\"\n")
			f.deps.WorkDir = t.TempDir()
			if name == "a working directory inside home" {
				f.deps.WorkDir = "/home/u/project"
			}
			misePlays(t, f, c.global, c.project, c.home, c.outdated, c.stderr, c.failed)
			if code := Execute(f.deps, []string{"update", "--check"}); code != 0 {
				t.Fatalf("exit %d; stderr %q", code, f.streams.stderr.String())
			}
			if got, want := f.streams.stdout.String(), "loupe 0.22.0 is out, and this is 0.21.0: "+c.line+"\n"; got != want {
				t.Errorf("stdout = %q, want %q", got, want)
			}
		})
	}
}

// A session's MISE_LOUPE_VERSION takes the place of every config in mise's answers, so update --check guesses
// without asking mise.
func TestUpdateCheckGuessesUnderASessionsMiseVersion(t *testing.T) {
	f := newSelfUpdateFixture(t, "0.21.0")
	f.releases.publish("0.22.0", stubScript(f.ran, 0))
	f.deps.Executable = miseMarked(f, "short = \"loupe\"\nfull = \"github:secondshift-labs/loupe\"\n")
	misePlays(t, f, "/home/u/.config/mise/config.toml", "", "", `{"loupe":{"latest":"0.22.0","source":{"path":"/home/u/.config/mise/config.toml"}}}`, "", false)
	getenv := f.deps.Getenv
	f.deps.Getenv = func(key string) string {
		if key == "MISE_LOUPE_VERSION" {
			return "0.21.0"
		}
		return getenv(key)
	}
	if code := Execute(f.deps, []string{"update", "--check"}); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, f.streams.stderr.String())
	}
	want := "loupe 0.22.0 is out, and this is 0.21.0: run mise upgrade --bump loupe, or mise use -g github:secondshift-labs/loupe@latest where no mise config names loupe\n"
	if got := f.streams.stdout.String(); got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
}

// update's refusal of a mise install names a command also where mise has nothing to install, as on a loupe that is
// current already (Principle V).
func TestUpdateRefusalUnderMiseNamesACommand(t *testing.T) {
	f := newSelfUpdateFixture(t, "0.21.0")
	f.deps.Executable = miseMarked(f, "short = \"loupe\"\nfull = \"github:secondshift-labs/loupe\"\n")
	misePlays(t, f, "/home/u/.config/mise/config.toml", "", "", `{}`, "", false)
	code := Execute(f.deps, []string{"update", "--json"})
	if code != 1 {
		t.Fatalf("exit %d, want the refusal", code)
	}
	env := decodeOne(t, f.streams.stdout.Bytes())
	errObj, _ := env["error"].(map[string]any)
	if fix, _ := errObj["fix"].(string); fix != "mise upgrade --global --bump loupe" {
		t.Errorf("fix = %q, want mise's command for the global config; result %v", fix, env)
	}
}

// review's notice reads mise's answer from the last lookup, and says nothing where mise held the release back. An
// answer under another home, whose global config is not this one's, is not taken, and neither is one where the
// session now sets MISE_LOUPE_VERSION, or one more than a day old, from a lookup that capture and review never
// refresh.
func TestReviewNoticeReadsMisesAnswer(t *testing.T) {
	const guess = "loupe 0.22.0 is available, you have 0.21.0: run mise upgrade --bump loupe, or mise use -g github:secondshift-labs/loupe@latest where no mise config names loupe"
	for name, c := range map[string]struct {
		held      bool
		otherHome bool
		override  bool
		age       time.Duration
		want      string
	}{
		"a release to install":         {false, false, false, 0, "loupe 0.22.0 is available, you have 0.21.0: run mise upgrade --global --bump loupe"},
		"a held release":               {true, false, false, 0, ""},
		"an answer under another home": {true, true, false, 0, guess},
		"a session's mise version":     {true, false, true, 0, guess},
		"a hold more than a day old":   {true, false, false, 25 * time.Hour, guess},
		"a hold from the future":       {true, false, false, -2 * time.Hour, guess},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSelfUpdateFixture(t, "0.21.0")
			f.deps.Executable = miseMarked(f, "short = \"loupe\"\nfull = \"github:secondshift-labs/loupe\"\n")
			f.deps.WorkDir = "/work"
			path, err := f.deps.Executable()
			if err != nil {
				t.Fatal(err)
			}
			if path, err = filepath.EvalSymlinks(path); err != nil {
				t.Fatal(err)
			}
			root, err := run.DataRoot(f.deps.Getenv)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(root, 0o755); err != nil {
				t.Fatal(err)
			}
			home := f.deps.home()
			if c.otherHome {
				home = "/home/other"
			}
			if c.override {
				getenv := f.deps.Getenv
				f.deps.Getenv = func(key string) string {
					if key == "MISE_LOUPE_VERSION" {
						return "0.21.0"
					}
					return getenv(key)
				}
			}
			answer := &updatecheck.MiseAnswer{Path: path, Dir: "/work", Home: home, Command: "mise upgrade --global --bump loupe", Held: c.held}
			if err := updatecheck.Write(updatecheck.CachePath(root), updatecheck.Cache{CheckedAt: f.deps.Now().Add(-c.age), Latest: "0.22.0", Mise: answer}); err != nil {
				t.Fatal(err)
			}
			if got := updateNotice(f.deps); got != c.want {
				t.Errorf("updateNotice = %q, want %q", got, c.want)
			}
		})
	}
}

func TestUpdateCheck(t *testing.T) {
	for _, c := range []struct {
		version string
		newer   bool
		text    string
	}{
		{"0.21.0", true, "loupe 0.22.0 is out, and this is 0.21.0: run loupe update\n"},
		{"0.22.0", false, "loupe 0.22.0 is the latest release, and this is 0.22.0\n"},
	} {
		t.Run(c.version, func(t *testing.T) {
			f := newSelfUpdateFixture(t, c.version)
			f.releases.publish("0.22.0", stubScript(f.ran, 0))
			if code := Execute(f.deps, []string{"update", "--check", "--json"}); code != 0 {
				t.Fatalf("exit %d; stderr %q", code, f.streams.stderr.String())
			}
			env := decodeOne(t, f.streams.stdout.Bytes())
			if env["from"] != c.version || env["latest"] != "0.22.0" || env["newer"] != c.newer {
				t.Errorf("result = %v", env)
			}
			f.streams.stdout.Reset()
			if code := Execute(f.deps, []string{"update", "--check"}); code != 0 {
				t.Fatalf("exit %d; stderr %q", code, f.streams.stderr.String())
			}
			if got := f.streams.stdout.String(); got != c.text {
				t.Errorf("stdout = %q, want %q", got, c.text)
			}
			if f.ranWith(t) != "" {
				t.Error("--check ran the install script")
			}
			if got := mustRead(t, filepath.Join(f.dir, "loupe")); got != standInBinary(c.version) {
				t.Errorf("--check changed the binary to %q", got)
			}
		})
	}
	t.Run("no release", func(t *testing.T) {
		f := newSelfUpdateFixture(t, "0.21.0")
		wantCode(t, Execute(f.deps, []string{"update", "--check", "--json"}), f.streams, refusal.Download)
	})
	// update refuses a loupe that mise installed, which never updates itself, so --check names mise's command. An
	// install from before the move to secondshift-labs needs two mise commands, which update names.
	for tool, text := range map[string]string{
		"github-secondshift-labs-loupe": "loupe 0.22.0 is out, and this is 0.21.0: run mise upgrade --bump loupe, or mise use -g github:secondshift-labs/loupe@latest where no mise config names loupe\n",
		"github-eriksaulnier-loupe":     "loupe 0.22.0 is out, and this is 0.21.0: run loupe update\n",
	} {
		t.Run("under mise as "+tool, func(t *testing.T) {
			f := newSelfUpdateFixture(t, "0.21.0")
			f.releases.publish("0.22.0", stubScript(f.ran, 0))
			mised := filepath.Join(t.TempDir(), "mise", "installs", tool, "0.21.0", "loupe")
			if err := os.MkdirAll(filepath.Dir(mised), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(mised, []byte(standInBinary("0.21.0")), 0o755); err != nil {
				t.Fatal(err)
			}
			f.deps.Executable = func() (string, error) { return mised, nil }
			if tool == "github-secondshift-labs-loupe" {
				// An alias in mise's config is the name that mise's marker records, and the one to upgrade.
				if err := os.WriteFile(filepath.Join(filepath.Dir(filepath.Dir(mised)), ".mise.backend.toml"), []byte("short = \"loupe\"\nfull = \"github:secondshift-labs/loupe\"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if code := Execute(f.deps, []string{"update", "--check"}); code != 0 {
				t.Fatalf("exit %d; stderr %q", code, f.streams.stderr.String())
			}
			if got := f.streams.stdout.String(); got != text {
				t.Errorf("stdout = %q, want %q", got, text)
			}
		})
	}
}

// Another update put a new binary in place while this one waited for the lock, so this one installs nothing.
func TestUpdateSeesAnotherUpdate(t *testing.T) {
	f := newSelfUpdateFixture(t, "0.21.0")
	f.releases.publish("0.22.0", stubScript(f.ran, 0))
	writeExecutable(t, filepath.Join(f.dir, "loupe"), standInBinary("0.22.0"))
	if code := Execute(f.deps, []string{"update", "--json"}); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, f.streams.stderr.String())
	}
	if env := decodeOne(t, f.streams.stdout.Bytes()); env["to"] != "0.22.0" {
		t.Errorf("result = %v", env)
	}
	if !strings.Contains(f.streams.stderr.String(), "Another update installed loupe 0.22.0 while this one waited") {
		t.Errorf("stderr = %q", f.streams.stderr.String())
	}
	if f.ranWith(t) != "" {
		t.Error("the script ran, though the other update sets up the plugins")
	}
}

func TestUpdateRefusesAnUnverifiedRelease(t *testing.T) {
	f := newSelfUpdateFixture(t, "0.21.0")
	f.releases.publishBinary("0.22.0", stubScript(f.ran, 0), standInBinary("0.99.0"))
	errObj := wantCode(t, Execute(f.deps, []string{"update", "--json"}), f.streams, refusal.ReleaseUnverified)
	if msg, _ := errObj["message"].(string); !strings.Contains(msg, `printed "loupe version 0.99.0"`) {
		t.Errorf("message = %q", msg)
	}
	if got := mustRead(t, filepath.Join(f.dir, "loupe")); got != standInBinary("0.21.0") {
		t.Errorf("the binary changed to %q", got)
	}
	if f.ranWith(t) != "" {
		t.Error("the script ran for a release that failed its checks")
	}
}

func TestUpdateRefusals(t *testing.T) {
	cases := []struct {
		name       string
		version    string
		setup      func(f *selfUpdateFixture)
		code       refusal.Code
		message    string
		reason     string
		fix        string
		unwritable bool
	}{
		{name: "dev build", version: "dev", code: refusal.UpdateUnsupported, message: "not a release", reason: "not-release"},
		{name: "pre-release", version: "0.22.0-rc.1", code: refusal.UpdateUnsupported, message: "not a release", reason: "not-release"},
		{name: "mise install", version: "0.21.0", code: refusal.UpdateUnsupported, message: "installed by mise", reason: "mise", fix: "mise upgrade --bump github:secondshift-labs/loupe, or mise use -g github:secondshift-labs/loupe@latest where no mise config names loupe", setup: func(f *selfUpdateFixture) {
			dir := filepath.Join(f.dir, ".local", "share", "mise", "installs", "loupe", "0.21.0")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				panic(err)
			}
			path := filepath.Join(dir, "loupe")
			if err := os.WriteFile(path, nil, 0o755); err != nil {
				panic(err)
			}
			f.deps.Executable = func() (string, error) { return path, nil }
		}},
		{name: "mise data dir elsewhere", version: "0.21.0", code: refusal.UpdateUnsupported, message: "installed by mise", reason: "mise", fix: "mise upgrade --bump github:secondshift-labs/loupe, or mise use -g github:secondshift-labs/loupe@latest where no mise config names loupe", setup: func(f *selfUpdateFixture) {
			dir := filepath.Join(f.dir, ".mise", "installs", "github-secondshift-labs-loupe", "0.21.0")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				panic(err)
			}
			path := filepath.Join(dir, "loupe")
			if err := os.WriteFile(path, nil, 0o755); err != nil {
				panic(err)
			}
			f.deps.Executable = func() (string, error) { return path, nil }
		}},
		{name: "mise install from before the move", version: "0.21.0", code: refusal.UpdateUnsupported, message: "installed by mise", reason: "mise", fix: "mise unuse -g github:eriksaulnier/loupe, then mise use -g github:secondshift-labs/loupe@latest", setup: func(f *selfUpdateFixture) {
			dir := filepath.Join(f.dir, ".mise", "installs", "github-eriksaulnier-loupe", "0.21.0")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				panic(err)
			}
			path := filepath.Join(dir, "loupe")
			if err := os.WriteFile(path, nil, 0o755); err != nil {
				panic(err)
			}
			f.deps.Executable = func() (string, error) { return path, nil }
		}},
		// mise's marker in the tool's directory makes any layout and any directory mise's, and names loupe as mise's
		// config does. A marker of the old repository's needs the two commands.
		{name: "mise marker with an alias", version: "0.21.0", code: refusal.UpdateUnsupported, message: "installed by mise", reason: "mise", fix: "mise upgrade --bump loupe, or mise use -g github:secondshift-labs/loupe@latest where no mise config names loupe", setup: func(f *selfUpdateFixture) {
			f.deps.Executable = miseMarked(f, "short = \"loupe\"\nfull = \"github:secondshift-labs/loupe\"\n")
		}},
		{name: "mise marker of the old repository", version: "0.21.0", code: refusal.UpdateUnsupported, message: "installed by mise", reason: "mise", fix: "mise unuse -g github:eriksaulnier/loupe, then mise use -g github:secondshift-labs/loupe@latest", setup: func(f *selfUpdateFixture) {
			f.deps.Executable = miseMarked(f, "short = \"loupe\"\nfull = \"github:eriksaulnier/loupe\"\n")
		}},
		// The identity layout keeps the name in .mise-install.toml, in the install's own directory.
		{name: "mise identity layout", version: "0.21.0", code: refusal.UpdateUnsupported, message: "installed by mise", reason: "mise", fix: "mise upgrade --bump loupe, or mise use -g github:secondshift-labs/loupe@latest where no mise config names loupe", setup: func(f *selfUpdateFixture) {
			dir := filepath.Join(f.dir, "installs", "loupe-hlencrst")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				panic(err)
			}
			receipt := "digest = \"hlencrst\"\ndir = \"loupe-hlencrst\"\nrequested_as = \"loupe\"\n\n[identity]\nbackend = \"github:secondshift-labs/loupe\"\nversion = \"0.21.0\"\n"
			if err := os.WriteFile(filepath.Join(dir, ".mise-install.toml"), []byte(receipt), 0o644); err != nil {
				panic(err)
			}
			path := filepath.Join(dir, "loupe")
			if err := os.WriteFile(path, nil, 0o755); err != nil {
				panic(err)
			}
			f.deps.Executable = func() (string, error) { return path, nil }
		}},
		{name: "directory not writable", version: "0.21.0", code: refusal.UpdateUnsupported, message: "cannot write", reason: "not-writable", unwritable: true, setup: func(f *selfUpdateFixture) {
			f.releases.publish("0.22.0", stubScript(f.ran, 0))
			if err := os.Chmod(f.dir, 0o555); err != nil {
				panic(err)
			}
			f.cleanup = func() { _ = os.Chmod(f.dir, 0o755) }
		}},
		{name: "no release", version: "0.21.0", code: refusal.Download, message: "HTTP 404"},
		{name: "no archive for this platform", version: "0.21.0", code: refusal.Download, message: "names no archive", setup: func(f *selfUpdateFixture) {
			f.releases.files["latest/download/checksums.txt"] = []byte(strings.Repeat("0", 64) + "  loupe_0.22.0_plan9_mips.tar.gz\n")
		}},
		{name: "script not covered", version: "0.22.0", code: refusal.Download, message: "does not cover install.sh", setup: func(f *selfUpdateFixture) {
			f.releases.publish("0.22.0", stubScript(f.ran, 0))
			sums := sha256Hex(f.releases.files["download/v0.22.0/"+platformArchive("0.22.0")]) + "  " + platformArchive("0.22.0") + "\n"
			f.releases.files["download/v0.22.0/checksums.txt"] = []byte(sums)
		}},
		{name: "checksum mismatch", version: "0.22.0", code: refusal.Download, message: "does not match", setup: func(f *selfUpdateFixture) {
			f.releases.publish("0.22.0", stubScript(f.ran, 0))
			f.releases.files["download/v0.22.0/install.sh"] = []byte("#!/bin/sh\necho tampered\n")
		}},
		{name: "script fails", version: "0.21.0", code: refusal.InstallFailed, message: "exited 3", setup: func(f *selfUpdateFixture) {
			f.releases.publish("0.22.0", stubScript(f.ran, 3))
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.unwritable {
				skipAsRoot(t)
			}
			f := newSelfUpdateFixture(t, c.version)
			if c.setup != nil {
				c.setup(f)
			}
			if f.cleanup != nil {
				t.Cleanup(f.cleanup)
			}
			errObj := wantCode(t, Execute(f.deps, []string{"update", "--json"}), f.streams, c.code)
			if msg, _ := errObj["message"].(string); !strings.Contains(msg, c.message) {
				t.Errorf("message %q does not say %q", msg, c.message)
			}
			if fix, _ := errObj["fix"].(string); fix == "" {
				t.Error("the refusal names no fix")
			} else if c.fix != "" && fix != c.fix {
				t.Errorf("fix = %q, want %q", fix, c.fix)
			}
			details, _ := errObj["details"].(map[string]any)
			if c.reason != "" && details["reason"] != c.reason {
				t.Errorf("details = %v, want reason %s", details, c.reason)
			}
			if c.code == refusal.InstallFailed && details["exitStatus"] != float64(3) {
				t.Errorf("details = %v, want exitStatus 3", details)
			}
			if c.code != refusal.InstallFailed && f.ranWith(t) != "" {
				t.Error("the script ran despite the refusal")
			}
		})
	}
}

func TestUninstallRunsItsOwnReleasesScript(t *testing.T) {
	f := newSelfUpdateFixture(t, "0.21.0")
	f.releases.publish("0.21.0", stubScript(f.ran, 0))
	f.releases.publish("0.22.0", "#!/bin/sh\necho 'the latest script MUST NOT run'\nexit 9\n")

	code := Execute(f.deps, []string{"uninstall", "--json"})
	if code != 0 {
		t.Fatalf("exit %d; stdout %q stderr %q", code, f.streams.stdout.String(), f.streams.stderr.String())
	}
	if got, want := f.ranWith(t), "|"+f.dir+"|1|"; got != want {
		t.Errorf("script ran with %q, want %q", got, want)
	}
	env := decodeOne(t, f.streams.stdout.Bytes())
	if env["command"] != "uninstall" || env["version"] != nil {
		t.Errorf("result = %v", env)
	}
	if env["removed"] != "0.21.0" || env["dataRoot"] != f.deps.Getenv("LOUPE_HOME") {
		t.Errorf("result = %v, want removed 0.21.0 and the data root", env)
	}
}

func TestUninstallSaysWhereTheRunsStay(t *testing.T) {
	f := newSelfUpdateFixture(t, "0.21.0")
	f.releases.publish("0.21.0", stubScript(f.ran, 0))
	if code := Execute(f.deps, []string{"uninstall"}); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, f.streams.stderr.String())
	}
	if out := f.streams.stdout.String(); !strings.Contains(out, f.deps.Getenv("LOUPE_HOME")) {
		t.Errorf("stdout does not name the data root: %q", out)
	}
}

func TestUninstallRefusals(t *testing.T) {
	t.Run("dev build", func(t *testing.T) {
		f := newSelfUpdateFixture(t, "dev")
		errObj := wantCode(t, Execute(f.deps, []string{"uninstall", "--json"}), f.streams, refusal.UpdateUnsupported)
		if details, _ := errObj["details"].(map[string]any); details["reason"] != "not-release" {
			t.Errorf("details = %v", details)
		}
	})
	t.Run("mise install", func(t *testing.T) {
		f := newSelfUpdateFixture(t, "0.21.0")
		dir := filepath.Join(f.dir, "mise", "installs", "loupe", "0.21.0")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "loupe")
		writeExecutable(t, path, "")
		f.deps.Executable = func() (string, error) { return path, nil }
		errObj := wantCode(t, Execute(f.deps, []string{"uninstall", "--json"}), f.streams, refusal.UpdateUnsupported)
		if fix, _ := errObj["fix"].(string); !strings.Contains(fix, "mise unuse") {
			t.Errorf("fix = %q, want mise unuse", fix)
		}
	})
	t.Run("mise install that the global config asks for", func(t *testing.T) {
		f := newSelfUpdateFixture(t, "0.21.0")
		f.deps.Executable = miseMarked(f, "short = \"loupe\"\nfull = \"github:secondshift-labs/loupe\"\n")
		misePlays(t, f, "/home/u/.config/mise/config.toml", "", "", `{}`, "", false)
		errObj := wantCode(t, Execute(f.deps, []string{"uninstall", "--json"}), f.streams, refusal.UpdateUnsupported)
		if fix, _ := errObj["fix"].(string); !strings.HasPrefix(fix, "mise unuse -g loupe, then remove the plugins") {
			t.Errorf("fix = %q, want mise unuse -g for the global config", fix)
		}
	})
	t.Run("directory not writable", func(t *testing.T) {
		skipAsRoot(t)
		f := newSelfUpdateFixture(t, "0.21.0")
		if err := os.Chmod(f.dir, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(f.dir, 0o755) })
		errObj := wantCode(t, Execute(f.deps, []string{"uninstall", "--json"}), f.streams, refusal.UpdateUnsupported)
		fix, _ := errObj["fix"].(string)
		if !strings.Contains(fix, "remove "+filepath.Join(f.dir, "loupe")) || strings.Contains(fix, "reinstall") {
			t.Errorf("fix = %q, want removing the binary, not reinstalling", fix)
		}
	})
	t.Run("script fails", func(t *testing.T) {
		f := newSelfUpdateFixture(t, "0.21.0")
		f.releases.publish("0.21.0", stubScript(f.ran, 1))
		wantCode(t, Execute(f.deps, []string{"uninstall", "--json"}), f.streams, refusal.InstallFailed)
	})
}

// An exported LOUPE_UNINSTALL MUST NOT turn an update into an uninstall.
func TestUpdateClearsAnInheritedUninstall(t *testing.T) {
	t.Setenv("LOUPE_UNINSTALL", "1")
	f := newSelfUpdateFixture(t, "0.21.0")
	f.releases.publish("0.22.0", stubScript(f.ran, 0))
	if code := Execute(f.deps, []string{"update"}); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, f.streams.stderr.String())
	}
	if got, want := f.ranWith(t), "0.22.0|"+f.dir+"||1"; got != want {
		t.Errorf("script ran with %q, want %q", got, want)
	}
}

// A symlink on PATH to the removed binary would be left dangling, so uninstall removes it too.
func TestUninstallRemovesASymlinkLeftDangling(t *testing.T) {
	f := newSelfUpdateFixture(t, "0.21.0")
	link, err := f.deps.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(link)+":/usr/bin:/bin")
	f.releases.publish("0.21.0", "#!/bin/sh\nrm -f \"$LOUPE_INSTALL_DIR/loupe\"\n")
	if code := Execute(f.deps, []string{"uninstall"}); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, f.streams.stderr.String())
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Errorf("the symlink %s is still there: %v", link, err)
	}
	if !strings.Contains(f.streams.stderr.String(), "Removed the symlink "+link) {
		t.Errorf("stderr does not name the symlink: %q", f.streams.stderr.String())
	}
}

// A symlink that still reaches a file is not loupe's to remove.
func TestUninstallKeepsASymlinkThatStillResolves(t *testing.T) {
	f := newSelfUpdateFixture(t, "0.21.0")
	link, err := f.deps.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(link)+":/usr/bin:/bin")
	f.releases.publish("0.21.0", stubScript(f.ran, 0))
	if code := Execute(f.deps, []string{"uninstall"}); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, f.streams.stderr.String())
	}
	if _, err := os.Lstat(link); err != nil {
		t.Errorf("the symlink was removed: %v", err)
	}
}

func TestReleasesDefaultsToGitHub(t *testing.T) {
	if got := (Deps{}).releases(); got != DefaultReleases {
		t.Errorf("releases = %q", got)
	}
}

// Each case reaches one failure of finding, downloading or running the script, and names where it stopped.
func TestSelfUpdateFailures(t *testing.T) {
	cases := []struct {
		name    string
		command string
		setup   func(t *testing.T, f *selfUpdateFixture)
		message string
	}{
		{name: "no running binary", command: "update", message: "find the running loupe", setup: func(t *testing.T, f *selfUpdateFixture) {
			f.deps.Executable = func() (string, error) { return "", fmt.Errorf("no such process") }
		}},
		{name: "running binary gone", command: "update", message: "resolve the running loupe", setup: func(t *testing.T, f *selfUpdateFixture) {
			f.deps.Executable = func() (string, error) { return filepath.Join(f.dir, "gone"), nil }
		}},
		{name: "the test binary by default", command: "update", message: "is not named loupe", setup: func(t *testing.T, f *selfUpdateFixture) {
			f.deps.Executable = nil
		}},
		{name: "a release without its own checksums", command: "update", message: "v0.22.0/checksums.txt: HTTP 404", setup: func(t *testing.T, f *selfUpdateFixture) {
			f.releases.publish("0.22.0", stubScript(f.ran, 0))
			delete(f.releases.files, "download/v0.22.0/checksums.txt")
		}},
		{name: "a script the checksums name but the release lacks", command: "update", message: "install.sh: HTTP 404", setup: func(t *testing.T, f *selfUpdateFixture) {
			f.releases.publish("0.21.0", stubScript(f.ran, 0))
			delete(f.releases.files, "download/v0.21.0/install.sh")
		}},
		{name: "an address that does not parse", command: "update", message: "build the request", setup: func(t *testing.T, f *selfUpdateFixture) {
			f.deps.Releases = "%zz"
		}},
		{name: "a server that is not there", command: "update", message: "could not download", setup: func(t *testing.T, f *selfUpdateFixture) {
			srv := httptest.NewServer(http.NotFoundHandler())
			srv.Close()
			f.deps.Releases = srv.URL + "/releases"
		}},
		{name: "a body cut short", command: "update", message: "could not download", setup: func(t *testing.T, f *selfUpdateFixture) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Length", "100")
				_, _ = w.Write([]byte("short"))
			}))
			t.Cleanup(srv.Close)
			f.deps.Releases = srv.URL + "/releases"
		}},
		{name: "no sh", command: "update", message: "run the install script", setup: func(t *testing.T, f *selfUpdateFixture) {
			f.releases.publish("0.22.0", stubScript(f.ran, 0))
			t.Setenv("PATH", "")
		}},
		{name: "update with a data root under a file", command: "update", message: "not a directory", setup: func(t *testing.T, f *selfUpdateFixture) {
			file := filepath.Join(t.TempDir(), "file")
			if err := os.WriteFile(file, nil, 0o644); err != nil {
				t.Fatal(err)
			}
			f.deps.Getenv = func(k string) string {
				if k == "LOUPE_HOME" {
					return filepath.Join(file, "home")
				}
				return ""
			}
		}},
		{name: "update with no data root", command: "update", message: "data root", setup: func(t *testing.T, f *selfUpdateFixture) {
			f.deps.Getenv = func(string) string { return "" }
		}},
		{name: "uninstall with no data root", command: "uninstall", message: "data root", setup: func(t *testing.T, f *selfUpdateFixture) {
			f.deps.Getenv = func(string) string { return "" }
		}},
		{name: "uninstall with no release", command: "uninstall", message: "HTTP 404"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newSelfUpdateFixture(t, "0.21.0")
			if c.setup != nil {
				c.setup(t, f)
			}
			if code := Execute(f.deps, []string{c.command, "--json"}); code == 0 {
				t.Fatalf("exit 0, want a failure; stdout %q", f.streams.stdout.String())
			}
			if out := f.streams.stdout.String() + f.streams.stderr.String(); !strings.Contains(out, c.message) {
				t.Errorf("output does not say %q:\n%s", c.message, out)
			}
		})
	}
}

// A loupe on PATH that is not a symlink to the target is someone else's.
func TestLinkOnPathOnlyNamesASymlinkToTheTarget(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target", "loupe")
	other := filepath.Join(root, "other", "loupe")
	for _, path := range []string{target, other} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		writeExecutable(t, path, standInBinary("0.21.0"))
	}
	resolvedTarget, err := filepath.EvalSymlinks(target)
	if err != nil {
		t.Fatal(err)
	}
	for name, setup := range map[string]func(dir string) (want bool){
		"no loupe":         func(string) bool { return false },
		"a regular file":   func(dir string) bool { writeExecutable(t, filepath.Join(dir, "loupe"), ""); return false },
		"a link elsewhere": func(dir string) bool { mustSymlink(t, other, filepath.Join(dir, "loupe")); return false },
		"a link to target": func(dir string) bool { mustSymlink(t, target, filepath.Join(dir, "loupe")); return true },
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			want := setup(dir)
			t.Setenv("PATH", dir)
			got := linkOnPath(resolvedTarget)
			if want && got != filepath.Join(dir, "loupe") || !want && got != "" {
				t.Errorf("linkOnPath = %q, want a link: %v", got, want)
			}
		})
	}
}

func mustSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

// A dangling symlink loupe cannot remove is named, and the uninstall still succeeds, since the binary is gone.
func TestUninstallWarnsWhenTheSymlinkCannotGo(t *testing.T) {
	skipAsRoot(t)
	f := newSelfUpdateFixture(t, "0.21.0")
	link, err := f.deps.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(link)+":/usr/bin:/bin")
	if err := os.Chmod(filepath.Dir(link), 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Dir(link), 0o755) })
	f.releases.publish("0.21.0", "#!/bin/sh\nrm -f \"$LOUPE_INSTALL_DIR/loupe\"\n")
	if code := Execute(f.deps, []string{"uninstall"}); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, f.streams.stderr.String())
	}
	if !strings.Contains(f.streams.stderr.String(), "warning: could not remove the symlink "+link) {
		t.Errorf("stderr does not warn about the symlink: %q", f.streams.stderr.String())
	}
}

// The script replaces and removes <dir>/loupe, so a binary under another name would be left running or in place.
func TestSelfUpdateRefusesARenamedBinary(t *testing.T) {
	for command, wantFix := range map[string]string{"update": "curl", "uninstall": "by hand"} {
		t.Run(command, func(t *testing.T) {
			f := newSelfUpdateFixture(t, "0.21.0")
			f.releases.publish("0.21.0", stubScript(f.ran, 0))
			renamed := filepath.Join(f.dir, "loupe-0.21.0")
			writeExecutable(t, renamed, standInBinary("0.21.0"))
			f.deps.Executable = func() (string, error) { return renamed, nil }
			errObj := wantCode(t, Execute(f.deps, []string{command, "--json"}), f.streams, refusal.UpdateUnsupported)
			if details, _ := errObj["details"].(map[string]any); details["reason"] != "renamed" {
				t.Errorf("details = %v, want reason renamed", details)
			}
			if fix, _ := errObj["fix"].(string); !strings.Contains(fix, wantFix) {
				t.Errorf("fix = %q, want it to name %q", fix, wantFix)
			}
			if f.ranWith(t) != "" {
				t.Error("the script ran")
			}
		})
	}
}

// startedBackground writes the record a command makes when it starts the background update from version to 0.22.0,
// with the state's other fields, as update.json holds them.
func (f *selfUpdateFixture) startedBackground(t *testing.T, from string, extra map[string]any) {
	t.Helper()
	state := map[string]any{"background": map[string]any{"startedAt": f.deps.Now(), "from": from, "to": "0.22.0"}}
	for k, v := range extra {
		state[k] = v
	}
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	home := f.deps.Getenv("LOUPE_HOME")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "update.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// background returns the record in update.json, or nil when it has none.
func (f *selfUpdateFixture) background(t *testing.T) map[string]any {
	t.Helper()
	var state map[string]any
	if err := json.Unmarshal([]byte(mustRead(t, filepath.Join(f.deps.Getenv("LOUPE_HOME"), "update.json"))), &state); err != nil {
		t.Fatal(err)
	}
	b, _ := state["background"].(map[string]any)
	return b
}

func TestBackgroundUpdateRecordsHowItEnded(t *testing.T) {
	cases := []struct {
		name    string
		running string
		publish func(f *selfUpdateFixture)
		extra   map[string]any
		code    refusal.Code
		binary  string
		// outcome and to are the record's afterwards. An empty outcome means the record is gone.
		outcome, to, error string
	}{
		{name: "installed", running: "0.21.0", publish: func(f *selfUpdateFixture) { f.releases.publish("0.22.0", stubScript(f.ran, 0)) },
			binary: "0.22.0", outcome: "installed", to: "0.22.0"},
		{name: "a newer release since the start", running: "0.21.0", publish: func(f *selfUpdateFixture) { f.releases.publish("0.22.1", stubScript(f.ran, 0)) },
			binary: "0.22.1", outcome: "installed", to: "0.22.1"},
		{name: "installed without the plugins", running: "0.21.0", publish: func(f *selfUpdateFixture) { f.releases.publish("0.22.0", stubScript(f.ran, 1)) },
			code: refusal.InstallFailed, binary: "0.22.0", outcome: "plugins-failed", to: "0.22.0", error: "the install script for loupe 0.22.0 exited 1"},
		{name: "failed", running: "0.21.0", publish: func(f *selfUpdateFixture) {
			f.releases.publishBinary("0.22.0", stubScript(f.ran, 0), standInBinary("0.99.0"))
		}, code: refusal.ReleaseUnverified, binary: "0.21.0", outcome: "failed", to: "0.22.0", error: `printed "loupe version 0.99.0"`},
		{name: "nothing newer", running: "0.22.0", publish: func(f *selfUpdateFixture) { f.releases.publish("0.22.0", stubScript(f.ran, 0)) },
			binary: "0.22.0"},
		{name: "a version on the skip list", running: "0.21.0", publish: func(f *selfUpdateFixture) { f.releases.publish("0.22.0", stubScript(f.ran, 0)) },
			extra: map[string]any{"skip": []string{"0.22.0"}}, binary: "0.21.0"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newSelfUpdateFixture(t, c.running)
			c.publish(f)
			f.startedBackground(t, c.running, c.extra)
			code := Execute(f.deps, []string{"update", "--background", "--json"})
			if c.code == "" && code != 0 {
				t.Fatalf("exit %d; stderr %q", code, f.streams.stderr.String())
			}
			if c.code != "" {
				wantCode(t, code, f.streams, c.code)
			}
			if got := mustRead(t, filepath.Join(f.dir, "loupe")); got != standInBinary(c.binary) {
				t.Errorf("the binary is %q, want %s", got, c.binary)
			}
			b := f.background(t)
			if c.outcome == "" {
				if b != nil {
					t.Errorf("record = %v, want none", b)
				}
				return
			}
			if b == nil || b["outcome"] != c.outcome || b["to"] != c.to || b["from"] != c.running {
				t.Fatalf("record = %v", b)
			}
			if msg, _ := b["error"].(string); !strings.Contains(msg, c.error) || (c.error == "") != (msg == "") {
				t.Errorf("error = %q, want it to hold %q", msg, c.error)
			}
		})
	}
}

// A background update has no person to stop it, so each program it runs is under the bound that InFlight states, and
// a hung one cannot hold the install lock for good.
func TestBackgroundUpdateRunsUnderADeadline(t *testing.T) {
	f := newSelfUpdateFixture(t, "0.21.0")
	f.releases.publish("0.22.0", stubScript(f.ran, 0))
	f.startedBackground(t, "0.21.0", nil)
	run := f.deps.UpdateRun
	var calls, unbounded []string
	f.deps.UpdateRun = func(ctx context.Context, name string, args ...string) selfupdate.Ran {
		calls = append(calls, name)
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > selfupdate.InFlight {
			unbounded = append(unbounded, name+" "+strings.Join(args, " "))
		}
		return run(ctx, name, args...)
	}
	if code := Execute(f.deps, []string{"update", "--background", "--json"}); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, f.streams.stderr.String())
	}
	if len(calls) == 0 {
		t.Fatal("the update ran nothing")
	}
	if len(unbounded) > 0 {
		t.Errorf("ran with no deadline within %s: %q", selfupdate.InFlight, unbounded)
	}
}

// One binary can serve several data roots, so the lock that keeps two installs apart sits beside the binary they
// swap, not in either root.
func TestUpdateLocksBesideTheBinary(t *testing.T) {
	f := newSelfUpdateFixture(t, "0.21.0")
	f.releases.publish("0.22.0", stubScript(f.ran, 0))
	if code := Execute(f.deps, []string{"update", "--json"}); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, f.streams.stderr.String())
	}
	if _, err := os.Stat(filepath.Join(f.dir, "loupe.lock")); err != nil {
		t.Errorf("no install lock beside the binary: %v", err)
	}
	// An older loupe takes only the lock at the data root, so an update takes that one too.
	if _, err := os.Stat(filepath.Join(f.deps.Getenv("LOUPE_HOME"), "update-install.lock")); err != nil {
		t.Errorf("no install lock in the data root: %v", err)
	}
}

// A person reads what their own update says, so it drops the record, and no later command says it again.
func TestUpdateDropsTheBackgroundRecord(t *testing.T) {
	f := newSelfUpdateFixture(t, "0.21.0")
	f.releases.publish("0.22.0", stubScript(f.ran, 0))
	f.startedBackground(t, "0.20.0", nil)
	if code := Execute(f.deps, []string{"update"}); code != 0 {
		t.Fatalf("exit %d; stderr %q", code, f.streams.stderr.String())
	}
	if b := f.background(t); b != nil {
		t.Errorf("record = %v, want none", b)
	}
}

// update accepts only an attestation whose certificate names release.yml as main holds it, so that file MUST hold the
// attest job and run on a push to main.
func TestReleaseWorkflowMakesTheAttestationUpdateAccepts(t *testing.T) {
	path, ref, ok := strings.Cut(strings.TrimPrefix(selfupdate.Signer, "https://github.com/secondshift-labs/loupe/"), "@")
	if !ok || ref != "refs/heads/main" || path == selfupdate.Signer {
		t.Fatalf("Signer = %q, want this repository's workflow at refs/heads/main", selfupdate.Signer)
	}
	workflow := readRepoFile(t, path)
	for _, want := range []string{"branches: [main]", "  attest:\n", "uses: actions/attest@", "attestations: write"} {
		if !strings.Contains(workflow, want) {
			t.Errorf("%s no longer carries %q, and update accepts attestations from it alone", path, want)
		}
	}
}
