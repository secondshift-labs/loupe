package cli

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/secondshift-labs/loupe/internal/refusal"
	"github.com/secondshift-labs/loupe/internal/run"
	"github.com/secondshift-labs/loupe/internal/selfupdate"
	"github.com/secondshift-labs/loupe/internal/updatecheck"
)

// looksForUpdate says whether loupe looks for a newer release after cmd (specs/062-auto-update). It does not after
// the root, which --version and help reach, after update and uninstall, which act on releases themselves, after help,
// after cobra's completion request, which runs at every press of Tab, or after a usage refusal. --version stays free
// of side effects because the installer runs it. Nor does it after a command on a local run, which spec 049's FR-008
// keeps off GitHub.
func looksForUpdate(cmd *cobra.Command, err error, inv invocation, getenv func(string) string) bool {
	if !cmd.HasParent() {
		return false
	}
	switch cmd.Name() {
	case "update", "uninstall", "help", cobra.ShellCompRequestCmd, cobra.ShellCompNoDescRequestCmd:
		return false
	}
	if help, _ := cmd.Flags().GetBool("help"); help {
		return false
	}
	if r, refused := refusal.As(err); refused && r.Code == refusal.Usage {
		return false
	}
	return !onLocalRun(cmd, inv, getenv)
}

// onLocalRun says that cmd acted on a local run, or was asked to: a local capture, or a run named by --run, an
// argument or LOUPE_RUN, which counts even when the command refused before it resolved the run.
func onLocalRun(cmd *cobra.Command, inv invocation, getenv func(string) string) bool {
	if cmd.Name() == "capture" {
		for _, name := range localCaptureFlags {
			if cmd.Flags().Changed(name) {
				return true
			}
		}
	}
	named := append([]string{inv.run, getenv("LOUPE_RUN")}, cmd.Flags().Args()...)
	if f := cmd.Flags().Lookup("run"); f != nil {
		named = append(named, f.Value.String())
	}
	for _, s := range named {
		if ref, err := run.ParseRef(s); err == nil && ref.Local > 0 {
			return true
		}
	}
	return false
}

// afterCommand runs once a command has written its own output. It says how a background update ended, looks for a
// newer release at most once a day, and starts the update in the background when it finds one.
func afterCommand(ctx context.Context, deps Deps) {
	current := deps.loupeVersion()
	if !updatecheck.Enabled(current, deps.Getenv) || installationToken(deps.Getenv) {
		return
	}
	root, err := run.DataRoot(deps.Getenv)
	if err == nil {
		// The background update runs in the data root, where a relative LOUPE_HOME would name another directory.
		root, err = filepath.Abs(root)
	}
	if err != nil {
		return
	}
	tell := deps.StderrIsTerminal != nil && deps.StderrIsTerminal()
	lines := selfupdate.AfterCommand(ctx, deps.updateEnv(root), selfupdate.After{
		Auto:  deps.Getenv(selfupdate.NoAutoEnv) == "",
		Tell:  tell,
		Start: deps.Detach,
	})
	es := deps.errStyle()
	for _, line := range lines {
		_, _ = fmt.Fprintf(deps.Stderr, "%s %s\n", es.Emphasis(es.Accent).Render("update:"), line)
	}
}

// installationToken says that an App installation token is set, which marks a pipeline that pins its version.
func installationToken(getenv func(string) string) bool {
	return strings.HasPrefix(getenv("GH_TOKEN"), "ghs_") || strings.HasPrefix(getenv("GITHUB_TOKEN"), "ghs_")
}
