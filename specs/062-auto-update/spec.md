# Feature Specification: Automatic updates

**Feature Branch**: `062-auto-update`

**Created**: 2026-12-06

**Status**: Draft

**Input**: Owner request, 2026-12-06: loupe updates itself in the background, as a sister tool of this organization does. The owner chose the checks that tool makes before it replaces its binary: the release's checksum, the macOS signer and the build attestation. The owner also chose to start the update after any loupe command, not only after `capture`. Today loupe looks for a newer release once a day inside `capture`, warns in `capture` and `review`, and installs only when the human runs `loupe update` (`specs/048-update-warning`, `specs/055-update-flow`).

## At a glance

- **Subject**: after a command, at most once a day, loupe looks for a newer release. When it finds one, it starts `loupe update --background` as a detached process, which installs the release and the agent plugins and records how that ended. The next command that a person reads says how it ended, once.
- **Install**: `loupe update` installs the binary itself, in Go, where `install.sh` did it before. It downloads the archive beside the binary and checks it three ways: the checksum, the Developer ID team on macOS, and the build attestation where one exists. Then it runs the new binary before and after the swap, keeps the old one as `loupe.previous`, and puts it back if the new one fails in its place. Then it runs the `install.sh` inside the checked archive with `LOUPE_PLUGINS_ONLY=1` for the plugins.
- **Release**: `release.yml` gains an `attest` job that writes build provenance for each archive.
- **Off**: `LOUPE_NO_AUTO_UPDATE` stops the background install and keeps the lookup and the warnings. `LOUPE_NO_UPDATE_CHECK` and `CI` stop all of it, as before. An install that `loupe update` refuses, such as one under mise, gets no background install. Its warnings name what mise answers, as mise's guide for tools that update themselves says: the daily lookup asks `mise ls --json` and `mise outdated --bump --json` which config asks for that loupe and whether mise has a newer release for it, and keeps the answer for `capture` and `review`, which use no network. `loupe uninstall` of a mise install names `mise unuse` for the config that asks for that loupe, as `mise ls` alone answers, with no network: `-g` for the global config and `--path <config>` for any other, since `mise unuse` without it edits the first config that mise loads, `mise uninstall <backend>@<version>` of the running copy alone where no config asks for it, and `mise unuse <name>` in the config that asks for it where mise cannot say. loupe asks `mise outdated` only for a backend whose releases mise reads from GitHub (github, aqua, ubi), since Principle III allows no other registry; for another backend the command stands with no release. A lookup writes the release and mise's answer only while `update-check.json` still holds its own claim, so that one that a later claim took over, as after the clock was set back, never passes for the later one. loupe finds mise on `PATH` and runs it only where it trusts it, by the resolved path that it checked, and runs none where there is no such mise, so that a link changed after the check runs nothing else. mise runs with `MISE_USE_VERSIONS_HOST=false`, so that it asks the GitHub API for releases and no host of its own (Principle III). The claim of a lookup drops mise's earlier answer, so a lookup that fails leaves the warnings to the guess, and never to an answer from a day before. `capture` and `review` take a kept answer for a day at most, since they make no lookup of their own, and none from a claim in the future, as after the clock was set back. A lookup waits for the state lock no longer than its deadline, and writes no empty answer. The command is `mise upgrade --global --bump <name>` for the global config, `mise upgrade --bump <name>` with the project config that it edits, `mise -C <home> upgrade --bump <name>` for home's own `mise.toml` seen from a working directory outside home, with home in single quotes where a shell would split it, or `mise use -g <backend>@latest` where no config asks for it, with the name that mise's config gives loupe, an alias too. The command names the release that mise would install, from its `latest`, or its `bump` where it gives no `latest`, which `minimum_release_age` can make an earlier one than the latest. Where mise still holds every newer release back, there is no warning, while a refusal of `loupe update` still names the command. Where mise names the config and then cannot say whether it has a newer release, the command for that config stands. mise is asked within the lookup's own deadline, and its answer holds for the working directory that the lookup ran from, since a project's config can ask for another release, and for the `HOME` that it ran under, since another home has another global config. Where mise could not answer, says on stderr that it could not look loupe up, names home's own `mise.toml` for a home that no quoted word carries, as with a quote or a backslash in it, or cannot name the config, as where the session sets `MISE_<NAME>_VERSION` in the place of every config, where a config asks for loupe and for another copy than the one that runs, or where the global config and a project's, seen from the working directory, both ask for the copy that runs, or where the mise on `PATH`, or a directory above it up to the root that is not sticky, is one that somebody other than the user or root can change, which loupe does not run, the warnings name `mise upgrade --bump <name>`, or `mise use -g <backend>@latest` where no mise config names loupe.
- **Constitution**: 6.0.0 lets Principle III's network access include the checks of a release's provenance, and states that an update loupe starts by itself runs as one process that ends.

