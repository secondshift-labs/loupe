package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The stand-in agents keep their state in $FAKE_AGENTS/<agent>.src (the marketplace source), .json (what list
// prints) and .installed (the source the plugin was installed from). Each call is logged, and a line
// "<glob>|<message>" in <agent>.fail makes a matching call print the message and exit 1. Each one refuses a second
// source the way the real command does, as observed in specs/055-update-flow/plan.md.
const fakeAgentPreamble = `#!/bin/sh
agent=${0##*/}
state=$FAKE_AGENTS/$agent
printf '%s %s\n' "$agent" "$*" >> "$FAKE_AGENTS/log"
if [ -f "$state.fail" ]; then
	while IFS='|' read -r pattern message; do
		case "$*" in $pattern)
			printf '%s\n' "$message" >&2
			exit 1
			;;
		esac
	done < "$state.fail"
fi
`

const fakeClaude = fakeAgentPreamble + `case "$*" in
"plugin marketplace list --json")
	if [ -f "$state.json" ]; then cat "$state.json"; else echo '[]'; fi
	;;
"plugin marketplace add "*)
	if [ -f "$state.src" ]; then
		[ "$(cat "$state.src")" = "$4" ] && exit 0
		echo 'Cannot add marketplace "loupe": its source does not match its extraKnownMarketplaces entry' >&2
		exit 1
	fi
	printf '%s' "$4" > "$state.src"
	printf '[\n  {\n    "name": "loupe",\n    "source": "github",\n    "repo": "%s",\n    "ref": "%s"\n  }\n]\n' "${4%@*}" "${4#*@}" > "$state.json"
	;;
"plugin marketplace remove loupe")
	[ -f "$state.src" ] || exit 1
	rm -f "$state.src" "$state.json" "$state.installed"
	;;
"plugin install loupe@loupe")
	[ -f "$state.src" ] || exit 1
	cp "$state.src" "$state.installed"
	;;
*) exit 2 ;;
esac
`

const fakeCodex = fakeAgentPreamble + `case "$*" in
"plugin marketplace list --json")
	if [ -f "$state.json" ]; then cat "$state.json"; else printf '{\n  "marketplaces": []\n}\n'; fi
	;;
"plugin marketplace add "*)
	if [ -f "$state.src" ]; then
		[ "$(cat "$state.src")" = "$4" ] && exit 0
		echo "Error: marketplace 'loupe' is already added from a different source; remove it before adding this source" >&2
		exit 1
	fi
	printf '%s' "$4" > "$state.src"
	printf '{\n  "marketplaces": [\n    {\n      "name": "loupe",\n      "root": "/r",\n      "marketplaceSource": {\n        "sourceType": "git",\n        "source": "%s"\n      }\n    }\n  ]\n}\n' "${4%@*}" > "$state.json"
	;;
"plugin marketplace remove loupe")
	[ -f "$state.src" ] || exit 1
	rm -f "$state.src" "$state.json" "$state.installed"
	;;
"plugin add loupe@loupe")
	[ -f "$state.src" ] || exit 1
	cp "$state.src" "$state.installed"
	;;
*) exit 2 ;;
esac
`

// Real pi keys a package by its repository without the ref: an install replaces the same repository at any ref and
// sits beside another repository, and a remove matches the repository whatever ref was installed. list also prints
// project packages, from pi.project here, which install and remove without -l never touch.
const fakePi = fakeAgentPreamble + `others() {
	[ -f "$state.installed" ] || return 0
	awk -v id="$1" '{ s = $0; sub(/@.*/, "", s) } s != id' "$state.installed"
}
case "$1" in
install)
	kept=$(others "${2%@*}")
	{ [ -n "$kept" ] && printf '%s\n' "$kept"; printf '%s' "$2"; } > "$state.new"
	mv "$state.new" "$state.installed"
	;;
list)
	if [ ! -f "$state.installed" ] && [ ! -f "$state.project" ]; then
		echo 'No packages installed.'
		exit 0
	fi
	if [ -f "$state.installed" ]; then
		echo 'User packages:'
		while IFS= read -r p || [ -n "$p" ]; do printf '  %s\n    /p\n' "$p"; done < "$state.installed"
	fi
	if [ -f "$state.project" ]; then
		echo 'Project packages:'
		printf '  %s\n    /p\n' "$(cat "$state.project")"
	fi
	;;
remove)
	[ -f "$state.installed" ] || exit 1
	kept=$(others "$2")
	[ "$kept" = "$(cat "$state.installed")" ] && exit 1
	if [ -n "$kept" ]; then printf '%s' "$kept" > "$state.installed"; else rm -f "$state.installed"; fi
	;;
*) exit 2 ;;
esac
`

type fakeAgents struct {
	bin   string
	state string
}

// withAgents puts the named stand-ins on a PATH of their own and returns the environment that reaches them.
func (f *installFixture) withAgents(t *testing.T, names ...string) (*fakeAgents, []string) {
	t.Helper()
	root := t.TempDir()
	a := &fakeAgents{bin: filepath.Join(root, "bin"), state: filepath.Join(root, "state")}
	for _, dir := range []string{a.bin, a.state} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	scripts := map[string]string{"claude": fakeClaude, "codex": fakeCodex, "pi": fakePi}
	for _, name := range names {
		writeExecutable(t, filepath.Join(a.bin, name), scripts[name])
	}
	return a, []string{"PATH=" + f.bin + ":" + f.target + ":" + a.bin + ":/usr/bin:/bin", "FAKE_AGENTS=" + a.state}
}

func (a *fakeAgents) write(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(a.state, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (a *fakeAgents) seedClaude(t *testing.T, src, entry string) {
	t.Helper()
	a.write(t, "claude.src", src)
	a.write(t, "claude.json", "[\n  {\n    \"name\": \"loupe\",\n"+entry+"\n  }\n]\n")
	a.write(t, "claude.installed", src)
}

func (a *fakeAgents) seedCodex(t *testing.T, src, sourceType, source string) {
	t.Helper()
	a.write(t, "codex.src", src)
	a.write(t, "codex.json", fmt.Sprintf("{\n  \"marketplaces\": [\n    {\n      \"name\": \"loupe\",\n      \"root\": \"/r\",\n      \"marketplaceSource\": {\n        \"sourceType\": %q,\n        \"source\": %q\n      }\n    }\n  ]\n}\n", sourceType, source))
	a.write(t, "codex.installed", src)
}

func (a *fakeAgents) fail(t *testing.T, agent, pattern, message string) {
	t.Helper()
	a.write(t, agent+".fail", pattern+"|"+message+"\n")
}

func (a *fakeAgents) log(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(a.state, "log"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

func (a *fakeAgents) installed(t *testing.T, agent string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(a.state, agent+".installed"))
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func assertCalls(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("agent calls:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

var (
	claudeFresh = []string{
		"claude plugin marketplace list --json",
		"claude plugin marketplace add secondshift-labs/loupe@v1.2.3",
		"claude plugin install loupe@loupe",
	}
	codexFresh = []string{
		"codex plugin marketplace list --json",
		"codex plugin marketplace add secondshift-labs/loupe@v1.2.3",
		"codex plugin add loupe@loupe",
	}
	piFresh = []string{"pi list", "pi install git:github.com/secondshift-labs/loupe@v1.2.3"}
)

func (f *installFixture) latest(t *testing.T) {
	t.Helper()
	f.publish(t, "1.2.3", standInBinary("1.2.3"))
	f.markLatest(t, "1.2.3")
}

// Every agent found gets the plugin at the binary's tag, with one line each.
func TestInstallScriptPluginsEveryAgent(t *testing.T) {
	f := newInstallFixture(t)
	f.latest(t)
	agents, env := f.withAgents(t, "claude", "codex", "pi")

	stdout, stderr, err := f.run(t, env...)
	if err != nil {
		t.Fatalf("install failed: %v\n%s", err, stderr)
	}
	assertCalls(t, agents.log(t), slices.Concat(claudeFresh, codexFresh, piFresh)...)
	for agent, want := range map[string]string{
		"claude": "secondshift-labs/loupe@v1.2.3",
		"codex":  "secondshift-labs/loupe@v1.2.3",
		"pi":     "git:github.com/secondshift-labs/loupe@v1.2.3",
	} {
		if got := agents.installed(t, agent); got != want {
			t.Errorf("%s plugin installed from %q, want %q", agent, got, want)
		}
	}
	for _, want := range []string{"Claude Code: loupe plugin v1.2.3", "Codex: loupe plugin v1.2.3", "Pi: loupe plugin v1.2.3"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout does not say %q:\n%s", want, stdout)
		}
	}
	if strings.Contains(stdout, "No Claude Code") {
		t.Errorf("stdout says no agent was found:\n%s", stdout)
	}
	if stderr != "" {
		t.Errorf("stderr = %q, want nothing", stderr)
	}
}

func TestInstallScriptPluginsEachAgentAlone(t *testing.T) {
	for agent, want := range map[string][]string{"claude": claudeFresh, "codex": codexFresh, "pi": piFresh} {
		t.Run(agent, func(t *testing.T) {
			f := newInstallFixture(t)
			f.latest(t)
			agents, env := f.withAgents(t, agent)
			if _, stderr, err := f.run(t, env...); err != nil {
				t.Fatalf("install failed: %v\n%s", err, stderr)
			}
			assertCalls(t, agents.log(t), want...)
		})
	}
}

func TestInstallScriptPluginsNoAgent(t *testing.T) {
	f := newInstallFixture(t)
	f.latest(t)
	stdout, stderr, err := f.run(t)
	if err != nil {
		t.Fatalf("install failed: %v\n%s", err, stderr)
	}
	lines := strings.Split(strings.TrimSuffix(stdout, "\n"), "\n")
	if last := lines[len(lines)-1]; !strings.HasPrefix(last, "No Claude Code, Codex, Pi or Antigravity found") || !strings.Contains(last, "docs/install.md#the-agent-plugin") {
		t.Errorf("last line = %q, want the no-agent line with the plugin docs", last)
	}
}

// CI and the opt-out reach no agent, and the output still says where the plugin docs are.
func TestInstallScriptPluginsSkipped(t *testing.T) {
	for _, variable := range []string{"CI=true", "LOUPE_NO_PLUGINS=1"} {
		t.Run(variable, func(t *testing.T) {
			f := newInstallFixture(t)
			f.latest(t)
			agents, env := f.withAgents(t, "claude", "codex", "pi")
			skills := f.withAntigravity(t)
			stdout, stderr, err := f.run(t, append(env, variable)...)
			if err != nil {
				t.Fatalf("install failed: %v\n%s", err, stderr)
			}
			assertCalls(t, agents.log(t))
			if got := listDir(t, skills); got != "(no directory)" {
				t.Errorf("Antigravity skills directory holds %s, want nothing", got)
			}
			if !strings.Contains(stdout, "Skipped the agent plugins") {
				t.Errorf("stdout does not say the plugins were skipped:\n%s", stdout)
			}
		})
	}
}

// A plugin at the tag stays, so a second run removes and adds nothing.
func TestInstallScriptPluginsSecondRunChangesNothing(t *testing.T) {
	f := newInstallFixture(t)
	f.latest(t)
	agents, env := f.withAgents(t, "claude", "codex", "pi")
	if _, stderr, err := f.run(t, env...); err != nil {
		t.Fatalf("first install failed: %v\n%s", err, stderr)
	}
	first := len(agents.log(t))
	if _, stderr, err := f.run(t, env...); err != nil {
		t.Fatalf("second install failed: %v\n%s", err, stderr)
	}
	assertCalls(t, agents.log(t)[first:],
		"claude plugin marketplace list --json",
		"claude plugin install loupe@loupe",
		"codex plugin marketplace list --json",
		"codex plugin marketplace add secondshift-labs/loupe@v1.2.3",
		"codex plugin add loupe@loupe",
		"pi list",
		"pi install git:github.com/secondshift-labs/loupe@v1.2.3",
	)
}

// A Claude Code marketplace from main, an older tag or another repo is replaced, which leaves one copy at the tag.
func TestInstallScriptPluginsReplaceClaudeSource(t *testing.T) {
	for name, seed := range map[string]struct{ src, entry string }{
		"main":       {"secondshift-labs/loupe", `    "source": "github",` + "\n" + `    "repo": "secondshift-labs/loupe"`},
		"older tag":  {"secondshift-labs/loupe@v1.0.0", `    "source": "github",` + "\n" + `    "repo": "secondshift-labs/loupe",` + "\n" + `    "ref": "v1.0.0"`},
		"other repo": {"someone/loupe@v1.2.3", `    "source": "github",` + "\n" + `    "repo": "someone/loupe",` + "\n" + `    "ref": "v1.2.3"`},
	} {
		t.Run(name, func(t *testing.T) {
			f := newInstallFixture(t)
			f.latest(t)
			agents, env := f.withAgents(t, "claude")
			agents.seedClaude(t, seed.src, seed.entry)
			if _, stderr, err := f.run(t, env...); err != nil {
				t.Fatalf("install failed: %v\n%s", err, stderr)
			}
			assertCalls(t, agents.log(t),
				"claude plugin marketplace list --json",
				"claude plugin marketplace remove loupe",
				"claude plugin marketplace add secondshift-labs/loupe@v1.2.3",
				"claude plugin install loupe@loupe",
			)
			if got := agents.installed(t, "claude"); got != "secondshift-labs/loupe@v1.2.3" {
				t.Errorf("plugin installed from %q", got)
			}
		})
	}
}

// Codex lists no ref, so its add answers whether the source differs.
func TestInstallScriptPluginsReplaceCodexSource(t *testing.T) {
	f := newInstallFixture(t)
	f.latest(t)
	agents, env := f.withAgents(t, "codex")
	agents.seedCodex(t, "secondshift-labs/loupe@v1.0.0", "git", "https://github.com/secondshift-labs/loupe.git")
	if _, stderr, err := f.run(t, env...); err != nil {
		t.Fatalf("install failed: %v\n%s", err, stderr)
	}
	assertCalls(t, agents.log(t),
		"codex plugin marketplace list --json",
		"codex plugin marketplace add secondshift-labs/loupe@v1.2.3",
		"codex plugin marketplace remove loupe",
		"codex plugin marketplace add secondshift-labs/loupe@v1.2.3",
		"codex plugin add loupe@loupe",
	)
	if got := agents.installed(t, "codex"); got != "secondshift-labs/loupe@v1.2.3" {
		t.Errorf("plugin installed from %q", got)
	}
}

// mise run link points a marketplace at a worktree, and the script leaves it alone.
func TestInstallScriptPluginsSkipLocalMarketplace(t *testing.T) {
	f := newInstallFixture(t)
	f.latest(t)
	agents, env := f.withAgents(t, "claude", "codex")
	agents.seedClaude(t, "/work/loupe", `    "source": "directory",`+"\n"+`    "path": "/work/loupe"`)
	agents.seedCodex(t, "/work/loupe", "local", "/work/loupe")
	stdout, stderr, err := f.run(t, env...)
	if err != nil {
		t.Fatalf("install failed: %v\n%s", err, stderr)
	}
	assertCalls(t, agents.log(t), "claude plugin marketplace list --json", "codex plugin marketplace list --json")
	for _, want := range []string{"Claude Code: skipped", "Codex: skipped"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout does not say %q:\n%s", want, stdout)
		}
	}
	if agents.installed(t, "claude") != "/work/loupe" || agents.installed(t, "codex") != "/work/loupe" {
		t.Error("a local marketplace changed")
	}
}

// A pinned pre-release pins the plugins to the same tag.
func TestInstallScriptPluginsFollowPin(t *testing.T) {
	f := newInstallFixture(t)
	f.publish(t, "1.3.0-rc.1", standInBinary("1.3.0-rc.1"))
	agents, env := f.withAgents(t, "claude", "pi")
	if _, stderr, err := f.run(t, append(env, "LOUPE_VERSION=1.3.0-rc.1")...); err != nil {
		t.Fatalf("install failed: %v\n%s", err, stderr)
	}
	if got := agents.installed(t, "claude"); got != "secondshift-labs/loupe@v1.3.0-rc.1" {
		t.Errorf("claude plugin installed from %q", got)
	}
	if got := agents.installed(t, "pi"); got != "git:github.com/secondshift-labs/loupe@v1.3.0-rc.1" {
		t.Errorf("pi plugin installed from %q", got)
	}
}

// loupe update puts the binary in place itself, then runs the script for the plugins alone (specs/062-auto-update).
func TestInstallScriptPluginsOnly(t *testing.T) {
	for _, c := range []struct {
		name     string
		existing bool
	}{
		{"over a binary", true},
		{"with no binary", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newInstallFixture(t)
			f.latest(t)
			existing := ""
			if c.existing {
				existing = f.placeExisting(t)
			}
			agents, env := f.withAgents(t, "claude")
			stdout, stderr, err := f.run(t, append(env, "LOUPE_PLUGINS_ONLY=1", "LOUPE_VERSION=1.2.3")...)
			if err != nil {
				t.Fatalf("plugins-only run failed: %v\n%s", err, stderr)
			}
			if got := agents.installed(t, "claude"); got != "secondshift-labs/loupe@v1.2.3" {
				t.Errorf("claude plugin installed from %q", got)
			}
			if strings.Contains(stdout, "Installed") {
				t.Errorf("stdout says the binary was installed:\n%s", stdout)
			}
			binary := filepath.Join(f.target, "loupe")
			if c.existing {
				if got := mustRead(t, binary); got != existing {
					t.Errorf("the binary changed to %q", got)
				}
			} else if _, err := os.Stat(binary); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("a binary appeared at %s: %v", binary, err)
			}
			if !slices.ContainsFunc(f.requests(t), func(r string) bool { return strings.HasSuffix(r, ".tar.gz") }) {
				t.Errorf("the archive was not downloaded: %v", f.requests(t))
			}
			f.assertNoTemporaryFiles(t)
		})
	}
}

// loupe update hands the plugins-only run the archive it checked, so the script downloads nothing and copies
// Antigravity's skills from that archive.
func TestInstallScriptPluginsOnlyFromACheckedArchive(t *testing.T) {
	f := newInstallFixture(t)
	skills := f.withAntigravity(t)
	agents, env := f.withAgents(t, "claude")
	archive := filepath.Join(t.TempDir(), "checked.tar.gz")
	data := standInArchiveOf(t, standInBinary("1.2.3"),
		archiveFile{"plugin/skills/human-decide/SKILL.md", "checked\n", 0o644},
		archiveFile{"plugin/skills/human-review/SKILL.md", "checked\n", 0o644})
	if err := os.WriteFile(archive, data, 0o600); err != nil {
		t.Fatal(err)
	}
	_, stderr, err := f.run(t, append(env, "LOUPE_PLUGINS_ONLY=1", "LOUPE_VERSION=1.2.3", "LOUPE_ARCHIVE="+archive)...)
	if err != nil {
		t.Fatalf("plugins-only run failed: %v\n%s", err, stderr)
	}
	if got := agents.installed(t, "claude"); got != "secondshift-labs/loupe@v1.2.3" {
		t.Errorf("claude plugin installed from %q", got)
	}
	if got := mustRead(t, filepath.Join(skills, "human-decide", "SKILL.md")); got != "checked\n" {
		t.Errorf("Antigravity's human-decide is %q, want the checked archive's", got)
	}
	if got := f.requests(t); len(got) != 0 {
		t.Errorf("the script downloaded %v", got)
	}
	if _, err := os.Stat(filepath.Join(f.target, "loupe")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a binary appeared: %v", err)
	}
	f.assertNoTemporaryFiles(t)
}

func TestInstallScriptRefusesACheckedArchiveItCannotUse(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.tar.gz")
	for _, c := range []struct{ name, want string }{
		{"no version", "LOUPE_ARCHIVE needs LOUPE_VERSION"},
		{"no archive", "could not read " + missing},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newInstallFixture(t)
			env := []string{"LOUPE_PLUGINS_ONLY=1", "LOUPE_ARCHIVE=" + missing}
			if c.name == "no archive" {
				env = append(env, "LOUPE_VERSION=1.2.3")
			}
			f.mustRefuse(t, c.want, env...)
			if got := f.requests(t); len(got) != 0 {
				t.Errorf("the script downloaded %v", got)
			}
		})
	}
}

// A failing agent keeps the binary and the other agents, says what to run, and fails the script.
func TestInstallScriptPluginsFailureIsContained(t *testing.T) {
	cases := []struct {
		name, agent, pattern, message, want string
	}{
		{"claude install", "claude", "plugin install*", "claude exploded", "fix: run claude plugin marketplace remove loupe; claude plugin marketplace add secondshift-labs/loupe@v1.2.3 && claude plugin install loupe@loupe"},
		{"claude list", "claude", "plugin marketplace list*", "unknown option --json", "fix: run claude plugin marketplace remove loupe; claude plugin marketplace add secondshift-labs/loupe@v1.2.3 && claude plugin install loupe@loupe"},
		{"codex add", "codex", "plugin add*", "codex exploded", "fix: run codex plugin marketplace remove loupe; codex plugin marketplace add secondshift-labs/loupe@v1.2.3 && codex plugin add loupe@loupe"},
		{"pi install", "pi", "install*", "pi exploded", "fix: run pi install git:github.com/secondshift-labs/loupe@v1.2.3"},
	}
	names := map[string]string{"claude": "Claude Code", "codex": "Codex", "pi": "Pi"}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newInstallFixture(t)
			f.latest(t)
			agents, env := f.withAgents(t, "claude", "codex", "pi")
			agents.fail(t, c.agent, c.pattern, c.message)
			_, stderr, err := f.run(t, env...)
			if err == nil {
				t.Fatalf("the script exited 0, want 1. stderr:\n%s", stderr)
			}
			if got := mustRead(t, filepath.Join(f.target, "loupe")); got != standInBinary("1.2.3") {
				t.Errorf("installed binary = %q, want it kept", got)
			}
			for _, want := range []string{c.message, "error: could not set up the loupe plugin for " + names[c.agent], c.want} {
				if !strings.Contains(stderr, want) {
					t.Errorf("stderr does not say %q:\n%s", want, stderr)
				}
			}
			for agent := range names {
				if agent != c.agent && agents.installed(t, agent) == "" {
					t.Errorf("%s got no plugin after %s failed", agent, c.agent)
				}
			}
		})
	}
}

