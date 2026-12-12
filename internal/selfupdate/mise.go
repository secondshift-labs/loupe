package selfupdate

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

// miseLimit is how long one call of mise may take. `mise outdated` asks the network for the latest versions.
const miseLimit = 10 * time.Second

// MiseAdvice is how to install the latest release over loupe's mise install (specs/062-auto-update).
type MiseAdvice struct {
	// Command installs it. It has no text where mise has nothing to install: no newer release, or one that mise's
	// minimum_release_age still holds back, which mise's guide for tools that update themselves says not to install
	// another way.
	Command string
	// Config is the project config that Command edits, where mise named one.
	Config string
	// Version is the release that Command installs, as mise reports it: minimum_release_age can make it an earlier
	// one than the latest release.
	Version string
	// Otherwise is the command for an install that no mise config names, where mise could not be asked.
	Otherwise string
	// Held says that mise answered that it has nothing newer to install there: no newer release, or one that its
	// minimum_release_age still holds back. The warnings then say nothing, and a refusal still names Command.
	Held bool
}

// HeldBack says that mise has nothing to install, for an advice that is Held. mise names no reason, so this does not
// promise one.
const HeldBack = "mise has no newer loupe to install yet; its minimum_release_age may still hold the release back"

// Say is the advice as words that follow "run" or "Ask the human to run".
func (a MiseAdvice) Say() string {
	s := a.Command
	var which []string
	if a.Version != "" {
		which = append(which, "installs "+a.Version)
	}
	if a.Config != "" {
		which = append(which, "edits "+a.Config)
	}
	if len(which) > 0 {
		s += ", which " + strings.Join(which, " and ")
	}
	if a.Otherwise != "" {
		s += ", or " + a.Otherwise + " where no mise config names loupe"
	}
	return s
}

// Guess is the advice for a mise install where mise cannot be asked: an upgrade that edits the config which names
// loupe where it runs, or a first config entry where none names it.
func Guess(u *Unsupported) MiseAdvice {
	return MiseAdvice{Command: "mise upgrade --bump " + u.Tool, Otherwise: "mise use -g " + u.Backend + "@latest"}
}

// lsEntry is one version that `mise ls --json` lists.
type lsEntry struct {
	Version     string `json:"version"`
	InstallPath string `json:"install_path"`
	Source      struct {
		Path string `json:"path"`
	} `json:"source"`
}

// outdatedEntry is one tool that `mise outdated --json` lists. Latest is the release that `mise upgrade --bump` would
// install. Bump is the request that it writes into the config, at the config's precision, such as 0.22 for 0.22.0, and
// null for a request of latest.
type outdatedEntry struct {
	Bump   string `json:"bump"`
	Latest string `json:"latest"`
	Source struct {
		Path string `json:"path"`
	} `json:"source"`
}

// uncheckedLines are how mise says, on stderr, that it could not look a tool up, as its versions say it. It still
// prints {} and exits 0, which would read as nothing to install.
var uncheckedLines = []string{"Could not check ", "Error getting latest version"}

// unchecked reports whether mise said on stderr that it could not look a tool up.
func unchecked(stderr []byte) bool {
	for _, line := range uncheckedLines {
		if strings.Contains(string(stderr), line) {
			return true
		}
	}
	return false
}

// plainPath is what a directory must look like to go into a command that a person runs as it is: an absolute path
// with no character that a shell reads.
var plainPath = regexp.MustCompile(`^/[A-Za-z0-9@:/._+-]*$`)

