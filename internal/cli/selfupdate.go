package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/secondshift-labs/loupe/internal/refusal"
	"github.com/secondshift-labs/loupe/internal/run"
	"github.com/secondshift-labs/loupe/internal/selfupdate"
	"github.com/secondshift-labs/loupe/internal/updatecheck"
)

// DefaultReleases is where loupe's releases download from.
const DefaultReleases = selfupdate.DefaultReleases

const (
	curlInstall   = selfupdate.CurlInstall
	pluginRemoval = "https://github.com/secondshift-labs/loupe/blob/main/docs/install.md#removing-the-plugin-by-hand"
)

const selfUpdateHelp = `Install the latest loupe release, and the loupe plugin at that release for each of Claude Code,
Codex and Pi on PATH and for Antigravity.

update downloads the latest release's archive beside this binary and checks it before it replaces
anything: against the release's checksums.txt, on macOS for the Developer ID team that signed
this binary, and for the archive's build attestation through gh where it has one. It runs the new
binary, keeps this one as loupe.previous, and puts this one back if the new one fails in its
place. Then it runs the install.sh inside that archive for the plugins, so the script passed the
same checks. That step runs even when this release is the latest, with the release's own
install.sh checked against checksums.txt, so a plugin that is missing or on another release is
set up again. The script's output goes to stderr. LOUPE_NO_PLUGINS skips the plugins.

--check says whether a newer release exists, and installs nothing.

A build that is not a release, and a binary that mise installed, are refused with the command
that updates them.

Result (--json):
  {"loupe": 1, "ok": true, "command": "update", "from": "0.21.0", "to": "0.22.0"}
  {"loupe": 1, "ok": true, "command": "update", "from": "0.21.0", "latest": "0.22.0", "newer": true}`

func newSelfUpdateCmd(deps Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "update",
		Short:   "Install the latest release and its agent plugins",
		Long:    selfUpdateHelp,
		Example: "  loupe update\n  loupe update --check",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runSelfUpdate(cmd, deps)
		},
	}
	cmd.Flags().Bool("check", false, "say whether a newer release exists, and install nothing")
	// A command that found a newer release starts update with this flag, in its own session (specs/062-auto-update).
	cmd.Flags().Bool("background", false, "install as the background update, and record how it ended")
	_ = cmd.Flags().MarkHidden("background")
	return cmd
}

func runSelfUpdate(cmd *cobra.Command, deps Deps) error {
	current := deps.loupeVersion()
	if !updatecheck.IsRelease(current) {
		r := refusal.New(refusal.UpdateUnsupported, fmt.Sprintf("loupe %s is not a release, so update cannot tell what it would replace", current), curlInstall)
		r.Details = map[string]any{"reason": "not-release"}
		return r
	}
	ctx := cmd.Context()
	if check, _ := cmd.Flags().GetBool("check"); check {
		return runUpdateCheck(cmd, deps, current)
	}
	dir, err := installDir(deps, installFixes{
		mise: func(u *selfupdate.Unsupported) string {
			if u.Tool == selfupdate.OldMiseTool {
				return "mise unuse -g " + selfupdate.OldMiseTool + ", then mise use -g " + selfupdate.MiseTool + "@latest"
			}
			// A refusal names a command, also where mise has nothing to install: loupe may be current already.
			run, _ := liveAdvice(ctx, deps, u)
			return run
		},
		notWritable: func(dir string) string {
			return "run it as a user who can write " + dir + ", or reinstall with " + curlInstall + " into a directory you own"
		},
		renamed: func(path string) string {
			return "remove " + path + ", then reinstall with " + curlInstall + ", which names the binary loupe"
		},
	})
	if err != nil {
		return err
	}
	root, err := run.DataRoot(deps.Getenv)
	if err != nil {
		return err
	}
	background, _ := cmd.Flags().GetBool("background")
	if background {
		// No person waits on the background update to stop a program that hangs, and it holds the install lock.
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, selfupdate.InFlight)
		defer cancel()
	}
	done, err := install(ctx, deps, deps.updateEnv(root), dir, background)
	if err != nil {
		return err
	}
	if wantJSON(cmd) {
		return writeSuccess(deps.Stdout, commandName(cmd), invocation{}, nil, map[string]any{"from": current, "to": done.To})
	}
	_, err = fmt.Fprintln(deps.Stdout, updatedLine(current, done, background))
	return err
}