// A Codex add that fails for an unknown reason MUST NOT remove the marketplace, or a network error loses the plugin.
func TestInstallScriptPluginsCodexUnknownFailureRemovesNothing(t *testing.T) {
	f := newInstallFixture(t)
	f.latest(t)
	agents, env := f.withAgents(t, "codex")
	agents.seedCodex(t, "secondshift-labs/loupe@v1.0.0", "git", "https://github.com/secondshift-labs/loupe.git")
	agents.fail(t, "codex", "plugin marketplace add*", "could not reach github.com")
	if _, stderr, err := f.run(t, env...); err == nil {
		t.Fatalf("the script exited 0, want 1. stderr:\n%s", stderr)
	}
	assertCalls(t, agents.log(t), "codex plugin marketplace list --json", "codex plugin marketplace add secondshift-labs/loupe@v1.2.3")
	if got := agents.installed(t, "codex"); got != "secondshift-labs/loupe@v1.0.0" {
		t.Errorf("plugin installed from %q, want the old source kept", got)
	}
}

func (f *installFixture) seedEveryAgent(t *testing.T, agents *fakeAgents) {
	t.Helper()
	agents.seedClaude(t, "secondshift-labs/loupe@v1.2.3", `    "source": "github",`+"\n"+`    "repo": "secondshift-labs/loupe",`+"\n"+`    "ref": "v1.2.3"`)
	agents.seedCodex(t, "secondshift-labs/loupe@v1.2.3", "git", "https://github.com/secondshift-labs/loupe.git")
	agents.write(t, "pi.installed", "git:github.com/secondshift-labs/loupe@v1.2.3")
}

