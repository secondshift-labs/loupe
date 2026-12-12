package selfupdate

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"time"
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
}

// HeldBack says that mise has nothing to install, for an advice with no Command. mise names no reason, so this does
// not promise one.
const HeldBack = "mise has no newer loupe to install yet; its minimum_release_age may still hold the release back"

// Say is the advice as words that follow "run" or "Ask the human to run", for an advice with a Command.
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
	InstallPath string `json:"install_path"`
	Source      struct {
		Path string `json:"path"`
	} `json:"source"`
}

// outdatedEntry is one tool that `mise outdated --json` lists. Bump is the release that `mise upgrade --bump` would
// install.
type outdatedEntry struct {
	Bump   string `json:"bump"`
	Source struct {
		Path string `json:"path"`
	} `json:"source"`
}

// uncheckedLine is how mise says, on stderr, that it could not look a tool up. It still prints {} and exits 0, which
// would read as nothing to install.
const uncheckedLine = "Could not check "

// AskMise asks mise which of its configs asks for the mise install of loupe that u names, and what upgrading it
// there would install, as mise's guide for tools that update themselves says. It looks first as from home, where only
// the global config counts, then as from dir, the working directory, where a project's config counts too: a global
// loupe run by its path inside a project that pins loupe is the global config's. It returns false where mise cannot
// be asked or could not look loupe up, and the caller guesses. A nil run means Exec. ctx bounds every call.
func AskMise(ctx context.Context, run Runner, home, dir string, u *Unsupported) (MiseAdvice, bool) {
	if run == nil {
		run = Exec
	}
	call := func(dir string, args ...string) ([]byte, bool) {
		if dir != "" {
			args = append([]string{"-C", dir}, args...)
		}
		callCtx, cancel := context.WithTimeout(ctx, miseLimit)
		defer cancel()
		ran := run(callCtx, "mise", args...)
		return ran.Stdout, ran.Err == nil && ran.Status == 0 && !strings.Contains(string(ran.Stderr), uncheckedLine)
	}
	views := []struct {
		dir    string
		global bool
	}{{home, true}, {dir, false}}
	for _, v := range views {
		if v.global && home == "" {
			continue
		}
		out, ok := call(v.dir, "ls", "--json", u.Tool)
		if !ok {
			return MiseAdvice{}, false
		}
		var entries []lsEntry
		if json.Unmarshal(out, &entries) != nil {
			return MiseAdvice{}, false
		}
		config := ""
		for _, entry := range entries {
			install := entry.InstallPath
			if resolved, err := filepath.EvalSymlinks(install); err == nil {
				install = resolved
			}
			if install != "" && strings.HasPrefix(u.Path, install+string(filepath.Separator)) {
				config = entry.Source.Path
			}
		}
		if config == "" {
			continue
		}
		args := []string{"outdated", "--bump", "--json"}
		if v.global {
			args = append(args, "--global")
		}
		out, ok = call(v.dir, append(args, u.Tool)...)
		if !ok {
			return MiseAdvice{}, false
		}
		var outdated map[string]outdatedEntry
		if json.Unmarshal(out, &outdated) != nil {
			return MiseAdvice{}, false
		}
		for _, o := range outdated {
			if o.Source.Path != config {
				continue
			}
			version := ""
			if toolName.MatchString(o.Bump) {
				version = o.Bump
			}
			if v.global {
				return MiseAdvice{Command: "mise upgrade --global --bump " + u.Tool, Version: version}, true
			}
			return MiseAdvice{Command: "mise upgrade --bump " + u.Tool, Config: config, Version: version}, true
		}
		return MiseAdvice{}, true
	}
	return MiseAdvice{Command: "mise use -g " + u.Backend + "@latest"}, true
}
