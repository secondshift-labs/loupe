package selfupdate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/secondshift-labs/loupe/internal/updatecheck"
)

// With no runner, AskMise runs the mise on PATH, and where there is none, it says that mise could not be asked.
func TestAskMiseWithNoMiseOnPath(t *testing.T) {
	t.Setenv("PATH", t.TempDir())

	if a, ok := AskMise(context.Background(), nil, "", "", &Unsupported{Reason: "mise", Path: "/tools/loupe/0.21.0/loupe", Tool: MiseTool, Backend: MiseTool}); ok {
		t.Errorf("AskMise = %+v, true; want false with no mise to ask", a)
	}
}

// Home's own mise.toml, for a working directory outside home, is upgraded with mise -C and home as a word that a
// shell reads whole. Where no such word names home, mise is still asked there, and what names a config there is
// advice that AskMise cannot give, so the caller guesses.
func TestAskMiseNamesAHomeThatAShellWouldSplit(t *testing.T) {
	for name, c := range map[string]struct {
		home, command string
		ok            bool
	}{
		"a plain home":              {"/home/u", "mise -C /home/u upgrade --bump loupe", true},
		"a home with a space":       {"/home/A B", "mise -C '/home/A B' upgrade --bump loupe", true},
		"a home outside ASCII":      {"/home/Zoë", "mise -C '/home/Zoë' upgrade --bump loupe", true},
		"a home with a quote":       {"/home/it's", "", false},
		"a home with a backslash":   {`/home/a\b`, "", false},
		"a home with a format rune": {"/home/a\u202eb", "", false},
	} {
		t.Run(name, func(t *testing.T) {
			u := &Unsupported{Reason: "mise", Path: "/data/mise/installs/loupe/0.21.0/loupe", Tool: "loupe", Backend: MiseTool}
			config := c.home + "/mise.toml"
			run := func(_ context.Context, name string, args ...string) Ran {
				fromHome := len(args) > 1 && args[0] == "-C" && args[1] == c.home
				global := slices.Contains(args, "--global")
				switch {
				case slices.Contains(args, "ls") && fromHome && !global:
					return Ran{Stdout: []byte(`[{"version":"0.21.0","install_path":"/data/mise/installs/loupe/0.21.0","source":{"path":` + strconv.Quote(config) + `}}]`)}
				case slices.Contains(args, "ls"):
					return Ran{Stdout: []byte(`[]`)}
				case slices.Contains(args, "outdated") && fromHome && !global:
					return Ran{Stdout: []byte(`{"loupe":{"latest":"0.22.0","source":{"path":` + strconv.Quote(config) + `}}}`)}
				}
				return Ran{Err: errors.New("mise was asked " + name + " " + strings.Join(args, " "))}
			}

			a, ok := AskMise(context.Background(), run, c.home, "/work", u)
			if ok != c.ok || a.Command != c.command {
				t.Errorf("AskMise = %+v, %v; want command %q, %v", a, ok, c.command, c.ok)
			}
		})
	}
}

// Where a config asks for loupe, and for another copy than the one that runs, as where a copy runs by its path, mise
// cannot say which config this copy is, and AskMise does not say that none asks for loupe: the caller guesses.
func TestAskMiseLeavesACopyThatAnotherIsAskedForToTheGuess(t *testing.T) {
	u := &Unsupported{Reason: "mise", Path: "/data/mise/installs/loupe/0.21.0/loupe", Tool: "loupe", Backend: MiseTool}
	run := func(_ context.Context, _ string, args ...string) Ran {
		if slices.Contains(args, "ls") {
			return Ran{Stdout: []byte(`[{"version":"0.22.0","install_path":"/data/mise/installs/loupe/0.22.0","source":{"path":"/home/u/.config/mise/config.toml"}}]`)}
		}
		return Ran{Err: errors.New("mise was asked " + strings.Join(args, " "))}
	}

	if a, ok := AskMise(context.Background(), run, "/home/u", "/work", u); ok {
		t.Errorf("AskMise = %+v, true; want false for a copy that no config asks for while another is", a)
	}
}