// seedEveryAgentBeforeTheMove installs each plugin as a release from before the repository moved to secondshift-labs.
func (f *installFixture) seedEveryAgentBeforeTheMove(t *testing.T, agents *fakeAgents) {
	t.Helper()
	agents.seedClaude(t, "eriksaulnier/loupe@v1.0.0", `    "source": "github",`+"\n"+`    "repo": "eriksaulnier/loupe",`+"\n"+`    "ref": "v1.0.0"`)
	agents.seedCodex(t, "eriksaulnier/loupe@v1.0.0", "git", "https://github.com/eriksaulnier/loupe.git")
	agents.write(t, "pi.installed", "git:github.com/eriksaulnier/loupe@v1.0.0")
}

// A plugin from before the move is replaced, not left beside the new one: Pi keys a package by its repository.
func TestInstallScriptPluginsReplaceThePluginFromBeforeTheMove(t *testing.T) {
	f := newInstallFixture(t)
	f.latest(t)
	agents, env := f.withAgents(t, "claude", "codex", "pi")
	f.seedEveryAgentBeforeTheMove(t, agents)
	if _, stderr, err := f.run(t, env...); err != nil {
		t.Fatalf("install failed: %v\n%s", err, stderr)
	}
	assertCalls(t, agents.log(t),
		"claude plugin marketplace list --json",
		"claude plugin marketplace remove loupe",
		"claude plugin marketplace add secondshift-labs/loupe@v1.2.3",
		"claude plugin install loupe@loupe",
		"codex plugin marketplace list --json",
		"codex plugin marketplace add secondshift-labs/loupe@v1.2.3",
		"codex plugin marketplace remove loupe",
		"codex plugin marketplace add secondshift-labs/loupe@v1.2.3",
		"codex plugin add loupe@loupe",
		"pi list",
		"pi remove git:github.com/eriksaulnier/loupe",
		"pi install git:github.com/secondshift-labs/loupe@v1.2.3",
	)
	for agent, want := range map[string]string{
		"claude": "secondshift-labs/loupe@v1.2.3",
		"codex":  "secondshift-labs/loupe@v1.2.3",
		"pi":     "git:github.com/secondshift-labs/loupe@v1.2.3",
	} {
		if got := agents.installed(t, agent); got != want {
			t.Errorf("%s holds %q, want %q", agent, got, want)
		}
	}
}