## Problem

**A machine stays on an old release until a person acts.** The warning in `capture` goes to the agent, which is told to ask the human to run `loupe update`. The notice in `review` reaches the human, but only when a review opens. A machine where both are missed, or ignored, runs an old binary with an old plugin. A fix or a new skill step reaches it late, or never.

**`loupe update` checks less than it could.** It checks that `install.sh` matches the release's `checksums.txt`, and the script checks the archive the same way. Nothing checks that the macOS binary carries the same Developer ID as the one it replaces, nothing checks build provenance, and the script swaps the binary in place with no way back if the new one fails there.

## Relationship to earlier specifications

- `specs/048-update-warning`: the daily lookup moves out of `capture` and runs after any command. It reads the latest release's `checksums.txt`, as `loupe update` does, where it called the GitHub API before, so it needs no token. The `update-available` warning in `capture` and the notice in `review` stay, read from the same cache file.
- `specs/049-apply-mode`: its FR-008 stands. A command on a local run, and a local capture, contact no GitHub, so no lookup follows them. The cached warning that a local capture MAY carry comes from a lookup after another command.
- `specs/055-update-flow`: this spec reverses its answer "No silent auto-update" (owner, 2026-12-06). Its reason was that an update inside an agent session would swap the skill under a running agent and run downloaded code with no human present. That risk is accepted, as the owner's other tool accepts it: a session keeps the skills that it already loaded, and the new binary reads every run file that the old one wrote (`docs/versioning.md`). The code that runs unasked is a release that passed every check below. `loupe update` stays, and gains `--check`.
- `specs/061-plugin-hooks`: constitution 5.0.0 says that a host-only mechanism MUST NOT download or install, and spec 061 gave spec 055's reason for it. That reason no longer holds, but the rule stands: an install from a hook would reach Claude Code users alone, and would skip the checks that this spec makes.
- `specs/047-install-script`: `install.sh` gains `LOUPE_PLUGINS_ONLY` and `LOUPE_ARCHIVE`, which `loupe update` sets. The script keeps installing the binary when a person runs it.
- `specs/001-loupe-v1/contracts/cli.md` changes: the update check, `loupe update`, a new refusal code `release-unverified`, and the variables `LOUPE_NO_AUTO_UPDATE` and `LOUPE_REQUIRE_ATTESTATION`.
- `docs/install.md` describes the background update and how to turn it off. The Unverified list gains what only a real release can show.

## Clarifications

### Settled in this specification

- Q: Update without a person asking? → A: Yes (owner, 2026-12-06). Spec 055's answer is reversed, as above.
- Q: Which checks before the swap? → A: All three that the owner's other tool makes (owner, 2026-12-06): the archive's SHA-256 against the release's `checksums.txt`, a valid signature of the Developer ID team that signed the running binary on macOS, and the archive's build provenance attestation through `gh`. A release that has an attestation MUST pass it. Once one has passed on a machine, that machine installs no release without one. The record of it, `loupe.attested`, sits beside the binary it guards, so an update under another data root reads it too, and a record that cannot be read counts as one. `LOUPE_REQUIRE_ATTESTATION` asks for one from the start. A question that `gh` cannot answer counts as no attestation. Releases had no attestation before this spec, so the first one installed after it may have none.
- Q: When does the lookup run? → A: After any command (owner, 2026-12-06), so that a machine that never captures still updates. It runs after the command's own output, for a command whose own code ran, success or refusal. It does not run after `--version`, help, a usage refusal, `update` or `uninstall`. Nor after a command on a local run, which spec 049's FR-008 already keeps off GitHub; this spec leaves that requirement as it is. `--version` stays free of side effects, because the installer and spec 061's hook both run it.
- Q: On by default? → A: Yes, as in the owner's other tool. `LOUPE_NO_AUTO_UPDATE` turns it off.
- Q: Who installs the plugins? → A: The release's own `install.sh`, with `LOUPE_PLUGINS_ONLY=1`, after the binary is in place. The script already sets up Claude Code, Codex, Pi and Antigravity, so this spec writes no second copy of that in Go. The copy that runs is the one inside the archive that `update` checked, and `LOUPE_ARCHIVE` hands the script that archive, which holds Antigravity's skills. A script fetched beside the archive would pass only the checksum, so a person who can change a release's files could run code on every machine that updates unasked, even one whose signer and attestation checks would refuse their archive.
- Q: What does a release that fails in its place do? → A: The old binary goes back, and the version goes on a skip list. The background update skips it from then on. `loupe update` tries it again, because a person reads why.
- Q: Who hears how it ended? → A: The next command whose stderr is a terminal, once. An agent's commands, whose stderr is a pipe, leave the word for a command that a person runs.
- Q: Pin the attestation to the release workflow? → A: Yes (owner, 2026-12-06). `--repo` alone accepts an attestation that a workflow on any branch of the repository made, so it proves only push access. `update` passes `--cert-identity https://github.com/secondshift-labs/loupe/.github/workflows/release.yml@refs/heads/main` and `--source-ref refs/heads/main`. Both were run against real releases of the owner's other tool, whose `attest` job has the same shape. The exact identity passed. An identity cut short, on another ref or of another workflow failed, as did another source ref. `--signer-workflow` is not used: it matches the workflow's path as a prefix, so `.../release.y` passed too.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - A machine updates itself (Priority: P1)