// A session's MISE_<NAME>_VERSION takes the place of every config in mise's answers, with the name's dashes as they
// are or as underscores.
func TestOverridden(t *testing.T) {
	for name, c := range map[string]struct {
		tool, variable string
		want           bool
	}{
		"none":                  {"loupe", "", false},
		"the tool's variable":   {"loupe", "MISE_LOUPE_VERSION", true},
		"dashes as underscores": {"my-loupe", "MISE_MY_LOUPE_VERSION", true},
		"dashes as they are":    {"my-loupe", "MISE_MY-LOUPE_VERSION", true},
		"another tool's":        {"loupe", "MISE_NODE_VERSION", false},
		"a backend's name":      {"github:secondshift-labs/loupe", "MISE_GITHUB:SECONDSHIFT-LABS/LOUPE_VERSION", false},
	} {
		t.Run(name, func(t *testing.T) {
			getenv := func(v string) string {
				if v == c.variable {
					return "0.21.0"
				}
				return ""
			}
			if got := Overridden(getenv, c.tool); got != c.want {
				t.Errorf("Overridden(%q) with %s set = %v, want %v", c.tool, c.variable, got, c.want)
			}
		})
	}
	if Overridden(nil, "loupe") {
		t.Error("Overridden with no getenv = true")
	}
}

// mise is asked with its versions host off, so that it asks the GitHub API itself and reaches no other service
// (Principle III), and Exec gives the program it runs the entries that the context holds.
func TestAskMiseKeepsMiseToTheGitHubAPI(t *testing.T) {
	u := &Unsupported{Reason: "mise", Path: "/data/mise/installs/loupe/0.21.0/loupe", Tool: "loupe", Backend: MiseTool}
	calls := 0
	run := func(ctx context.Context, _ string, args ...string) Ran {
		calls++
		if !slices.Contains(EnvOf(ctx), "MISE_USE_VERSIONS_HOST=false") {
			t.Errorf("mise %q ran with %q, want its versions host off", args, EnvOf(ctx))
		}
		return Ran{Stdout: []byte(`[]`)}
	}
	if _, ok := AskMise(context.Background(), run, "/home/u", "/work", u); !ok || calls == 0 {
		t.Fatalf("AskMise answered %v after %d calls", ok, calls)
	}

	ran := Exec(WithEnv(context.Background(), "LOUPE_TEST_ENV=from the context"), "sh", "-c", `printf %s "$LOUPE_TEST_ENV"`)
	if ran.Err != nil || string(ran.Stdout) != "from the context" {
		t.Errorf("Exec = %q, %v; want the context's entry in the environment", ran.Stdout, ran.Err)
	}
}