func TestInstallScriptUninstallRemovesThePluginFromBeforeTheMove(t *testing.T) {
	f := newInstallFixture(t)
	f.placeExisting(t)
	agents, env := f.withAgents(t, "claude", "codex", "pi")
	f.seedEveryAgentBeforeTheMove(t, agents)
	if _, stderr, err := f.run(t, append(env, "LOUPE_UNINSTALL=1")...); err != nil {
		t.Fatalf("uninstall failed: %v\n%s", err, stderr)
	}
	for _, agent := range []string{"claude", "codex", "pi"} {
		if got := agents.installed(t, agent); got != "" {
			t.Errorf("%s still holds the plugin from %q", agent, got)
		}
	}
	if !slices.Contains(agents.log(t), "pi remove git:github.com/eriksaulnier/loupe") {
		t.Errorf("pi was not asked to remove the old package: %v", agents.log(t))
	}
}

// pi remove without -l acts on user settings only, so an old-owner package a project lists MUST NOT stop the install.
func TestInstallScriptPluginsIgnoreAProjectPiPackage(t *testing.T) {
	f := newInstallFixture(t)
	f.latest(t)
	agents, env := f.withAgents(t, "pi")
	agents.write(t, "pi.project", "git:github.com/eriksaulnier/loupe@v1.0.0")
	if _, stderr, err := f.run(t, env...); err != nil {
		t.Fatalf("install failed: %v\n%s", err, stderr)
	}
	assertCalls(t, agents.log(t), piFresh...)
	if got := agents.installed(t, "pi"); got != "git:github.com/secondshift-labs/loupe@v1.2.3" {
		t.Errorf("pi holds %q", got)
	}
}