A person installed loupe with `install.sh`. A new release comes out. The next day, after a `loupe list`, loupe finds it, starts the background update, and says so. Later, `loupe review` opens on the new binary, and the first command after that says that loupe updated itself.

**Why this priority**: It is the feature.

**Independent Test**: Run a command as a release, with a fake release that is newer and a recording stand-in for the detached start, and read the state, the log line and stderr.

**Acceptance Scenarios**:

1. **Given** a release build, no lookup in the last 24 hours and a newer release, **When** any command ends, **Then** loupe records the lookup, records the update, and starts `loupe update --background` from the data root with its output appended to `update.log`.
2. **Given** an update that installed the release and its plugins, **When** the next command runs on the new binary with stderr on a terminal, **Then** stderr says once that loupe updated itself from the old version to the new one.
3. **Given** the same, **When** the next command runs under an agent with stderr on a pipe, **Then** it says nothing and keeps the record for a later command.

### User Story 2 - A release that fails a check is not installed (Priority: P1)

**Why this priority**: The update runs code that nobody asked for at that moment, so it must refuse a release that it cannot trust.

**Independent Test**: Run `loupe update` against a fake release whose archive, signer, attestation or binary fails, and check that the binary is unchanged.

**Acceptance Scenarios**:

1. **Given** an archive whose SHA-256 differs from `checksums.txt`, **Then** `update` refuses `download` and the binary is unchanged.
2. **Given** macOS and a running binary signed by a Developer ID team, **When** the new binary carries no valid signature of that team, **Then** `update` refuses `release-unverified`.
3. **Given** an archive with an attestation that `gh attestation verify` rejects, **Then** `update` refuses `release-unverified`, whatever the machine asked for.
4. **Given** a machine that installed an attested release, **When** the next release has none, **Then** `update` refuses `release-unverified`.
5. **Given** a new binary whose `--version` or `update --check` fails before the swap, **Then** `update` refuses `release-unverified` and nothing is replaced.
6. **Given** a new binary that fails `--version` in its place, **Then** `update` puts the old binary back, puts the version on the skip list and refuses `install-failed`.

### User Story 3 - A person turns it off, or cannot have it (Priority: P2)

**Independent Test**: Run a command with each switch, and from each install that `loupe update` refuses.

**Acceptance Scenarios**:

1. **Given** `LOUPE_NO_AUTO_UPDATE`, **Then** the lookup and the warnings run, and no update starts.
2. **Given** `LOUPE_NO_UPDATE_CHECK`, `CI`, a token in `GH_TOKEN` or `GITHUB_TOKEN` that starts `ghs_`, or a build that is not a release, **Then** no lookup runs and no update starts.
3. **Given** a binary under mise, not named `loupe`, or in a directory loupe cannot write, **Then** no update starts. For a binary that mise installed, which a directory above it shows, up to the root, by holding `.mise.backend.toml` (default layout) or `.mise-install.toml` (identity layout) whose backend is loupe's, as a kind of mise's backends with loupe's repository, and that the binary's owner or root owns and no group and nobody else can write, as a file and not a link, so that another user who can write a shared directory above the binary cannot stop its updates, as mise's guide for tools that update themselves says, wherever `MISE_DATA_DIR` or `MISE_INSTALLS_DIR` puts it, the warnings, `loupe update --check` and the refusal of `loupe update` name what mise answers for the config that asks for that install, as the Off bullet says, with the name that the marker records, since that install never updates itself. A marker of another tool's install makes the binary no mise install of loupe, and a binary under mise's installs is still refused by its path. A marker with no backend says nothing, and the look goes on above it. An install of the old `github:eriksaulnier/loupe` keeps the two commands that move it. For the others, the warnings still name `loupe update`, which refuses with that install's fix.