// updatedLine says what update did to the binary. Only a swap, by this update or by another that it waited for,
// changes the version. It claims nothing about the plugins: the script says on stderr what it did with each, and it
// skips them all under CI or LOUPE_NO_PLUGINS. The background update says only that the binary stays, since it also
// stays when the latest release is on the skip list.
func updatedLine(current string, done selfupdate.Done, background bool) string {
	switch {
	case done.Swapped || done.Replaced:
		return fmt.Sprintf("Updated loupe from %s to %s", current, done.To)
	case background:
		return fmt.Sprintf("loupe %s stays in place", current)
	default:
		return fmt.Sprintf("loupe %s is up to date", current)
	}
}

// install takes the install lock, installs the latest release and sets up its plugins. As the background update it
// records how that ended, for the next command a person reads; a person's update instead drops the record, since
// they read its lines.
func install(ctx context.Context, deps Deps, env selfupdate.Env, dir string, background bool) (selfupdate.Done, error) {
	done, outcome, err := installSteps(ctx, deps, env, dir, background)
	// Only a swap names the version that is now in place. Before one, the record keeps the version it was started for.
	to := ""
	if done.Swapped {
		to = done.To
	}
	switch {
	case background && err != nil:
		_ = selfupdate.Finish(env, to, outcome, err.Error())
	case background:
		_ = selfupdate.Finish(env, to, outcome, "")
	case done.Swapped:
		_ = selfupdate.Forget(env)
	}
	return done, err
}

// installSteps returns, with an error, the outcome the background update records for it.
func installSteps(ctx context.Context, deps Deps, env selfupdate.Env, dir string, background bool) (selfupdate.Done, string, error) {
	// The state that says how an update ended lives in the data root, so an update that could not write it does not
	// start.
	if err := os.MkdirAll(env.Root, 0o755); err != nil {
		return selfupdate.Done{}, selfupdate.Failed, err
	}
	release, err := selfupdate.LockInstall(dir, env.Root, selfupdate.InstallWait)
	if err != nil {
		return selfupdate.Done{}, selfupdate.Failed, err
	}
	defer release()
	done, err := selfupdate.Install(ctx, env, filepath.Join(dir, "loupe"), background)
	switch {
	case err != nil:
		return done, selfupdate.Failed, err
	case done.Replaced:
		_, _ = fmt.Fprintf(deps.Stderr, "Another update installed loupe %s while this one waited\n", done.To)
		return done, "", nil
	case background && !done.Swapped:
		return done, "", nil
	}
	if err := setUpPlugins(ctx, deps, done, dir); err != nil {
		if done.Swapped {
			return done, selfupdate.PluginsFailed, err
		}
		return done, selfupdate.Failed, err
	}
	return done, selfupdate.Installed, nil
}

// setUpPlugins runs install.sh for the plugins alone, once the release's binary is in place. After a swap it is the
// script inside the archive that passed the binary's checks. Without one, when this release is already the latest,
// it is the release's own install.sh, checked against its checksums.
func setUpPlugins(ctx context.Context, deps Deps, done selfupdate.Done, dir string) error {
	vars := []string{"LOUPE_VERSION=" + done.To, "LOUPE_INSTALL_DIR=" + dir, "LOUPE_PLUGINS_ONLY=1", "LOUPE_UNINSTALL="}
	if done.Release != nil {
		return done.Release.SetUpPlugins(ctx, "loupe update", deps.Stderr, vars...)
	}
	script, err := selfupdate.Script(ctx, deps.releases(), done.To, "loupe update")
	if err != nil {
		return err
	}
	return selfupdate.RunScript(ctx, script, done.To, "loupe update", deps.Stderr, append(vars, "LOUPE_ARCHIVE=")...)
}

// home is the human's home directory, from which mise reads only its global config.
func (d Deps) home() string {
	return d.Getenv("HOME")
}

// miseInstall returns the refusal that says mise installed the running loupe under the new repository's name, or nil.
// An install of the old repository needs two commands, which update's refusal names, and mise is not asked about it.
func miseInstall(deps Deps) *selfupdate.Unsupported {
	_, err := selfupdate.Locate(deps.Executable)
	var u *selfupdate.Unsupported
	if errors.As(err, &u) && u.Reason == "mise" && u.Tool != selfupdate.OldMiseTool {
		return u
	}
	return nil
}

