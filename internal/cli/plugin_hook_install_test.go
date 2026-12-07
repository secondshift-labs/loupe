package cli

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The install notice of the Claude Code plugin (specs/061-plugin-hooks part 1). The tests run the command that
// hooks.json declares, through sh -c as Claude Code does, with stand-in loupe binaries.

const installNoticeCommand = `sh "${CLAUDE_PLUGIN_ROOT}/hooks/suggest-install.sh"`

// What the agent reads after the line.
const installNoticeForAgent = "Tell the human this when a loupe skill is needed, and do not install loupe or change PATH yourself unless they ask."

// The script the line names, without its scheme, which scripts/check-tests.sh refuses here (see TestInstallScriptURL).
const installNoticeScript = "//secondshift-labs.github.io/loupe/install.sh"

func TestInstallNoticeIsDeclared(t *testing.T) {
	// Another part MAY add its own SessionStart entry, so this one is found by its command.
	var found []pluginHookEntry
	for _, entry := range pluginHooks(t)["SessionStart"] {
		for _, hook := range entry.Hooks {
			if hook.Command == installNoticeCommand {
				found = append(found, entry)
			}
		}
	}
	// A clear or a compaction drops the agent's copy of the line, so it is added again. A resumed session keeps it.
	if len(found) != 1 || found[0].Matcher != "startup|clear|compact" || len(found[0].Hooks) != 1 {
		t.Fatalf("SessionStart entries that run %q = %+v, want one entry for startup|clear|compact with that hook alone", installNoticeCommand, found)
	}
	if hook := found[0].Hooks[0]; hook.Type != "command" || hook.Timeout != 10 {
		t.Errorf("SessionStart hook = %+v, want a command with timeout 10", hook)
	}
}

// installNotice is one machine: a plugin root whose path holds a space, an empty HOME, and a directory first on PATH.
type installNotice struct {
	root, home, bin string
}