func TestInstallScriptUninstallIgnoresAProjectPiPackage(t *testing.T) {
	f := newInstallFixture(t)
	f.placeExisting(t)
	agents, env := f.withAgents(t, "pi")
	agents.write(t, "pi.project", "git:github.com/secondshift-labs/loupe@v1.0.0")
	stdout, stderr, err := f.run(t, append(env, "LOUPE_UNINSTALL=1")...)
	if err != nil {
		t.Fatalf("uninstall failed: %v\n%s", err, stderr)
	}
	assertCalls(t, agents.log(t), "pi list")
	if !strings.Contains(stdout, "Pi: no loupe plugin") {
		t.Errorf("stdout does not say there is no user plugin:\n%s", stdout)
	}
}

// The uninstall mode removes each plugin and then the binary, and downloads nothing.
func TestInstallScriptUninstall(t *testing.T) {
	f := newInstallFixture(t)
	f.placeExisting(t)
	writeExecutable(t, filepath.Join(f.target, "loupe.previous"), standInBinary("1.2.2"))
	if err := os.WriteFile(filepath.Join(f.target, "loupe.attested"), []byte("1.2.2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.target, "loupe.lock"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	agents, env := f.withAgents(t, "claude", "codex", "pi")
	f.seedEveryAgent(t, agents)

	stdout, stderr, err := f.run(t, append(env, "LOUPE_UNINSTALL=1")...)
	if err != nil {
		t.Fatalf("uninstall failed: %v\n%s", err, stderr)
	}
	assertCalls(t, agents.log(t),
		"claude plugin marketplace list --json",
		"claude plugin marketplace remove loupe",
		"codex plugin marketplace list --json",
		"codex plugin marketplace remove loupe",
		"pi list",
		"pi remove git:github.com/secondshift-labs/loupe",
	)
	for _, agent := range []string{"claude", "codex", "pi"} {
		if got := agents.installed(t, agent); got != "" {
			t.Errorf("%s still holds the plugin from %q", agent, got)
		}
	}
	if got := listDir(t, f.target); got != "" {
		t.Errorf("target still holds %s", got)
	}
	if got := f.requests(t); got != nil {
		t.Errorf("uninstall downloaded %v", got)
	}
	for _, want := range []string{"Claude Code: removed", "Codex: removed", "Pi: removed", "Removed " + f.target + "/loupe\n", "Removed " + f.target + "/loupe.previous", "Removed " + f.target + "/loupe.attested",
		"Removed " + f.target + "/loupe.lock"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout does not say %q:\n%s", want, stdout)
		}
	}
}

func TestInstallScriptUninstallLeavesWhatIsNotLoupes(t *testing.T) {
	f := newInstallFixture(t)
	f.placeExisting(t)
	agents, env := f.withAgents(t, "claude", "codex", "pi")
	agents.seedClaude(t, "/work/loupe", `    "source": "directory",`+"\n"+`    "path": "/work/loupe"`)
	stdout, stderr, err := f.run(t, append(env, "LOUPE_UNINSTALL=1")...)
	if err != nil {
		t.Fatalf("uninstall failed: %v\n%s", err, stderr)
	}
	assertCalls(t, agents.log(t), "claude plugin marketplace list --json", "codex plugin marketplace list --json", "pi list")
	for _, want := range []string{"Claude Code: skipped", "Codex: no loupe plugin", "Pi: no loupe plugin"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout does not say %q:\n%s", want, stdout)
		}
	}
	if agents.installed(t, "claude") != "/work/loupe" {
		t.Error("the local marketplace changed")
	}
}

