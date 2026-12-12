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
}
