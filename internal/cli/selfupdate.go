package cli

import (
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

update reads the latest release's checksums.txt, downloads that release's install.sh, checks it
against the checksums, and runs it for the directory that holds this binary. It runs even when
this release is the latest, so a plugin that is missing or on another release is set up again.
The script's output goes to stderr. LOUPE_NO_PLUGINS skips the plugins.

A build that is not a release, and a binary that mise installed, are refused with the command
that updates them.

Result (--json):
  {"loupe": 1, "ok": true, "command": "update", "from": "0.21.0", "to": "0.22.0"}`

func newSelfUpdateCmd(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:     "update",
		Short:   "Install the latest release and its agent plugins",
		Long:    selfUpdateHelp,
		Example: "  loupe update",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runSelfUpdate(cmd, deps)
		},
	}
}

func runSelfUpdate(cmd *cobra.Command, deps Deps) error {
	current := deps.loupeVersion()
	if !updatecheck.IsRelease(current) {
		r := refusal.New(refusal.UpdateUnsupported, fmt.Sprintf("loupe %s is not a release, so update cannot tell what it would replace", current), curlInstall)
		r.Details = map[string]any{"reason": "not-release"}
		return r
	}
	dir, err := installDir(deps, installFixes{
		mise: func(tool string) string {
			if tool == selfupdate.OldMiseTool {
				return "mise unuse -g " + selfupdate.OldMiseTool + ", then mise use -g " + selfupdate.MiseTool + "@latest"
			}
			return "mise use -g " + selfupdate.MiseTool + "@latest"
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
	releases := deps.releases()
	ctx := cmd.Context()
	latest, err := selfupdate.Latest(ctx, releases)
	if err != nil {
		return err
	}
	script, err := selfupdate.Script(ctx, releases, latest, "loupe update")
	if err != nil {
		return err
	}
	if err := selfupdate.RunScript(ctx, script, latest, "loupe update", deps.Stderr, "LOUPE_VERSION="+latest, "LOUPE_INSTALL_DIR="+dir, "LOUPE_UNINSTALL="); err != nil {
		return err
	}
	if wantJSON(cmd) {
		return writeSuccess(deps.Stdout, commandName(cmd), invocation{}, nil, map[string]any{"from": current, "to": latest})
	}
	_, err = fmt.Fprintf(deps.Stdout, "Updated loupe from %s to %s\n", current, latest)
	return err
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
		mise: func(tool string) string {
			return "mise unuse -g " + tool + ", then remove the plugins as " + pluginRemoval + " shows"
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
	mise        func(tool string) string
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
			fix = fixes.mise(unsupported.Tool)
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
