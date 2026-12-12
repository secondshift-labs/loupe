# Install

loupe has two parts. The `loupe` binary does the work. The agent plugin teaches a review agent the workflow around it. A human reviewer needs both. A CI job needs only the binary. The install script sets up both, and keeps the plugin at the binary's release.

Builds exist for Linux and macOS, on amd64 and arm64.

## The binary

### With the install script

```sh
curl -fsSL https://secondshift-labs.github.io/loupe/install.sh | sh
```

The script downloads the latest release for your platform, checks it against the release's `checksums.txt` and puts `loupe` in `~/.local/bin`. It uses no sudo and edits no shell profile. It warns if that directory is not on your `PATH`, or if another `loupe`, such as a mise shim, comes first. A failed install leaves any existing binary in place.

Then it installs or updates [the agent plugin](#the-agent-plugin) for each of Claude Code, Codex and Pi that it finds on your `PATH`, at the same release as the binary. A plugin from `main` or another release is replaced, so each agent keeps one copy. A Claude Code or Codex marketplace that points at a local directory, as `mise run link` leaves one, is left alone. The script prints one line for each agent. A running agent session loads the new plugin when it restarts. When an agent's step fails, the script prints that agent's manual commands and exits 1, and the binary and the other agents stay installed.

When `~/.gemini/config/` exists, the script also copies the plugin's two skills into [Antigravity](#antigravity)'s global skills directory, `~/.gemini/config/skills/`, from the same release archive as the binary. Each run replaces both skill folders whole, and leaves every other skill there alone.

| Variable | What it does |
| :--- | :--- |
| `LOUPE_VERSION` | Installs this release instead of the latest, with or without the leading `v`. |
| `LOUPE_INSTALL_DIR` | Installs into this directory instead of `~/.local/bin`. |
| `LOUPE_NO_PLUGINS` | Any non-empty value skips the agent plugins, on install and on `loupe uninstall`, which then leaves them installed. `CI` has the same effect. |

```sh
curl -fsSL https://secondshift-labs.github.io/loupe/install.sh | LOUPE_VERSION=0.19.0 LOUPE_INSTALL_DIR="$HOME/bin" sh
```

To read the script first, download it, then run the copy you read:

```sh
curl -fsSLo install.sh https://secondshift-labs.github.io/loupe/install.sh
less install.sh
sh install.sh
```

loupe updates itself once a day, as [Automatic updates](#automatic-updates) describes. To update the binary and the plugins at once, run `loupe update`. It downloads the latest release's archive beside the binary and checks it against that release's `checksums.txt`. On macOS it checks that the new binary is signed by the same Developer ID team as yours, and, through `gh`, it verifies the archive's build attestation when the release has one, and accepts only one that the release workflow on `main` made. It runs the new binary before it replaces yours, keeps yours as `loupe.previous`, and puts it back if the new one fails where it is installed. Then it runs the `install.sh` inside that archive to update the plugins, so the script passes the same checks as the binary. It needs no GitHub token of its own. Without `gh`, or with a `gh` that is signed out, it treats the release as having no attestation, which it refuses once a release with one has been installed. From then on it needs `gh` signed in. `loupe update --check` says whether a newer release exists and installs nothing. Running the curl command again also updates both.

To remove loupe, run `loupe uninstall`. It removes the binary, the `loupe.previous`, `loupe.attested` and `loupe.lock` that `loupe update` keeps beside it, a symlink on your `PATH` that pointed at it, and the loupe plugin from each agent. It leaves your review runs in the data root, whose path it prints.

> [!NOTE]
> The checksum comes from the same release as the archive, so it detects a corrupt download, not a compromised release. The signer and the attestation, which `loupe update` checks and the script does not, are what tie a release to this repository's release workflow.

### With mise

```sh
mise use -g github:secondshift-labs/loupe@latest
loupe --version
```

> [!NOTE]
> mise hides releases younger than its `minimum_release_age`. Right after a release, the install fails with `no versions found for github:secondshift-labs/loupe matching date filter`. Wait, or run `mise settings add minimum_release_age_excludes "github:secondshift-labs/loupe"`.

When a release is out, loupe names the mise command that installs it, as mise answers for the config that asks for your loupe: `mise upgrade --global --bump loupe` for the global config, `mise upgrade --bump loupe` with the project config that it edits, `mise -C ~ upgrade --bump loupe` for a `mise.toml` in your home directory when you work outside it (the command names the directory's full path, in quotes if it has a space), or the `mise use` command above where no config asks for it, under the name that your config gives loupe, with the release that mise would install. Where mise still holds every newer release back with `minimum_release_age`, loupe says nothing. Unless mise's `pin` setting is on, `mise upgrade --bump` keeps how you asked for loupe: `latest` stays `latest`, and an exact version moves to the new release. An install made before loupe moved to secondshift-labs keeps the tool name `github:eriksaulnier/loupe`, which a command naming the new owner does not touch. Run `mise unuse -g github:eriksaulnier/loupe` first, then the `mise use` command above. mise does not install the plugin, so add [the agent plugin](#the-agent-plugin) by hand, and update it with the binary. `loupe update` and `loupe uninstall` refuse a binary that mise installed, and name the mise command instead.

### From a release archive

Each [release](https://github.com/secondshift-labs/loupe/releases) attaches one archive per platform and a `checksums.txt`. Download the archive for your platform, verify it and put `loupe` on your `PATH`. Set `os` to `darwin` or `linux` and `arch` to `arm64` or `amd64`. The last line MAY name any directory on your `PATH`.

<!-- x-release-please-start-version -->
```sh
version=0.29.1
os=darwin arch=arm64
archive="loupe_${version}_${os}_${arch}.tar.gz"
base="https://github.com/secondshift-labs/loupe/releases/download/v$version"
curl -fsSLO "$base/$archive"
curl -fsSLO "$base/checksums.txt"
grep -F "  $archive" checksums.txt | shasum -a 256 -c
tar -xzf "$archive" loupe
install loupe ~/.local/bin/
```
<!-- x-release-please-end -->

Where `shasum` is missing, pipe the same line to `sha256sum -c`.

> [!NOTE]
> Release builds for macOS are signed with a Developer ID and notarized by Apple. Pre-releases and releases from before signing are unsigned: `curl` and mise set no quarantine flag, but a browser does, so after downloading one of those in a browser, run `xattr -d com.apple.quarantine loupe` before you start the binary.

### In GitHub Actions

The repository is also an action that installs a release. [Unattended reviews in CI](ci-action.md#install-loupe-in-a-job) shows how to use it.

### Automatic updates

At most once a day, after a loupe command has finished, loupe reads the version of the latest release. If yours is older, it installs the new release in the background, in a process of its own that makes every check `loupe update` makes, and writes its output to `update.log` in the data root. The next command you run in a terminal says on one line how the update went. Until the new release is in place, `loupe capture` warns on stderr and `loupe review` shows a notice. A failed lookup never changes a command's output or exit code.

No lookup follows `--version`, help, `loupe update`, `loupe uninstall`, or a command on a local run, which never contacts GitHub. No update starts where `loupe update` would refuse: under mise, for a binary not named `loupe`, or in a directory you cannot write. A release that failed where it was installed is put back and skipped from then on; `loupe update` tries it again and says why.

To keep the lookup and the warnings and install nothing, set `LOUPE_NO_AUTO_UPDATE=1`. To turn off the lookup too, set `LOUPE_NO_UPDATE_CHECK=1`. Both are off in CI, with a GitHub App installation token, and for a build that is not a release.

Once a release's attestation has passed, `loupe.attested` beside the binary names that release, and from then on loupe refuses a release without one. A `loupe.attested` that cannot be read counts the same. `LOUPE_REQUIRE_ATTESTATION=1` makes loupe refuse one from the start.

## Pre-releases

A pre-release, such as `0.22.0-rc.1`, is a build of a branch that has not reached `main`. It is never the latest release, so every command above keeps installing the newest release. The release notes name the branch and the commit it was built from.

Install it with the script and a pin. The script pins each agent's plugin to the same tag:

```sh
curl -fsSL https://secondshift-labs.github.io/loupe/install.sh | LOUPE_VERSION=0.22.0-rc.1 sh
```

A pre-release differs from a release in four ways:

- The plugin shows the version in its branch's manifests, not the pre-release version. The pre-release does not change them.
- The binary shows no update notice, because the update check reads only `X.Y.Z` versions.
- The install action at the pre-release's tag still installs the last release unless you pass `version`, such as `version: v0.22.0-rc.1`.
- `loupe update` and `loupe uninstall` refuse it, because its version is not `X.Y.Z`.

To return to the release, run the install script again with no pin. It moves the plugins back too.

## The agent plugin

One plugin serves Claude Code, Codex and Pi, and Antigravity gets its two skills. Its `human-review` skill is the workflow that a review skill or agent follows. The agent captures the pull request, files findings, hands the run to you and answers your send-back notes. Its `human-decide` skill is the same workflow for local work: the agent captures uncommitted changes, a plan or a spec, files findings with the change it proposes, hands the run to you, and applies what you return. The plugin brings no review method of its own.

To connect a review skill you already have, see [the review workflow](review-workflow.md#adapting-a-review-skill-you-already-have).

The install script and `loupe update` set the plugin up for you. The commands below are for a binary from mise or a release archive. Use the tag of the release that `loupe --version` prints, so the skills match the binary, and repeat them with the new tag whenever you update the binary. A marketplace named `loupe` from another source blocks the add, so remove it first.

<!-- x-release-please-start-version -->
### Claude Code

```sh
claude plugin marketplace add secondshift-labs/loupe@v0.29.1
claude plugin install loupe@loupe
```

### Codex

```sh
codex plugin marketplace add secondshift-labs/loupe@v0.29.1
codex plugin add loupe@loupe
```
<!-- x-release-please-end -->

> [!IMPORTANT]
> Inside the Codex sandbox, loupe cannot reach GitHub, the clone's `.git`, its data directory or the terminal host's socket. Approve the skill's requests to run `loupe` outside the sandbox.

### Pi

Pi has no sandbox. `pi install` at a new tag replaces the earlier one.

<!-- x-release-please-start-version -->
```sh
pi install git:github.com/secondshift-labs/loupe@v0.29.1
```
<!-- x-release-please-end -->

### Antigravity

Antigravity has no plugin manager, so each release archive carries the two skills under `plugin/skills/`. To install them by hand, download and verify the archive as [From a release archive](#from-a-release-archive) shows, then run these commands in the same directory. Rerun them with each new release.

```sh
tar -xzf "$archive" plugin/skills
mkdir -p ~/.gemini/config/skills
rm -rf ~/.gemini/config/skills/human-decide ~/.gemini/config/skills/human-review
cp -R plugin/skills/human-decide plugin/skills/human-review ~/.gemini/config/skills/
```

The skills go only into `~/.gemini/config/skills/`. Codex and Pi already read `~/.agents/skills/`, so a copy there would load the skills twice for them.

### Claude Code hooks

In Claude Code the plugin also runs hooks when a session starts, and again after `/clear` or a compaction. loupe declares them for Claude Code alone: its Codex manifest names no hooks, and Pi and Antigravity get the skills alone. Each hook has a variable that turns it off: set it to any value in the environment Claude Code starts with.

| Hook | What it does | Off switch |
| :--- | :--- | :--- |
| Install notice | When no `loupe` on `PATH` answers `--version`, you and the agent both see one line with the step that fixes it. If loupe runs from `~/.local/bin` (`LOUPE_INSTALL_DIR` when set), the line says to put that directory on the `PATH` Claude Code starts with. Otherwise it gives the install command for the release that matches the plugin's version, with `LOUPE_VERSION` pinned and `LOUPE_NO_PLUGINS` set, so no plugin changes. The hook downloads and installs nothing itself, and it tells the agent not to install loupe unless you ask. | `LOUPE_NO_INSTALL_HINT` |
| Decide nudge | It adds one instruction to the agent's context: when work on local changes, a plan or a spec leaves three or more decisions for you, hand them over with the `human-decide` skill instead of listing them in chat or asking them with AskUserQuestion. You decide each one in `loupe review`. You do not see the instruction, and questions you asked to see in chat stay there. | `LOUPE_NO_DECIDE_HINT` |

If Claude Code can start without loupe on its `PATH`, for example when mise installed loupe and only your shell activates mise, the install notice comes back at each session start. Put loupe on that `PATH`, or set `LOUPE_NO_INSTALL_HINT`.

### Removing the plugin by hand

`loupe uninstall` removes the plugin for you. For a binary from mise or a release archive, remove it from each agent with these commands:

```sh
claude plugin marketplace remove loupe
codex plugin marketplace remove loupe
pi remove git:github.com/secondshift-labs/loupe
rm -rf ~/.gemini/config/skills/human-decide ~/.gemini/config/skills/human-review
```

Pi keys a plugin by its repository. A Pi plugin installed before loupe moved to secondshift-labs MUST be removed with `pi remove git:github.com/eriksaulnier/loupe` instead.