### Edge Cases

- **No network**: the lookup is recorded before it is made, so a machine offline pays the 2-second limit at most once a day, as before.
- **A data root that cannot be written**: the record of the lookup fails, so no lookup is made. A data root that is not there yet is created first, so a machine that has captured nothing still looks.
- **Only local runs**: a machine whose every command acts on a local run makes no lookup, and updates once a command such as `loupe list` or a pull request capture runs there.
- **Two commands end together**: the one that takes the state lock looks. The other skips without waiting.
- **The terminal closes**: the update runs in its own session, so it goes on.
- **`loupe update` while the background update runs**: both take the install lock, and the second waits up to 60 seconds. Then it asks the binary in place for its version. When another update replaced it, the second installs nothing and says so.
- **An update killed midway**: the swap is a rename, so the binary is whole, old or new. After 30 minutes with no outcome recorded, the next command says that the update did not say how it ended.
- **A release published before its attestation**: the `attest` job runs after goreleaser. A machine that looks in between sees no attestation, and refuses if it requires one. The next day's lookup tries again.
- **Linux**: there is no signer to check. The checksum and the attestation still apply.
- **A running binary with no Developer ID signature on macOS**: there is no team to compare, so the signer is not checked, and the log says so.
- **No `gh`, or `gh` signed out**: the attestation counts as missing, which refuses only on a machine that requires one.
- **A skill loaded before the swap**: the session keeps it until it restarts, and its next `loupe` command runs the new binary. A flag that the new release dropped would fail there. That is the risk spec 055 named, which the owner accepts.

## Requirements *(mandatory)*

### Functional Requirements

The lookup:

- **FR-001**: After a command whose own code ran, loupe MUST look for a newer release when the last lookup is 24 hours old or more. It MUST NOT look after `--version`, help, cobra's completion request, a usage refusal, `update` or `uninstall`, nor after a command on a local run or a local capture, which `specs/049-apply-mode`'s FR-008 keeps off GitHub.
- **FR-002**: It MUST NOT look for a build that is not `X.Y.Z`, under `CI`, under `LOUPE_NO_UPDATE_CHECK`, or with a `GH_TOKEN` or `GITHUB_TOKEN` that starts `ghs_`.
- **FR-003**: It MUST record the time of the lookup in `update-check.json` before it makes it, under a lock that it takes without waiting, and MUST skip the lookup when it cannot. It MUST read the version from the latest release's `checksums.txt` within 2 seconds, and record it.
- **FR-004**: `capture` MUST NOT look up itself. Its `update-available` warning and `review`'s notice MUST read the cache as before.

The background update:

- **FR-005**: When the lookup finds a newer release, `LOUPE_NO_AUTO_UPDATE` is empty, the version is not on the skip list, the binary is one that `loupe update` accepts and still reports the running version, and no update recorded in the last 30 minutes is unfinished, loupe MUST record the update in `update.json` and start `loupe update --background` from the resolved binary, in its own session, with the data root, made absolute, as its working directory and its `LOUPE_HOME`, and stdout and stderr appended to `update.log`. When the start fails, it MUST put back the record that it replaced, or remove its own when it replaced none. A command that outlived an update, whose binary in place now reports another version, MUST start nothing.
- **FR-006**: Before it starts the update, loupe MUST cut `update.log` to nothing when it is over 1 MiB, and append a line with the time, the running version and the version to install.
- **FR-007**: With stderr on a terminal, the command MUST say that the update started. It MUST say nothing otherwise.
- **FR-008**: `--background` MUST be hidden from help. Under it, `update` MUST skip a version on the skip list, MUST NOT run the plugin step when nothing newer exists, and MUST record its outcome in `update.json`: the version, and whether it installed, failed with its message, or installed the binary but not the plugins.
- **FR-009**: A later command with stderr on a terminal MUST say how a recorded update ended, once, and remove the record: installed; installed without the plugins; failed with its message; or, 30 minutes on with no outcome, that it did not say how it ended. A binary that is neither the old version nor the new one ends the record with no line. The old version, in a command that ran through the swap, MUST leave an installed record for the new version to report.