// A failed removal keeps the binary, so loupe uninstall can run again, and still tries every agent.
func TestInstallScriptUninstallFailureKeepsTheBinary(t *testing.T) {
	f := newInstallFixture(t)
	existing := f.placeExisting(t)
	agents, env := f.withAgents(t, "claude", "codex", "pi")
	f.seedEveryAgent(t, agents)
	agents.fail(t, "claude", "plugin marketplace remove*", "claude exploded")
	_, stderr, err := f.run(t, append(env, "LOUPE_UNINSTALL=1")...)
	if err == nil {
		t.Fatalf("the script exited 0, want 1. stderr:\n%s", stderr)
	}
	for _, want := range []string{"claude exploded", "error: could not remove the loupe plugin from Claude Code", "fix: run claude plugin marketplace remove loupe"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr does not say %q:\n%s", want, stderr)
		}
	}
	if got := mustRead(t, filepath.Join(f.target, "loupe")); got != existing {
		t.Errorf("binary = %q, want it kept", got)
	}
	if agents.installed(t, "codex") != "" || agents.installed(t, "pi") != "" {
		t.Error("the other agents kept the plugin")
	}
}

// Claude Code lists marketplaces as flat objects, so the object after loupe's is another marketplace, which MUST NOT
// decide what happens to loupe's.
func TestInstallScriptPluginsReadOnlyLoupesClaudeEntry(t *testing.T) {
	f := newInstallFixture(t)
	f.latest(t)
	agents, env := f.withAgents(t, "claude")
	agents.write(t, "claude.src", "secondshift-labs/loupe@v1.0.0")
	agents.write(t, "claude.installed", "secondshift-labs/loupe@v1.0.0")
	agents.write(t, "claude.json", "[\n  {\n    \"name\": \"loupe\",\n    \"source\": \"github\",\n    \"repo\": \"secondshift-labs/loupe\",\n    \"ref\": \"v1.0.0\"\n  },\n  {\n    \"name\": \"mine\",\n    \"source\": \"directory\",\n    \"path\": \"/work/mine\"\n  }\n]\n")
	if _, stderr, err := f.run(t, env...); err != nil {
		t.Fatalf("install failed: %v\n%s", err, stderr)
	}
	if got := agents.installed(t, "claude"); got != "secondshift-labs/loupe@v1.2.3" {
		t.Errorf("plugin installed from %q, want the tag", got)
	}
}

// With the plugins skipped, the binary still goes, so the output MUST say the plugins stay and how to remove them.
func TestInstallScriptUninstallSaysWhenItSkipsThePlugins(t *testing.T) {
	for _, variable := range []string{"CI=true", "LOUPE_NO_PLUGINS=1"} {
		t.Run(variable, func(t *testing.T) {
			f := newInstallFixture(t)
			f.placeExisting(t)
			agents, env := f.withAgents(t, "claude", "codex", "pi")
			f.seedEveryAgent(t, agents)
			skills := f.withAntigravity(t)
			f.seedAntigravity(t, skills)
			stdout, stderr, err := f.run(t, append(env, "LOUPE_UNINSTALL=1", variable)...)
			if err != nil {
				t.Fatalf("uninstall failed: %v\n%s", err, stderr)
			}
			assertCalls(t, agents.log(t))
			if got := listDir(t, skills); got != "human-decide:human-review:mine:" {
				t.Errorf("Antigravity skills directory holds %s, want every skill kept", got)
			}
			if !strings.Contains(stdout, "Skipped the agent plugins") || !strings.Contains(stdout, "#removing-the-plugin-by-hand") {
				t.Errorf("stdout does not say the plugins stay and how to remove them:\n%s", stdout)
			}
			if got := listDir(t, f.target); got != "" {
				t.Errorf("target still holds %s", got)
			}
		})
	}
}