// cachedAdvice is what the human runs to install the latest release over the running loupe, for the warnings of
// capture and review, which use no network: `loupe update`, or for a loupe that mise installed, which update refuses
// and which therefore never updates itself, what mise answered at the last look, or a guess where it did not. It is
// false where nothing should be said: mise answered that it has nothing to install, as for a release that its
// minimum_release_age still holds back (specs/062-auto-update).
func cachedAdvice(deps Deps, root string) (string, bool) {
	u := miseInstall(deps)
	if u == nil {
		return updatecheck.Command, true
	}
	// A session's MISE_<NAME>_VERSION takes the place of every config in mise's answers, and an answer that mise
	// gave before it was set no longer holds.
	if selfupdate.Overridden(deps.Getenv, u.Tool) {
		return selfupdate.Guess(u).Say(), true
	}
	// An answer holds for a day at most. capture and review make no lookup of their own, and mise can make a release
	// that it held back eligible meanwhile.
	c := updatecheck.Read(updatecheck.CachePath(root))
	// A claim from the future, as after the clock was set back, is no fresher than one from a day before.
	age := deps.Now().Sub(c.CheckedAt)
	fresh := age >= 0 && age < updatecheck.CheckInterval
	if m := c.Mise; m != nil && fresh && m.Path == u.Path && m.Dir == deps.WorkDir && m.Home == deps.home() {
		if m.Held {
			return "", false
		}
		return selfupdate.MiseAdvice{Command: m.Command, Config: m.Config, Version: m.Version}.Say(), true
	}
	return selfupdate.Guess(u).Say(), true
}

// liveAdvice is what the human runs to install the latest release over the running loupe, for a command that may use
// the network: `loupe update`, or for a loupe that mise installed, what mise answers now, or a guess where it cannot.
// held says that mise has nothing to install, which selfupdate.HeldBack says.
func liveAdvice(ctx context.Context, deps Deps, u *selfupdate.Unsupported) (run string, held bool) {
	if u == nil {
		return updatecheck.Command, false
	}
	if selfupdate.Overridden(deps.Getenv, u.Tool) {
		return selfupdate.Guess(u).Say(), false
	}
	if a, ok := selfupdate.AskMise(ctx, deps.UpdateRun, deps.home(), deps.WorkDir, u); ok {
		return a.Say(), a.Held
	}
	return selfupdate.Guess(u).Say(), false
}

// runUpdateCheck says whether a newer release exists, from the same lookup that update makes.
func runUpdateCheck(cmd *cobra.Command, deps Deps, current string) error {
	latest, err := selfupdate.Latest(cmd.Context(), deps.releases())
	if err != nil {
		return err
	}
	newer := updatecheck.Available(current, latest) != ""
	if wantJSON(cmd) {
		return writeSuccess(deps.Stdout, commandName(cmd), invocation{}, nil, map[string]any{"from": current, "latest": latest, "newer": newer})
	}
	if newer {
		run, held := liveAdvice(cmd.Context(), deps, miseInstall(deps))
		if held {
			_, err = fmt.Fprintf(deps.Stdout, "loupe %s is out, and this is %s: %s\n", latest, current, selfupdate.HeldBack)
			return err
		}
		_, err = fmt.Fprintf(deps.Stdout, "loupe %s is out, and this is %s: run %s\n", latest, current, run)
		return err
	}
	_, err = fmt.Fprintf(deps.Stdout, "loupe %s is the latest release, and this is %s\n", latest, current)
	return err
}

// updateEnv is what an update needs from this process.
func (d Deps) updateEnv(root string) selfupdate.Env {
	return selfupdate.Env{Root: root, Version: d.loupeVersion(), Releases: d.releases(), GOOS: d.GOOS, Executable: d.Executable,
		Run: d.UpdateRun, Getenv: d.Getenv, Out: d.Stderr, Now: d.Now, Dir: d.WorkDir}
}

func (d Deps) releases() string {
	if d.Releases != "" {
		return d.Releases
	}
	return DefaultReleases
}

const uninstallHelp = `Remove loupe, and the loupe plugin from each of Claude Code, Codex and Pi on PATH and from
Antigravity. Review runs stay in the data root, and uninstall prints where it is.

uninstall downloads the install.sh of this release, checks it against the release's checksums.txt,
and runs it in its uninstall mode for the directory that holds this binary. That mode downloads
nothing. A marketplace that points at a local directory is left alone. When a plugin cannot be
removed, the binary stays, so uninstall can run again. A loupe on PATH that is a symlink to the
removed binary is removed too. CI and LOUPE_NO_PLUGINS leave the plugins installed, and the
output says so. The script's output goes to stderr.

A build that is not a release, and a binary that mise installed, are refused with the command
that removes them.

Result (--json):
  {"loupe": 1, "ok": true, "command": "uninstall", "removed": "0.21.0", "dataRoot": "/home/me/.local/share/loupe"}`