// newInstallNotice lays out the plugin root with the repository's script and a manifest at version. An empty version
// writes a manifest without one.
func newInstallNotice(t *testing.T, version string) *installNotice {
	t.Helper()
	n := &installNotice{root: filepath.Join(t.TempDir(), "plugin root"), home: t.TempDir(), bin: t.TempDir()}
	for _, dir := range []string{"hooks", ".claude-plugin"} {
		if err := os.MkdirAll(filepath.Join(n.root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeExecutable(t, filepath.Join(n.root, "hooks", "suggest-install.sh"), readRepoFile(t, "plugin/hooks/suggest-install.sh"))
	manifest := `{"name": "loupe", "description": "x"}`
	if version != "" {
		manifest = "{\n  \"name\": \"loupe\",\n  \"version\": \"" + version + "\",\n  \"description\": \"x\"\n}\n"
	}
	if err := os.WriteFile(filepath.Join(n.root, ".claude-plugin", "plugin.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	return n
}

// standInLoupe writes a loupe into dir that answers --version, or that fails when it does not run.
func standInLoupe(t *testing.T, dir string, runs bool) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "#!/bin/sh\necho 'loupe version 1.2.3'\n"
	if !runs {
		body = "#!/bin/sh\necho 'no version behind this shim' >&2\nexit 1\n"
	}
	writeExecutable(t, filepath.Join(dir, "loupe"), body)
}

// run runs the declared command and checks that it exited 0, printed nothing on stderr, and gave the agent the line
// followed by installNoticeForAgent. It returns the line the human sees, or "" when the hook printed nothing.
func (n *installNotice) run(t *testing.T, env ...string) string {
	t.Helper()
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(sh, "-c", strings.ReplaceAll(installNoticeCommand, "${CLAUDE_PLUGIN_ROOT}", n.root))
	cmd.Dir = t.TempDir()
	cmd.Env = append([]string{"HOME=" + n.home, "PATH=" + n.bin + ":/usr/bin:/bin", "CLAUDE_PLUGIN_ROOT=" + n.root}, env...)
	cmd.Stdin = strings.NewReader(`{"session_id":"s-1","hook_event_name":"SessionStart","source":"startup"}`)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the hook exited with %v, want 0. stderr:\n%s", err, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q, want nothing", stderr.String())
	}
	if stdout.Len() == 0 {
		return ""
	}
	return installNoticeLine(t, stdout.String())
}

// installNoticeLine decodes what the hook printed and returns the line the human sees.
func installNoticeLine(t *testing.T, stdout string) string {
	t.Helper()
	if strings.Count(strings.TrimSpace(stdout), "\n") != 0 {
		t.Errorf("stdout spans more than one line:\n%s", stdout)
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal([]byte(stdout), &keys); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, stdout)
	}
	if len(keys) != 2 || keys["systemMessage"] == nil || keys["hookSpecificOutput"] == nil {
		t.Errorf("stdout has the keys %v, want systemMessage and hookSpecificOutput", slices.Sorted(maps.Keys(keys)))
	}
	var out struct {
		SystemMessage      string `json:"systemMessage"`
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		t.Fatal(err)
	}
	if out.HookSpecificOutput.HookEventName != "SessionStart" {
		t.Errorf("hookEventName = %q, want SessionStart", out.HookSpecificOutput.HookEventName)
	}
	if want := out.SystemMessage + " " + installNoticeForAgent; out.HookSpecificOutput.AdditionalContext != want {
		t.Errorf("additionalContext = %q, want the line and then %q", out.HookSpecificOutput.AdditionalContext, installNoticeForAgent)
	}
	return out.SystemMessage
}

// checkInstallCommand checks that line is lead, then the install command with vars before its sh.
func checkInstallCommand(t *testing.T, line, lead, vars string) {
	t.Helper()
	before, after, ok := strings.Cut(line, " run: curl -fsSL https:")
	if !ok || before != lead || after != installNoticeScript+" | "+vars+" sh" {
		t.Errorf("line = %q\nwant %q, then the install command with %q", line, lead, vars)
	}
}

func TestInstallNoticeGivesThePluginsRelease(t *testing.T) {
	for _, tc := range []struct {
		name, version string
		setup         func(t *testing.T, n *installNotice)
	}{
		{name: "no loupe", version: "1.2.3"},
		{name: "a pre-release", version: "1.3.0-rc.1"},
		{name: "a loupe on PATH that does not run", version: "1.2.3", setup: func(t *testing.T, n *installNotice) {
			standInLoupe(t, n.bin, false)
		}},
		// Installing again would put loupe where it already is.
		{name: "a loupe in the install directory that does not run", version: "1.2.3", setup: func(t *testing.T, n *installNotice) {
			standInLoupe(t, filepath.Join(n.home, ".local", "bin"), false)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := newInstallNotice(t, tc.version)
			if tc.setup != nil {
				tc.setup(t, n)
			}
			lead := "loupe plugin: no loupe on PATH runs, so the loupe skills cannot run. To install loupe " + tc.version + ", the release that matches this plugin,"
			checkInstallCommand(t, n.run(t), lead, "LOUPE_VERSION="+tc.version+" LOUPE_NO_PLUGINS=1")
		})
	}
}

// A version that is missing, or not a release's, would make a command that installs nothing or runs more than the
// install, so the line names the latest release instead.
func TestInstallNoticeWithoutARelease(t *testing.T) {
	for _, version := range []string{"", "latest", "1.2.3/../../x", "1.2.3 x;y", "v1.2.3"} {
		t.Run(version, func(t *testing.T) {
			line := newInstallNotice(t, version).run(t)
			lead := "loupe plugin: no loupe on PATH runs, so the loupe skills cannot run, and the plugin's manifest names no release. To install the latest loupe,"
			checkInstallCommand(t, line, lead, "LOUPE_NO_PLUGINS=1")
		})
	}
}

func TestInstallNoticeIsSilent(t *testing.T) {
	t.Run("loupe runs from PATH", func(t *testing.T) {
		n := newInstallNotice(t, "1.2.3")
		standInLoupe(t, n.bin, true)
		if line := n.run(t); line != "" {
			t.Errorf("line = %q, want nothing", line)
		}
	})
	t.Run("turned off", func(t *testing.T) {
		n := newInstallNotice(t, "1.2.3")
		standInLoupe(t, filepath.Join(n.home, ".local", "bin"), true)
		if line := n.run(t, "LOUPE_NO_INSTALL_HINT=1"); line != "" {
			t.Errorf("line = %q, want nothing", line)
		}
		if line := newInstallNotice(t, "1.2.3").run(t, "LOUPE_NO_INSTALL_HINT=1"); line != "" {
			t.Errorf("with no loupe, line = %q, want nothing", line)
		}
	})
}

// Claude Code can start with a PATH that lacks the directory install.sh installs into, which the person's shell adds.
func TestInstallNoticeFindsALoupeOffPath(t *testing.T) {
	odd := oddInstallDir(t)
	for _, tc := range []struct {
		name   string
		dir    func(n *installNotice) string
		chosen bool // whether LOUPE_INSTALL_DIR names dir
	}{
		{name: "in ~/.local/bin", dir: func(n *installNotice) string { return filepath.Join(n.home, ".local", "bin") }},
		{name: "in LOUPE_INSTALL_DIR", dir: func(n *installNotice) string { return filepath.Join(n.home, "tools dir") }, chosen: true},
		{name: "in a directory that JSON escapes", dir: func(*installNotice) string { return odd }, chosen: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := newInstallNotice(t, "1.2.3")
			dir := tc.dir(n)
			standInLoupe(t, dir, true)
			var env []string
			if tc.chosen {
				env = []string{"LOUPE_INSTALL_DIR=" + dir}
			}
			// JSON could carry a control character escaped, but the line is one line of prose, so the hook drops it.
			shown := strings.ReplaceAll(dir, "\t", "")
			want := "loupe plugin: loupe is installed at " + shown + "/loupe, but running `loupe` does not reach it, so the loupe skills cannot run. Put " + shown + " on the PATH that Claude Code starts with, ahead of any other loupe, and restart Claude Code."
			if line := n.run(t, env...); line != want {
				t.Errorf("line = %q\nwant %q", line, want)
			}
		})
	}
}