// The JSON field order is the agent's to choose, so the local-directory skip MUST NOT depend on name coming first.
func TestInstallScriptPluginsSkipLocalMarketplaceInAnyFieldOrder(t *testing.T) {
	f := newInstallFixture(t)
	f.latest(t)
	agents, env := f.withAgents(t, "claude", "codex")
	agents.write(t, "claude.src", "/work/loupe")
	agents.write(t, "claude.installed", "/work/loupe")
	agents.write(t, "claude.json", "[\n  {\n    \"source\": \"directory\",\n    \"path\": \"/work/loupe\",\n    \"name\": \"loupe\"\n  }\n]\n")
	agents.write(t, "codex.src", "/work/loupe")
	agents.write(t, "codex.installed", "/work/loupe")
	agents.write(t, "codex.json", "{\n  \"marketplaces\": [\n    {\n      \"name\": \"loupe\",\n      \"interface\": {\n        \"displayName\": \"loupe\"\n      },\n      \"marketplaceSource\": {\n        \"sourceType\": \"local\",\n        \"source\": \"/work/loupe\"\n      }\n    }\n  ]\n}\n")
	stdout, stderr, err := f.run(t, env...)
	if err != nil {
		t.Fatalf("install failed: %v\n%s", err, stderr)
	}
	assertCalls(t, agents.log(t), "claude plugin marketplace list --json", "codex plugin marketplace list --json")
	for _, want := range []string{"Claude Code: skipped", "Codex: skipped"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout does not say %q:\n%s", want, stdout)
		}
	}
}

// A brace or quote inside another marketplace's strings MUST NOT shift where loupe's entry starts or ends.
func TestInstallScriptPluginsReadPastBracesInStrings(t *testing.T) {
	f := newInstallFixture(t)
	f.latest(t)
	agents, env := f.withAgents(t, "claude")
	agents.write(t, "claude.src", "/work/loupe")
	agents.write(t, "claude.installed", "/work/loupe")
	agents.write(t, "claude.json", "[\n  {\n    \"name\": \"odd\",\n    \"source\": \"directory\",\n    \"path\": \"/work/a}b\\\"c\"\n  },\n  {\n    \"name\": \"loupe\",\n    \"source\": \"directory\",\n    \"path\": \"/work/loupe\"\n  }\n]\n")
	stdout, stderr, err := f.run(t, env...)
	if err != nil {
		t.Fatalf("install failed: %v\n%s", err, stderr)
	}
	assertCalls(t, agents.log(t), "claude plugin marketplace list --json")
	if !strings.Contains(stdout, "Claude Code: skipped") {
		t.Errorf("stdout does not say the local marketplace was skipped:\n%s", stdout)
	}
}

// withAntigravity makes Antigravity's config directory, which is what the script looks for, and returns the skills
// directory the script fills.
func (f *installFixture) withAntigravity(t *testing.T) string {
	t.Helper()
	config := filepath.Join(f.home, ".gemini", "config")
	if err := os.MkdirAll(config, 0o755); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(config, "skills")
}