// shellWord is the absolute directory dir as a word in a command that a person runs: as it is where it is a plainPath,
// and otherwise in single quotes, as for a space or a letter outside ASCII. It returns false for a directory that
// single quotes do not carry the same in every shell, one with a quote or a backslash, or that does not print as it
// is, one with a control or format character or that is not UTF-8.
func shellWord(dir string) (string, bool) {
	if plainPath.MatchString(dir) {
		return dir, true
	}
	if !filepath.IsAbs(dir) || !utf8.ValidString(dir) || strings.ContainsAny(dir, `'\`) || strings.IndexFunc(dir, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return "", false
	}
	return "'" + dir + "'", true
}

// miseView is one place that AskMise asks mise from: dir, and whether only the global config counts there. upgrade
// is the command that upgrades loupe in the config that mise finds there, up to the name, and empty where dir cannot
// go into a command.
type miseView struct {
	dir     string
	global  bool
	upgrade string
}

// miseViews are the places that AskMise asks mise from, in turn. First home, where only the global config counts: a
// global loupe run by its path inside a project that pins loupe is the global config's. Then dir, the working
// directory, where a project's config counts too, and from below home its own mise.toml as well. Last home again,
// where its own mise.toml counts, for a working directory outside it, with mise's -C so that the command acts there
// wherever it runs. mise is asked there even where home cannot go into a command, so that its mise.toml is not taken
// for absent.
func miseViews(home, dir string) []miseView {
	var views []miseView
	if home != "" {
		views = append(views, miseView{dir: home, global: true, upgrade: "mise upgrade --global --bump "})
	}
	views = append(views, miseView{dir: dir, upgrade: "mise upgrade --bump "})
	if !filepath.IsAbs(home) || dir == "" {
		return views
	}
	if rel, err := filepath.Rel(home, dir); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return views
	}
	upgrade := ""
	if word, ok := shellWord(home); ok {
		upgrade = "mise -C " + word + " upgrade --bump "
	}
	return append(views, miseView{dir: home, upgrade: upgrade})
}

// githubReleases are the kinds of mise backend whose releases of loupe mise reads from GitHub.
var githubReleases = map[string]bool{"github": true, "aqua": true, "ubi": true}

// miseCaller returns a call of mise from a directory, each under ctx and miseLimit, that says whether mise answered.
// Exec runs only a mise that trustedMise trusts.
// mise asks its own versions host, mise-versions.jdx.dev, before GitHub. Principle III allows the GitHub API and no
// such service, so mise is told to ask GitHub itself. Once a day, that stays well inside GitHub's anonymous rate
// limit.
func miseCaller(ctx context.Context, run Runner) func(dir string, args ...string) ([]byte, bool) {
	if run == nil {
		run = Exec
	}
	ctx = WithEnv(ctx, "MISE_USE_VERSIONS_HOST=false")
	return func(dir string, args ...string) ([]byte, bool) {
		if dir != "" {
			args = append([]string{"-C", dir}, args...)
		}
		callCtx, cancel := context.WithTimeout(ctx, miseLimit)
		defer cancel()
		ran := run(callCtx, "mise", args...)
		return ran.Stdout, ran.Err == nil && ran.Status == 0 && !unchecked(ran.Stderr)
	}
}

// trustedMise finds mise on PATH, as a command would, and returns its resolved path where trustedProgram trusts it.
func trustedMise() (string, error) {
	found, err := exec.LookPath("mise")
	if err != nil {
		return "", err //nolint:wrapcheck // exec's error names the program.
	}
	resolved, ok := trustedProgram(found)
	if !ok {
		return "", fmt.Errorf("mise at %s, or a directory above it, can be changed by somebody other than this user or root", found)
	}
	return resolved, nil
}

// trustedProgram says whether the program at path, through its links, is one that only this user or root can
// change: the file and its directory are owned by one of them, and neither a group nor anybody else can write them.
// loupe runs mise as the user, so a mise that somebody else put on the PATH is not run. It returns the resolved path,
// which the caller runs.
func trustedProgram(path string) (string, bool) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", false
	}
	me := uint32(os.Getuid()) //nolint:gosec // G115: a user id fits.
	// Every directory up to the root counts, since anybody who can write one can rename what is below it. A sticky directory,
	// such as /tmp, lets nobody rename what another user owns.
	for p := resolved; ; p = filepath.Dir(p) {
		info, err := os.Stat(p)
		if err != nil {
			return "", false
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		writable := info.Mode().Perm()&0o022 != 0 && (p == resolved || info.Mode()&os.ModeSticky == 0)
		if !ok || (st.Uid != me && st.Uid != 0) || writable {
			return "", false
		}
		if filepath.Dir(p) == p {
			return resolved, true
		}
	}
}

// lsConfig asks mise ls, from v, which config asks for the install that holds u's binary. bound says that some
// config asks for loupe, for this copy or another. It reads every entry, so the order of mise's list does not
// matter, and returns false where mise did not answer.
func lsConfig(call func(string, ...string) ([]byte, bool), v miseView, u *Unsupported) (config, version string, bound, ok bool) {
	ls := []string{"ls", "--json", u.Tool}
	if v.global {
		ls = []string{"ls", "--global", "--json", u.Tool}
	}
	out, ok := call(v.dir, ls...)
	var entries []lsEntry
	if !ok || json.Unmarshal(out, &entries) != nil {
		return "", "", false, false
	}
	for _, entry := range entries {
		bound = bound || entry.Source.Path != ""
		install := entry.InstallPath
		if resolved, err := filepath.EvalSymlinks(install); err == nil {
			install = resolved
		}
		if version == "" && install != "" && strings.HasPrefix(u.Path, install+string(filepath.Separator)) {
			config, version = entry.Source.Path, entry.Version
		}
	}
	return config, version, bound, true
}

// miseOwner asks mise, from each of miseViews in turn, which config asks for the mise install of loupe that u names,
// as mise's guide for tools that update themselves says. It returns the view and the config, with no config where
// no config asks for loupe at all. It returns false where mise cannot say:
//   - mise did not answer;
//   - the config is in a home that no command can name;
//   - the global config and a project's, seen from dir, both ask for this copy, and the global command would leave
//     the project's request as it is;
//   - a config asks for another copy of loupe, as where this one runs by its path, so that none asking for it would
//     not be so.
func miseOwner(call func(string, ...string) ([]byte, bool), home, dir string, u *Unsupported) (v miseView, config, version string, ok bool) {
	asked := false
	for _, v := range miseViews(home, dir) {
		config, found, bound, ok := lsConfig(call, v, u)
		if !ok {
			return miseView{}, "", "", false
		}
		if found != "" {
			version = found
		}
		asked = asked || bound
		if config == "" {
			continue
		}
		if v.upgrade == "" {
			return miseView{}, "", "", false
		}
		if v.global {
			if project, _, _, ok := lsConfig(call, miseView{dir: dir}, u); !ok || (project != "" && project != config) {
				return miseView{}, "", "", false
			}
		}
		return v, config, version, true
	}
	if asked {
		return miseView{}, "", "", false
	}
	return miseView{}, "", version, true
}

// AskMise asks mise which of its configs asks for the mise install of loupe that u names, as miseOwner does, and
// what upgrading it there would install. Where mise names the config and then cannot say whether it has a newer
// release, the command for that config stands, with no release. It returns false where mise cannot say, and the
// caller guesses. A nil run means Exec. ctx bounds every call.
func AskMise(ctx context.Context, run Runner, home, dir string, u *Unsupported) (MiseAdvice, bool) {
	call := miseCaller(ctx, run)
	v, config, _, ok := miseOwner(call, home, dir, u)
	if !ok {
		return MiseAdvice{}, false
	}
	if config == "" {
		return MiseAdvice{Command: "mise use -g " + u.Backend + "@latest"}, true
	}
	advice := MiseAdvice{Command: v.upgrade + u.Tool}
	// The config's path goes into a line that a person or an agent reads, so one with a control character is left
	// out.
	if !v.global && strings.IndexFunc(config, unicode.IsControl) < 0 {
		advice.Config = config
	}
	// mise asks a backend's own source for its releases. Principle III allows the GitHub API, which the github, aqua
	// and ubi backends use for loupe, and no other registry, so for another backend the command stands with no
	// release.
	if kind, _, _ := strings.Cut(u.Backend, ":"); !githubReleases[kind] {
		return advice, true
	}
	args := []string{"outdated", "--bump", "--json"}
	if v.global {
		args = append(args, "--global")
	}
	out, ok := call(v.dir, append(args, u.Tool)...)
	var outdated map[string]outdatedEntry
	if !ok || json.Unmarshal(out, &outdated) != nil {
		return advice, true
	}
	advice.Held = true
	for name, o := range outdated {
		if o.Source.Path != config {
			if name == u.Tool {
				// mise lists loupe from another config than the one that ls named, as where the config changed
				// between the two calls: the answer is not one, and the command stands with no release, and no
				// config that the command would edit.
				advice.Held, advice.Config = false, ""
			}
			continue
		}
		advice.Held = false
		for _, version := range []string{o.Latest, o.Bump} {
			if toolName.MatchString(version) {
				advice.Version = version
				break
			}
		}
	}
	return advice, true
}

// MiseUnuse is the mise command that takes the mise install of loupe that u names off this machine, for the config
// that asks for it, as miseOwner finds it with mise ls alone, which uses no network: `mise unuse -g` for the global
// config, and `mise unuse --path` with the config's file for any other, since mise unuse without it edits the first
// config that it loads; where no config asks for loupe, `mise uninstall` of this copy's version alone, which no other
// project can need; and where mise cannot say, or the session sets MISE_<NAME>_VERSION, `mise unuse` for the config
// that asks for it, which the person names. A nil run means Exec.
func MiseUnuse(ctx context.Context, run Runner, getenv func(string) string, home, dir string, u *Unsupported) string {
	if !Overridden(getenv, u.Tool) {
		if v, config, version, ok := miseOwner(miseCaller(ctx, run), home, dir, u); ok {
			word, plain := shellWord(config)
			switch {
			case config == "" && toolName.MatchString(version):
				return "mise uninstall " + u.Backend + "@" + version
			case v.global:
				return "mise unuse -g " + u.Tool
			case config != "" && plain:
				return "mise unuse --path " + word + " " + u.Tool
			}
		}
	}
	return "mise unuse " + u.Tool + " in the config that asks for it, with -g for the global config"
}

// simpleName is a tool's name that mise reads from a variable of the session's: MISE_<NAME>_VERSION.
var simpleName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// Overridden says whether the session sets MISE_<NAME>_VERSION for the tool that mise's config names tool. mise then
// answers with that version in the place of every config, so it cannot name the config that asks for loupe, and the
// caller guesses without asking it. The name is checked with its dashes as they are and as underscores. A nil getenv
// reads nothing.
func Overridden(getenv func(string) string, tool string) bool {
	if getenv == nil || !simpleName.MatchString(tool) {
		return false
	}
	upper := strings.ToUpper(tool)
	for _, variable := range []string{"MISE_" + strings.ReplaceAll(upper, "-", "_") + "_VERSION", "MISE_" + upper + "_VERSION"} {
		if getenv(variable) != "" {
			return true
		}
	}
	return false
}