The install:

- **FR-010**: `update` MUST take the install lock, waiting up to 60 seconds, and then run the binary in place with `--version`. When that no longer reports the running version, it MUST install nothing and say that another update replaced it.
- **FR-011**: It MUST download the release's `checksums.txt` and this platform's archive into a new directory beside the binary, check the archive's SHA-256, and extract `loupe` and `install.sh` from it. An archive that holds either not MUST refuse `release-unverified`.
- **FR-012**: On macOS, when a Developer ID team signed the running binary, the new binary MUST carry a valid signature of that team, checked with `codesign --verify --strict` and a requirement that names the team. Otherwise it MUST refuse `release-unverified`.
- **FR-013**: It MUST ask `gh` whether the archive's digest has a build provenance attestation in `secondshift-labs/loupe`, naming `github.com` as the host to both `gh` calls so that `GH_HOST` cannot send them to different servers. When it has one, `gh attestation verify` MUST pass with the certificate identity of `release.yml` at `refs/heads/main` and the source ref `refs/heads/main`, or `update` refuses `release-unverified`, and the version MUST be recorded as the first that passed in `loupe.attested` beside the binary. When it has none, or `gh` cannot answer, `update` MUST refuse `release-unverified` when `loupe.attested` names a version, exists but names none or cannot be read, or `LOUPE_REQUIRE_ATTESTATION` is set, and MUST say that it installs a release without one otherwise.
- **FR-014**: It MUST run the new binary with `--version`, which must print `loupe version <version>`, and with `update --check`, which must exit 0, before it replaces anything. A failure MUST refuse `release-unverified`.
- **FR-015**: It MUST copy the running binary to `loupe.previous` beside it, rename the new binary into place, and run `--version` there. When that fails, it MUST rename `loupe.previous` back, put the version on the skip list, and refuse `install-failed` with `details.rolledBack` true.
- **FR-016**: It MUST then run the `install.sh` from the checked archive with `LOUPE_VERSION`, `LOUPE_INSTALL_DIR`, `LOUPE_PLUGINS_ONLY=1`, an empty `LOUPE_UNINSTALL` and `LOUPE_ARCHIVE` naming a copy of the checked archive. A script that exits non-zero MUST refuse `install-failed`, as before.
- **FR-017**: When the running version is the latest, `update` MUST run only the step in FR-016, so that a missing plugin is set up again, as before. With no checked archive, it MUST download the release's `install.sh`, refuse `download` unless `checksums.txt` covers it and matches it, and run it with an empty `LOUPE_ARCHIVE`. A successful install MUST remove its version from the skip list.
- **FR-018**: `update --check` MUST print the latest release and whether it is newer than the running one, install nothing, and exit 0. Under `--json` its payload MUST be `from`, `latest` and `newer`.

The script and the release:

- **FR-019**: With `LOUPE_PLUGINS_ONLY` non-empty, `install.sh` MUST NOT replace or stage the binary, and MUST set up the plugins at that release. With `LOUPE_ARCHIVE` also non-empty, it MUST read the archive from that file and download nothing. Otherwise it MUST download, check and extract the archive as before. goreleaser MUST put `install.sh` in each archive. With `LOUPE_UNINSTALL`, the script MUST also remove `loupe.previous` and `loupe.attested` beside the binary.
- **FR-020**: `release.yml` MUST attest each archive of a release after goreleaser publishes it, in a job of its own with `id-token: write` and `attestations: write` and no signing secret, after checking the archives against the checksums that the goreleaser job took as it built them, which it passes on as a job output. The release's own `checksums.txt` MUST NOT be the reference, since it can change with the archives.

Both:

- **FR-021**: Tests MUST run against a fake release server, stand-ins for `codesign`, `gh` and the new binary, and a recording stand-in for the detached start, and MUST NOT reach a network host (Principle VII).
- **FR-022**: `contracts/cli.md`, `docs/install.md`, the Unverified list and the `AGENTS.md` rows MUST describe the change.

### Key Entities