// seedAntigravity places an older copy of both skills, one with a file the newer release dropped, beside a skill of
// the user's own.
func (f *installFixture) seedAntigravity(t *testing.T, skills string) {
	t.Helper()
	for path, content := range map[string]string{
		"human-decide/SKILL.md": "old human-decide\n",
		"human-decide/stale.md": "dropped since\n",
		"human-review/SKILL.md": "old human-review\n",
		"mine/SKILL.md":         "the user's own\n",
	} {
		full := filepath.Join(skills, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func assertReleaseSkills(t *testing.T, skills string) {
	t.Helper()
	for _, file := range standInSkills {
		path := filepath.Join(skills, filepath.FromSlash(strings.TrimPrefix(file.name, "plugin/skills/")))
		if got := mustRead(t, path); got != file.content {
			t.Errorf("%s = %q, want the release's copy %q", path, got, file.content)
		}
	}
}

func TestInstallScriptAntigravity(t *testing.T) {
	f := newInstallFixture(t)
	f.latest(t)
	skills := f.withAntigravity(t)

	stdout, stderr, err := f.run(t, "PATH="+f.bin+":"+f.target+":/usr/bin:/bin")
	if err != nil {
		t.Fatalf("install failed: %v\n%s", err, stderr)
	}
	assertReleaseSkills(t, skills)
	if got := listDir(t, skills); got != "human-decide:human-review:" {
		t.Errorf("skills directory holds %s, want the two skills alone", got)
	}
	if !strings.Contains(stdout, "Antigravity: loupe skills v1.2.3") {
		t.Errorf("stdout does not name the skills' release:\n%s", stdout)
	}
	if strings.Contains(stdout, "No Claude Code") {
		t.Errorf("stdout says no agent was found:\n%s", stdout)
	}
	if stderr != "" {
		t.Errorf("stderr = %q, want nothing", stderr)
	}
}

// loupe update runs the release's install.sh, so a second run MUST leave exactly the new release's files.
func TestInstallScriptAntigravityReplacesAnOlderCopy(t *testing.T) {
	f := newInstallFixture(t)
	f.latest(t)
	skills := f.withAntigravity(t)
	f.seedAntigravity(t, skills)

	if _, stderr, err := f.run(t); err != nil {
		t.Fatalf("install failed: %v\n%s", err, stderr)
	}
	assertReleaseSkills(t, skills)
	if got := listDir(t, filepath.Join(skills, "human-decide")); got != `SKILL.md:"---\nname: human-decide\n---\n" ` {
		t.Errorf("human-decide holds %s, want the release's files alone", got)
	}
	if got := mustRead(t, filepath.Join(skills, "mine", "SKILL.md")); got != "the user's own\n" {
		t.Errorf("the user's own skill = %q, want it kept", got)
	}
	if got := listDir(t, skills); got != "human-decide:human-review:mine:" {
		t.Errorf("skills directory holds %s, want no staging leftovers", got)
	}
}

// Gemini CLI also keeps files in ~/.gemini, so only Antigravity's config directory counts.
func TestInstallScriptAntigravityNotFound(t *testing.T) {
	f := newInstallFixture(t)
	f.latest(t)
	if err := os.MkdirAll(filepath.Join(f.home, ".gemini"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, stderr, err := f.run(t); err != nil {
		t.Fatalf("install failed: %v\n%s", err, stderr)
	}
	if got := listDir(t, filepath.Join(f.home, ".gemini")); got != "" {
		t.Errorf("~/.gemini holds %s, want nothing written", got)
	}
}

// A release from before the archive carried the skills still installs its binary when pinned.
func TestInstallScriptAntigravityReleaseWithoutSkills(t *testing.T) {
	f := newInstallFixture(t)
	f.publishArchive(t, "1.0.0", standInArchiveOf(t, standInBinary("1.0.0")))
	skills := f.withAntigravity(t)
	f.seedAntigravity(t, skills)

	stdout, stderr, err := f.run(t, "LOUPE_VERSION=1.0.0")
	if err != nil {
		t.Fatalf("install failed: %v\n%s", err, stderr)
	}
	if got := mustRead(t, filepath.Join(f.target, "loupe")); got != standInBinary("1.0.0") {
		t.Errorf("installed binary = %q, want the pinned release", got)
	}
	if !strings.Contains(stdout, "Antigravity: skipped, the v1.0.0 archive has no loupe skills") {
		t.Errorf("stdout does not say why the skills were skipped:\n%s", stdout)
	}
	if got := mustRead(t, filepath.Join(skills, "human-decide", "SKILL.md")); got != "old human-decide\n" {
		t.Errorf("human-decide = %q, want the copy in place kept", got)
	}
}

// A skills directory the script cannot write to keeps the binary and the other agents, says what to run, and fails.
func TestInstallScriptAntigravityFailureIsContained(t *testing.T) {
	f := newInstallFixture(t)
	f.latest(t)
	agents, env := f.withAgents(t, "pi")
	skills := f.withAntigravity(t)
	if err := os.MkdirAll(skills, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(skills, 0o755) })

	_, stderr, err := f.run(t, env...)
	if err == nil {
		t.Fatalf("the script exited 0, want 1. stderr:\n%s", stderr)
	}
	if got := mustRead(t, filepath.Join(f.target, "loupe")); got != standInBinary("1.2.3") {
		t.Errorf("installed binary = %q, want it kept", got)
	}
	for _, want := range []string{"error: could not set up the loupe plugin for Antigravity", "fix: run ", "LOUPE_VERSION=1.2.3 LOUPE_INSTALL_DIR='" + f.target + "' sh"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr does not say %q:\n%s", want, stderr)
		}
	}
	if agents.installed(t, "pi") == "" {
		t.Error("Pi got no plugin after Antigravity failed")
	}
}

func TestInstallScriptUninstallAntigravity(t *testing.T) {
	f := newInstallFixture(t)
	f.placeExisting(t)
	skills := f.withAntigravity(t)
	f.seedAntigravity(t, skills)

	stdout, stderr, err := f.run(t, "LOUPE_UNINSTALL=1")
	if err != nil {
		t.Fatalf("uninstall failed: %v\n%s", err, stderr)
	}
	if got := listDir(t, skills); got != "mine:" {
		t.Errorf("skills directory holds %s, want only the user's own skill", got)
	}
	if !strings.Contains(stdout, "Antigravity: removed the loupe skills") {
		t.Errorf("stdout does not say the skills were removed:\n%s", stdout)
	}

	stdout, stderr, err = f.run(t, "LOUPE_UNINSTALL=1")
	if err != nil {
		t.Fatalf("second uninstall failed: %v\n%s", err, stderr)
	}
	if !strings.Contains(stdout, "Antigravity: no loupe skills") {
		t.Errorf("stdout does not say there were no skills:\n%s", stdout)
	}
}

func TestInstallScriptUninstallAntigravityFailureKeepsTheBinary(t *testing.T) {
	f := newInstallFixture(t)
	existing := f.placeExisting(t)
	skills := f.withAntigravity(t)
	f.seedAntigravity(t, skills)
	if err := os.Chmod(skills, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(skills, 0o755) })

	_, stderr, err := f.run(t, "LOUPE_UNINSTALL=1")
	if err == nil {
		t.Fatalf("the script exited 0, want 1. stderr:\n%s", stderr)
	}
	for _, want := range []string{"error: could not remove the loupe plugin from Antigravity", `fix: run rm -rf "$HOME/.gemini/config/skills/human-decide" "$HOME/.gemini/config/skills/human-review"`} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr does not say %q:\n%s", want, stderr)
		}
	}
	if got := mustRead(t, filepath.Join(f.target, "loupe")); got != existing {
		t.Errorf("binary = %q, want it kept", got)
	}
}

// A person pastes the fix line, so a quote in the install directory MUST stay inside the one argument.
func TestInstallScriptAntigravityFixLineQuotesTheDir(t *testing.T) {
	f := newInstallFixture(t)
	f.latest(t)
	dir := filepath.Join(f.home, "o'brien", "bin")
	skills := f.withAntigravity(t)
	if err := os.MkdirAll(skills, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(skills, 0o755) })

	_, stderr, err := f.run(t, "LOUPE_INSTALL_DIR="+dir)
	if err == nil {
		t.Fatalf("the script exited 0, want 1. stderr:\n%s", stderr)
	}
	if want := "LOUPE_INSTALL_DIR='" + strings.ReplaceAll(dir, "'", `'\''`) + "' sh"; !strings.Contains(stderr, want) {
		t.Errorf("stderr does not say %q:\n%s", want, stderr)
	}
}