// A marker counts only where the binary's owner, or root, owns it: another user who can write a shared directory
// above the binary cannot stop loupe from updating it.
func TestReadMarkerReadsOnlyTheOwnersMarker(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root owns every marker that it writes, and root's markers count")
	}
	path := filepath.Join(t.TempDir(), ".mise.backend.toml")
	if err := os.WriteFile(path, []byte("full = \"github:secondshift-labs/loupe\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	me := uint32(os.Getuid()) //nolint:gosec // G115: a user id fits.
	if _, ok := readMarker(path, me); !ok {
		t.Error("readMarker skipped a marker that the binary's owner owns")
	}
	if _, ok := readMarker(path, me+1); ok {
		t.Error("readMarker read a marker that another user owns")
	}
	// A link to the owner's own marker, which anybody who can write a shared directory above the binary can put
	// there, is not read.
	link := filepath.Join(t.TempDir(), ".mise.backend.toml")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, ok := readMarker(link, me); ok {
		t.Error("readMarker read a marker through a link")
	}
	// Nor is one that a group can write, whose owner says nothing of who changed it.
	if err := os.Chmod(path, 0o664); err != nil {
		t.Fatal(err)
	}
	if _, ok := readMarker(path, me); ok {
		t.Error("readMarker read a marker that a group can write")
	}
}

// lsAnswers is a mise that answers ls from each view with the config that it is given for that view: global for the
// global config from home, here for dir, and home for home's own mise.toml. An empty config lists the install with
// no source, and an answer of "fail" fails.
func lsAnswers(global, here, home string) Runner {
	const install = "/data/mise/installs/loupe/0.21.0"
	entry := func(config string) Ran {
		switch config {
		case "":
			return Ran{Stdout: []byte(`[{"version":"0.21.0","install_path":"` + install + `"}]`)}
		case "fail":
			return Ran{Status: 1}
		}
		return Ran{Stdout: []byte(`[{"version":"0.21.0","install_path":"` + install + `","source":{"path":"` + config + `"}}]`)}
	}
	return func(_ context.Context, _ string, args ...string) Ran {
		fromHome := len(args) > 1 && args[0] == "-C" && args[1] == "/home/u"
		switch {
		case slices.Contains(args, "ls") && fromHome && slices.Contains(args, "--global"):
			return entry(global)
		case slices.Contains(args, "ls") && fromHome:
			return entry(home)
		case slices.Contains(args, "ls"):
			return entry(here)
		}
		return Ran{Stdout: []byte(`{}`)}
	}
}

// uninstall names the mise command for the config that asks for loupe, as mise ls answers, and a command for no
// config in particular where mise cannot say.
func TestMiseUnuseNamesTheConfigsScope(t *testing.T) {
	u := &Unsupported{Reason: "mise", Path: "/data/mise/installs/loupe/0.21.0/loupe", Tool: "loupe", Backend: MiseTool}
	const global = "/home/u/.config/mise/config.toml"
	const unknown = "mise unuse loupe in the config that asks for it, with -g for the global config"
	for name, c := range map[string]struct {
		global, here, home, variable, want string
	}{
		"the global config":                 {global, "", "", "", "mise unuse -g loupe"},
		"a project's config":                {"", "/proj/mise.toml", "", "", "mise unuse --path /proj/mise.toml loupe"},
		"home's own mise.toml":              {"", "", "/home/u/mise.toml", "", "mise unuse --path /home/u/mise.toml loupe"},
		"no config":                         {"", "", "", "", "mise uninstall github:secondshift-labs/loupe@0.21.0"},
		"the global config and a project's": {global, "/proj/mise.toml", "", "", unknown},
		"no answer":                         {"fail", "", "", "", unknown},
		"a session's mise version":          {global, "", "", "MISE_LOUPE_VERSION", unknown},
	} {
		t.Run(name, func(t *testing.T) {
			getenv := func(v string) string {
				if v == c.variable {
					return "0.21.0"
				}
				return ""
			}
			if got := MiseUnuse(context.Background(), lsAnswers(c.global, c.here, c.home), getenv, "/home/u", "/work", u); got != c.want {
				t.Errorf("MiseUnuse = %q, want %q", got, c.want)
			}
		})
	}
}

// Where the global config and a project's, seen from the working directory, both ask for the copy that runs, the
// global command would leave the project's request as it is, and AskMise does not say which config to edit. Where
// the working directory sees the global config itself, the global command stands.
func TestTheSameCopyInTwoConfigsLeavesTheGuess(t *testing.T) {
	u := &Unsupported{Reason: "mise", Path: "/data/mise/installs/loupe/0.21.0/loupe", Tool: "loupe", Backend: MiseTool}
	const global = "/home/u/.config/mise/config.toml"
	for here, ok := range map[string]bool{global: true, "": true, "/proj/mise.toml": false} {
		a, got := AskMise(context.Background(), lsAnswers(global, here, ""), "/home/u", "/work", u)
		if got != ok || (ok && a.Command != "mise upgrade --global --bump loupe") {
			t.Errorf("with %q seen from the working directory: AskMise = %+v, %v; want %v", here, a, got, ok)
		}
	}
}

// loupe runs only a mise that this user or root owns, and that no group and nobody else can write, nor its
// directory.
func TestOnlyATrustedMiseIsRun(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	mise := filepath.Join(dir, "mise")
	if err := os.WriteFile(mise, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "mise")
	if err := os.Symlink(mise, link); err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(mise)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := trustedProgram(link); !ok || got != resolved {
		t.Errorf("trustedProgram(a link to the user's mise) = %q, %v; want the resolved %q, which the caller runs", got, ok, resolved)
	}
	if _, ok := trustedProgram("/bin/sh"); !ok {
		t.Error("trustedProgram refused root's /bin/sh")
	}
	if err := os.Chmod(mise, 0o775); err != nil {
		t.Fatal(err)
	}
	if _, ok := trustedProgram(mise); ok {
		t.Error("trustedProgram took a mise that a group can write")
	}
	if err := os.Chmod(mise, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if _, ok := trustedProgram(mise); ok {
		t.Error("trustedProgram took a mise in a directory that anybody can write")
	}
	// Nor one below a directory that anybody can write, higher up, which could rename the one that holds mise. A sticky
	// one lets nobody rename what another user owns.
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	above := t.TempDir()
	inner := filepath.Join(above, "bin")
	if err := os.Mkdir(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	high := filepath.Join(inner, "mise")
	if err := os.WriteFile(high, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(above, 0o777); err != nil {
		t.Fatal(err)
	}
	if _, ok := trustedProgram(high); ok {
		t.Error("trustedProgram took a mise below a directory that anybody can write")
	}
	if err := os.Chmod(above, 0o777|os.ModeSticky); err != nil {
		t.Fatal(err)
	}
	if _, ok := trustedProgram(high); !ok {
		t.Error("trustedProgram refused a mise below a sticky directory")
	}
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if _, ok := trustedProgram(filepath.Join(dir, "missing")); ok {
		t.Error("trustedProgram took a mise that is not there")
	}
	// Exec runs mise only where it trusts it, by the resolved path that it checked, and runs none where PATH has
	// no mise.
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mise, []byte("#!/bin/sh\nprintf %s \"$0\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(link))
	if ran := Exec(context.Background(), "mise"); ran.Err != nil || string(ran.Stdout) != resolved {
		t.Errorf("Exec(mise) = %q, %v; want the resolved %q run", ran.Stdout, ran.Err, resolved)
	}
	if err := os.Chmod(mise, 0o775); err != nil {
		t.Fatal(err)
	}
	if ran := Exec(context.Background(), "mise"); ran.Err == nil {
		t.Errorf("Exec(mise) ran a mise that a group can write: %q", ran.Stdout)
	}
	t.Setenv("PATH", t.TempDir())
	if ran := Exec(context.Background(), "mise"); ran.Err == nil {
		t.Error("Exec(mise) ran with no mise on PATH")
	}

}

// mise asks a backend's own source for its releases, and Principle III allows the GitHub API alone: for a backend
// whose releases are not GitHub's, AskMise does not ask mise outdated, and the command stands with no release.
func TestAskMiseAsksForReleasesOnlyFromGitHub(t *testing.T) {
	for backend, asks := range map[string]bool{"github:secondshift-labs/loupe": true, "aqua:secondshift-labs/loupe": true, "npm:loupe": false} {
		u := &Unsupported{Reason: "mise", Path: "/data/mise/installs/loupe/0.21.0/loupe", Tool: "loupe", Backend: backend}
		asked := false
		ls := lsAnswers("/home/u/.config/mise/config.toml", "", "")
		run := func(ctx context.Context, name string, args ...string) Ran {
			if slices.Contains(args, "outdated") {
				asked = true
				return Ran{Stdout: []byte(`{"loupe":{"latest":"0.22.0","source":{"path":"/home/u/.config/mise/config.toml"}}}`)}
			}
			return ls(ctx, name, args...)
		}
		a, ok := AskMise(context.Background(), run, "/home/u", "/work", u)
		if !ok || asked != asks || (asks && a.Version != "0.22.0") || (!asks && a.Version != "") {
			t.Errorf("%s: AskMise = %+v, %v, asked mise outdated %v; want asked %v", backend, a, ok, asked, asks)
		}
	}
}

// A lookup writes only while update-check.json holds its own claim, so that one that a later claim took over, as
// after the clock was set back, never passes for the later one.
func TestPublishWritesOnlyUnderItsOwnClaim(t *testing.T) {
	root := t.TempDir()
	e := Env{Root: root}
	mine := time.Date(2026, 12, 12, 6, 0, 0, 0, time.UTC)
	later := mine.Add(-time.Hour)
	if err := updatecheck.Write(updatecheck.CachePath(root), updatecheck.Cache{CheckedAt: later}); err != nil {
		t.Fatal(err)
	}
	if e.publish(context.Background(), mine, func(c *updatecheck.Cache) { c.Latest = "0.22.0" }) {
		t.Error("publish wrote under a claim that a later one took over")
	}
	if c := updatecheck.Read(updatecheck.CachePath(root)); c.Latest != "" {
		t.Errorf("cache = %+v, want no release from the lookup that lost its claim", c)
	}
	// Past the lookup's deadline, publish writes nothing, and waits for no lock.
	expired, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	if e.publish(expired, later, func(c *updatecheck.Cache) { c.Latest = "0.23.0" }) {
		t.Error("publish wrote past the lookup's deadline")
	}
	if !e.publish(context.Background(), later, func(c *updatecheck.Cache) { c.Latest = "0.22.0" }) || updatecheck.Read(updatecheck.CachePath(root)).Latest != "0.22.0" {
		t.Error("publish did not write under its own claim")
	}
}