- **`update-check.json`**: the cache of spec 048, unchanged in shape: the time of the last lookup and the version it found.
- **`update.json`**: at the data root. The record of the background update (`startedAt`, `from`, `to`, `outcome`, `error`) and the skip list (`skip`). A damaged file reads as empty, since an update can learn all of it again.
- **`loupe.attested`**: beside the binary. The first version whose attestation passed for that binary, on one line. `install.sh` removes it and `loupe.previous` with the binary.
- **`update.lock`**: a flock held for each read and write of the two files. **`update-install.lock`**: a flock held for a whole install.
- **`update.log`**: the background update's output.
- **`loupe.previous`**: the binary that the last install replaced, beside the binary.

## Success Criteria *(mandatory)*

- **SC-001**: A release install that is not under mise, named otherwise or unwritable reaches each new release within a day of its next command, with no person acting.
- **SC-002**: No check that fails leaves a new binary in place, and a binary that fails in its place is replaced by the old one.
- **SC-003**: A person learns how each background update ended from the next command they run.
- **SC-004**: `mise run check` passes.

## How

1. Constitution 6.0.0, in a commit of its own.
2. This spec.
3. `ci(release)`: the `attest` job.
4. `install.sh`: `LOUPE_PLUGINS_ONLY` and `LOUPE_ARCHIVE`, with tests in `install_script_test.go` and `install_plugins_test.go`, and `install.sh` in each archive.
5. A refactor that moves the release downloads, the checksum check and the check of the binary's place from `internal/cli/selfupdate.go` into a new package, `internal/selfupdate`. No behavior changes.
6. `loupe update` installs in Go with the checks, `loupe.previous`, the way back, the skip list and `--check`. The new refusal code `release-unverified`.
7. The background update: the lookup after a command, the start, the record, the outcome line, and the removal of `capture`'s own lookup.
8. Documentation: `contracts/cli.md`, `docs/install.md`, the Unverified list, `AGENTS.md`.

`internal/selfupdate` runs `codesign`, `gh` and the new binary through a runner that tests replace. It adds no Go module. The tar and gzip readers are the standard library's.

### Constitution Check

| Principle | Result | How the design meets it |
| :--- | :--- | :--- |
| I. A tool for agents, not a tool that uses agents | Pass | The update starts no model and no session. The plugin step manages loupe's own plugin through each host's plugin command, which 4.0.0 says is not invoking a reviewer. |
| II. Nothing posts unread under a human's name | Pass | Nothing reaches a pull request. |
| III. Local files, no service | Pass, as amended in 6.0.0 | The update is one process that ends, not a daemon. Its state is files at the data root. It reaches the release downloads, and `gh` reaches the GitHub API and the services that verify an attestation, which 6.0.0 allows. mise, asked about a loupe that it installed, runs with `MISE_USE_VERSIONS_HOST=false`, so that it too reaches the GitHub API and not mise's versions host. Every download is checked against the release's `checksums.txt` before it is used. |
| IV. Never touch the user's checkout | Pass | The update runs from the data root, never from a command's working directory, which may be a checkout. |
| V. Machine contract first | Pass | Each change is in `contracts/cli.md`. Under `--json`, stdout still carries one result; every line about an update goes to stderr. Run files do not change. |
| VI. Simplicity over ceremony | Pass | One package and no new module. The plugins stay in `install.sh`, which already handles each host. |
| VII. Verified means ran | Pass, with Unverified | Tests run each check, the swap and the way back against stand-ins. A real attestation, a real Developer ID signature and a detached update that outlives its terminal go on the Unverified list. |

### Complexity Tracking

| Departure | Why it is needed | Simpler alternative rejected because | Owner |
| :--- | :--- | :--- | :--- |
| Principle III, as 5.0.0 states it: `gh attestation verify` reaches services that check provenance, beyond the GitHub API | The owner asked for the attestation check, and `gh` fetches the trust roots it verifies against | Verifying in Go with a Sigstore library: a large new module, and the same hosts. Skipping the attestation: the owner chose all three checks | Amended: constitution 6.0.0 (owner, 2026-12-06) |
| Spec 055's "No silent auto-update" | A machine stays on an old release until a person acts | The warnings alone, which spec 048 and spec 055 tried | Reversed by the owner, 2026-12-06 |
| `loupe update` installs the binary in Go, not through `install.sh` | The swap needs the checks before it, `loupe.previous`, and the way back after it, and the script has neither the signer nor the attestation check | Running the checks in Go and the install in the script: the script would download the archive again, and the checks would cover a different download | This spec |