func newUninstallCmd(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:     "uninstall",
		Short:   "Remove loupe and its agent plugins, and keep the runs",
		Long:    uninstallHelp,
		Example: "  loupe uninstall",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runUninstall(cmd, deps)
		},
	}
}

// runUninstall runs this release's script, not the latest one, so it removes what this release installed.
func runUninstall(cmd *cobra.Command, deps Deps) error {
	current := deps.loupeVersion()
	if !updatecheck.IsRelease(current) {
		r := refusal.New(refusal.UpdateUnsupported, fmt.Sprintf("loupe %s is not a release, so uninstall cannot tell what to remove", current), "remove the binary by hand, then the plugins as "+pluginRemoval+" shows")
		r.Details = map[string]any{"reason": "not-release"}
		return r
	}
	dir, err := installDir(deps, installFixes{
		mise: func(u *selfupdate.Unsupported) string {
			return selfupdate.MiseUnuse(cmd.Context(), deps.UpdateRun, deps.Getenv, deps.home(), deps.WorkDir, u) + ", then remove the plugins as " + pluginRemoval + " shows"
		},
		notWritable: func(dir string) string {
			return "remove " + filepath.Join(dir, "loupe") + " as a user who can write " + dir + ", then the plugins as " + pluginRemoval + " shows"
		},
		renamed: func(path string) string {
			return "remove " + path + " by hand, then the plugins as " + pluginRemoval + " shows"
		},
	})
	if err != nil {
		return err
	}
	root, err := run.DataRoot(deps.Getenv)
	if err != nil {
		return err
	}
	ctx := cmd.Context()
	script, err := selfupdate.Script(ctx, deps.releases(), current, "loupe uninstall")
	if err != nil {
		return err
	}
	link := linkOnPath(filepath.Join(dir, "loupe"))
	if err := selfupdate.RunScript(ctx, script, current, "loupe uninstall", deps.Stderr, "LOUPE_UNINSTALL=1", "LOUPE_INSTALL_DIR="+dir); err != nil {
		return err
	}
	removeDangling(deps, link)
	if wantJSON(cmd) {
		return writeSuccess(deps.Stdout, commandName(cmd), invocation{}, nil, map[string]any{"removed": current, "dataRoot": root})
	}
	_, err = fmt.Fprintf(deps.Stdout, "Removed loupe %s. Your review runs stay in %s\n", current, root)
	return err
}

// linkOnPath is the loupe that PATH finds when it is a symlink to target, or nothing.
func linkOnPath(target string) string {
	found, err := exec.LookPath("loupe")
	if err != nil {
		return ""
	}
	if info, err := os.Lstat(found); err != nil || info.Mode()&os.ModeSymlink == 0 {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(found); err != nil || resolved != target {
		return ""
	}
	return found
}

// removeDangling removes link once the binary it reached is gone, so the person's shell finds no loupe at all.
func removeDangling(deps Deps, link string) {
	if link == "" {
		return
	}
	if _, err := os.Stat(link); !errors.Is(err, fs.ErrNotExist) {
		return
	}
	es := deps.errStyle()
	if err := os.Remove(link); err != nil {
		_, _ = fmt.Fprintf(deps.Stderr, "%s could not remove the symlink %s: %v\n", es.Emphasis(es.Warn).Render("warning:"), link, err)
		return
	}
	_, _ = fmt.Fprintf(deps.Stderr, "Removed the symlink %s\n", link)
}

// installFixes are the fixes each command gives for an install it cannot act on.
type installFixes struct {
	mise        func(u *selfupdate.Unsupported) string
	notWritable func(dir string) string
	renamed     func(path string) string
}

// installDir is the directory of the file that runs, through any symlink, so the script replaces or removes that file.
func installDir(deps Deps, fixes installFixes) (string, error) {
	path, err := selfupdate.Locate(deps.Executable)
	var unsupported *selfupdate.Unsupported
	if errors.As(err, &unsupported) {
		fix := ""
		switch unsupported.Reason {
		case "mise":
			fix = fixes.mise(unsupported)
		case "renamed":
			fix = fixes.renamed(unsupported.Path)
		default:
			fix = fixes.notWritable(unsupported.Dir)
		}
		r := refusal.New(refusal.UpdateUnsupported, unsupported.Error(), fix)
		r.Details = map[string]any{"reason": unsupported.Reason}
		return "", r
	}
	if err != nil {
		return "", err
	}
	return filepath.Dir(path), nil
}