// The notice gives the human a command and runs none of it (spec 055: no downloaded code runs unasked).
func TestInstallNoticeChangesNothing(t *testing.T) {
	n := newInstallNotice(t, "1.2.3")
	calls := filepath.Join(t.TempDir(), "calls")
	for _, name := range []string{"curl", "wget", "claude", "codex", "pi"} {
		writeExecutable(t, filepath.Join(n.bin, name), "#!/bin/sh\nprintf '%s\\n' "+name+" >> \""+calls+"\"\n")
	}
	tmp := t.TempDir()
	if line := n.run(t, "TMPDIR="+tmp); line == "" {
		t.Fatal("the hook printed nothing, want the install line")
	}
	if _, err := os.Stat(calls); !os.IsNotExist(err) {
		t.Errorf("the hook ran %q, want no download and no agent", mustRead(t, calls))
	}
	for _, dir := range []string{n.home, tmp} {
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Errorf("%s holds %v (%v), want nothing written", dir, entries, err)
		}
	}
}

// oddInstallDir is a directory whose name holds a quote, a backslash and a tab, which the line must escape or drop.
func oddInstallDir(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "a \"quoted\" dir\\with a backslash\tand a tab")
}

// A host can start a SessionStart hook before PATH is usable, so the script uses shell builtins alone, on each branch
// that prints.
func TestInstallNoticeNeedsNoCommand(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T) []string // the loupe it lays out, and the environment that finds it
	}{
		{name: "no loupe", setup: func(*testing.T) []string { return nil }},
		{name: "a loupe off PATH in a directory that JSON escapes", setup: func(t *testing.T) []string {
			dir := oddInstallDir(t)
			standInLoupe(t, dir, true)
			return []string{"LOUPE_INSTALL_DIR=" + dir}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := newInstallNotice(t, "1.2.3")
			env := tc.setup(t)
			want := n.run(t, env...)

			cmd := exec.Command(sh, filepath.Join(n.root, "hooks", "suggest-install.sh"))
			cmd.Dir = t.TempDir()
			cmd.Env = append([]string{"HOME=" + n.home, "PATH=" + t.TempDir()}, env...)
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			if err := cmd.Run(); err != nil || stderr.Len() != 0 {
				t.Fatalf("with an empty PATH the hook exited with %v and stderr %q, want 0 and nothing", err, stderr.String())
			}
			if got := installNoticeLine(t, stdout.String()); got != want {
				t.Errorf("with an empty PATH the line is %q, want %q", got, want)
			}
		})
	}
}
