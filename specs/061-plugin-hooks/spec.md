# Feature Specification: Hooks in the Claude Code plugin

**Feature Branch**: `061-plugin-hooks`

**Created**: 2026-12-05

**Status**: Draft

**Input**: A brief of 2026-12-05 with a draft spec, "hooks in the Claude Code plugin". The plugin ships two skills and no hook. A machine can have the plugin and no binary, and an agent with several decisions for the human writes them into chat instead of handing them over through `human-decide`. The draft proposes two hooks, one for each gap, and lists the questions this spec answers. Where the draft and the repository's documents differ, the documents win. Each answer that is this spec's own recommendation, and not a decision of the owner, who commissioned it, is marked "recommendation of this spec".

## At a glance

- **Subject**: `plugin/hooks/hooks.json` and two POSIX `sh` scripts that it declares for Claude Code, both on `SessionStart`. Part 1 checks that `loupe` runs, and where it does not, shows the human and the agent the step that fixes it: the directory to put on `PATH`, or the command that installs the loupe release matching the plugin. Part 2 adds one instruction to the session's context: hand three or more decisions for the human to `human-decide` instead of listing them in chat.
- **Shape**: each part is one script in `plugin/hooks/`, one `SessionStart` entry in `hooks.json`, one off switch (`LOUPE_NO_INSTALL_HINT`, `LOUPE_NO_DECIDE_HINT`), one test file and one `shellcheck` argument in `mise run check`. Neither part reads the other's variable, file or output, so either can be removed without touching the other. Neither downloads, installs or writes anything.
- **Binary**: no change. No command, flag, refusal code, run file, contract or published format changes.
- **Constitution**: both hooks are Claude Code hooks, a mechanism that not every host offers, which Principle I allows since 5.0.0 (owner, 2026-12-05), as long as they download, install and change nothing.

## Problem

**A machine can have the plugin and no binary.** Both skills start with a `loupe` command. Where the binary is missing, the skill stops at its first step with `command not found`, in the middle of a review, and nothing names the release that matches the plugin. The install script sets up the plugin after the binary, but a plugin added by hand, or through a project's Claude Code settings, arrives without one. Today another plugin closes that gap for its own users with a session hook of its own, and everybody else gets no help.

**An agent with several decisions for the human writes them into chat.** At the end of a long or unattended run, an agent often holds a list of decisions: which of two fixes to keep, whether a plan's step should stay, what a spec should say. It writes them into its reply as prose, or as a numbered list, and the human answers in one message. They cannot accept one with a note, exclude one, or send one back with a question, and the agent's full proposal for each choice is buried in the list. `human-decide` exists for this case, and since `specs/057-decision-choices` a finding can carry two or three options with one recommended, which is the shape of such a decision. Nothing points the agent at it at that moment, so it is used only when the human asks for it. A skill's description is what makes an agent reach for it, and on 2026-10-25 Claude Code was seen listing a plugin skill by its bare name, without the description, so that an agent holding design decisions and review findings asked for them in chat and never loaded the skill.

## Relationship to earlier specifications

- `specs/006-agent-plugins`: the plugin held skills and manifests only. It gains `hooks/`, which Claude Code reads. The skills, the Codex manifest and the Pi package do not change, and the plugin still ships no command.
- `specs/047-install-script` and `specs/055-update-flow`: part 1 gives the human the documented install command with `LOUPE_VERSION` pinned to the plugin's version, which keeps spec 055's rule that the binary matches the skills. `install.sh` does not change. Spec 055 settled "no silent auto-update" partly because an update inside an agent session would "run downloaded code with no human present". The first build of this spec installed from the hook and ran into the same reason, so part 1 runs nothing it would download (Clarifications).
- `specs/049-apply-mode` and `specs/057-decision-choices`: part 2 points at the `human-decide` skill and the `options` shape. Neither changes.
- `specs/001-loupe-v1/contracts/cli.md`, `docs/comment-format.md`, `docs/tui-design.md` and `docs/versioning.md` do not change.
- `docs/install.md` gains a section on the two hooks and their variables. The Unverified list in `specs/001-loupe-v1/validation.md` gains the live checks. The `plugin/` row of `AGENTS.md` names the hooks.
- Constitution 5.0.0 amends Principle I for this spec (owner, 2026-12-05). A host integration MAY add instructions to an agent's context, or a notice to the human's screen, through a mechanism that only one host offers, such as a hook, and such a mechanism MUST NOT download, install or change anything. Before it, Principle I forbade every code path that only one host can reach.

## Clarifications

### Settled in this specification

Part 1, the install notice:

- Q: Install the binary, or only say how? → A: Only say how (the owner, 2026-12-05, on this spec's recommendation). The first build of this spec installed from the hook: it downloaded the `install.sh` of the plugin's release, checked it against that release's `checksums.txt`, as `loupe update` does, and ran it. Weighed against the documents, it ran downloaded code with no human asking for it at that moment, which is spec 055's reason against silent updates. It also gave Claude Code users an install that Codex and Pi users do not get. And it closed a narrow gap: `install.sh` installs the binary and the plugins together, so only a plugin added first meets it, once. A line at session start puts the right command in front of the human before the agent meets the failure in the middle of a skill, and tells the agent not to improvise an install.
- Q: What counts as having loupe? → A: `loupe --version` exits 0 from `PATH`, which is how the skills run it. A name on `PATH` that does not run, such as a shim with no version behind it, counts as missing.
- Q: And a loupe off `PATH`? → A: Where `$LOUPE_INSTALL_DIR/loupe`, or else `$HOME/.local/bin/loupe`, answers `--version`, the line says to put that directory on the `PATH` Claude Code starts with, ahead of any other loupe, and to restart Claude Code. That is the directory `install.sh` installs into, and the hook runs with Claude Code's `PATH`, which can lack a directory the person's shell adds. An install command there would install loupe where it already is.
- Q: Which command does the line give? → A: `curl -fsSL https://secondshift-labs.github.io/loupe/install.sh | LOUPE_VERSION=<version> LOUPE_NO_PLUGINS=1 sh`, the documented install with two variables. `<version>` is the version in `${CLAUDE_PLUGIN_ROOT}/.claude-plugin/plugin.json`, which release-please stamps at each release, so a plugin installed from `main` names the last release. `LOUPE_NO_PLUGINS` leaves the plugins alone, because the plugin is already there, and a plugin installed from another marketplace would otherwise gain a second copy from loupe's. Where the manifest names no release version, the line says so and gives the command without `LOUPE_VERSION`, which installs the latest release.
- Q: Who reads the line? → A: Both. `systemMessage` shows it to the human, who runs the step. `hookSpecificOutput.additionalContext` gives it to the agent, followed by one sentence: tell the human this when a loupe skill is needed, and do not install loupe or change `PATH` without being asked.
- Q: On which session starts? → A: `startup`, `clear` and `compact`, as part 2. A compaction or a `/clear` drops the agent's copy of the line, so it is added again. Where loupe runs, the hook costs one `loupe --version` and prints nothing.
- Q: How long may it take? → A: Its `timeout` is 10 seconds. It runs `loupe --version` and reads one file, and Claude Code waits for a synchronous `SessionStart` hook before it sends the first prompt.
- Q: Why no external command? → A: Part 1 reads the manifest and escapes the line for JSON with shell builtins, so it runs even where a host starts the hook without a usable `PATH`. Then it finds a loupe only in the install directory and otherwise gives the install command.

Part 2, the decide nudge:

- Q: Where does part 2 act? → A: At session start, by adding an instruction to the session's context (the owner, 2026-12-05). The first draft of this spec stopped the first AskUserQuestion call of three or more questions in a session. On review the owner pointed out that the case is the reverse of that tool's: AskUserQuestion takes a few short, high-level choices, and an agent with many detailed decisions does not use it, but writes them into its reply. A hook on that tool would miss the case it is for and interrupt calls that fit the tool. A `Stop` hook that reads the final reply and holds the turn open once was weighed: it would have to guess what is a question, and it would act after the human had already read the list in chat. The owner picked a nudge at session start, the approach the same earlier plugin took after the bare-name listing above.
- Q: On which session starts? → A: `startup`, `clear` and `compact`. A compaction or a `/clear` drops the context the hook added, so it is added again. A resumed or forked session keeps the context it had.
- Q: What does the instruction say? → A: That when work on local changes, a plan or a spec leaves three or more decisions for the human, such as the open questions at the end of a long run, the agent hands them over with `loupe:human-decide` instead of listing them in chat or asking them with AskUserQuestion; what the human can then do with each one; to load the skill before running a loupe command; and that fewer decisions, and questions the human asked to see in chat, stay in chat.
- Q: Why three? → A: Recommendation of this spec. One or two questions are most often a clarification, and handing them to a separate review window would cost the human more than it saves. Nothing in this repository can measure the number, so it is a phrase in the instruction that a later change can move.
- Q: Does the human see it? → A: No. It is one instruction for the agent at each session start, and a `systemMessage` would repeat it on the human's screen every time.
- Q: Does part 2 check that loupe is installed? → A: No. That would tie it to part 1's notion of where loupe lives. Where loupe is missing, the skill's first command fails, and the agent falls back to asking in chat.
- Q: Why no external command? → A: The script prints a constant with `printf`, a shell builtin, so it runs even where a host starts the hook without a usable `PATH`.

Both parts:

- Q: How are the hooks tested? → A: Go tests in `internal/cli` run each script with `sh`, as `internal/cli/install_script_test.go` does. Each test runs the exact command `hooks.json` declares through `sh -c`, with `${CLAUDE_PLUGIN_ROOT}` set to a path holding a space, and each part's test also runs its script with an empty `PATH`. Part 1's tests use stand-in `loupe` binaries, and stand-ins for `curl`, `wget`, `claude`, `codex` and `pi` that record any call.

Principle I:

- Q: Both hooks are declared for Claude Code alone, and Principle I said host integrations "MUST NOT add code paths that only one host can reach". Accept them as departures, amend the principle, or refuse them? → A: Amend (the owner, 2026-12-05, on this spec's recommendation). Constitution 5.0.0 lets a host integration add instructions to an agent's context, or a notice to the human's screen, through a mechanism that only one host offers, such as a hook, when every workflow stays completable without it and the person can turn it off, and forbids such a mechanism to download, install or change anything. The wording covers both parts and leaves out the install from a hook that this spec's first build had. An accepted departure would have left the principle saying MUST NOT while the plugin did it.

### Open for the owner

- **Codex.** The same earlier plugin reports that Codex loads a plugin's `hooks/hooks.json` when the Codex manifest names it under `hooks`, sets `CLAUDE_PLUGIN_ROOT` for it and reads the same output. Nobody here has run that, and this spec leaves the Codex manifest unchanged. If it holds, one line in that manifest would bring both parts to Codex, since neither reaches the network or writes a file, and only Pi would go without them. The owner decides whether to try it.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - A machine with the plugin and no binary (Priority: P1)

A person adds the loupe plugin to Claude Code by hand on a new machine and starts a session. No `loupe` runs. Before the first prompt, the person and the agent both read one line: no loupe runs, and this command installs the loupe release of the plugin's version. The person runs it. When a skill is needed before then, the agent repeats the command to the person instead of installing loupe by a route of its own.

**Why this priority**: Without the binary, both skills stop at their first step with `command not found`.

**Independent Test**: Run the script with no `loupe` on `PATH` and read the line.

**Acceptance Scenarios**:

1. **Given** no `loupe` on `PATH` or in `~/.local/bin`, **When** a session starts, **Then** the line gives the install command with `LOUPE_VERSION` set to the plugin's version.
2. **Given** a `loupe` on `PATH` that answers `--version`, **When** a session starts, **Then** the hook prints nothing.
3. **Given** a `loupe` in `~/.local/bin` that answers `--version` and none on `PATH`, **When** a session starts, **Then** the line names that directory and says to put it on `PATH`, and gives no install command.
4. **Given** a `loupe` on `PATH` that fails `--version`, and none in `~/.local/bin` that runs, **When** a session starts, **Then** the line gives the install command.
5. **Given** a manifest with no release version, **When** a session starts, **Then** the line says so and gives the command for the latest release.
6. **Given** `curl`, `wget`, `claude`, `codex` and `pi` on `PATH`, **When** the hook runs, **Then** none of them runs and no file is written.

---

### User Story 2 - A long run's decisions go to `human-decide` (Priority: P2)

A person starts a session, asks for a refactor and leaves it running overnight. The session compacts twice. At the end the agent holds five decisions about the changes it made. Its context carries the plugin's instruction, so instead of listing them in its reply, it loads `human-decide`, files each decision as a finding with its options and the full proposal of each, and hands the run to the person, who decides each one in `loupe review`. Earlier in the same session, it asked one clarifying question in chat.

**Why this priority**: The human gets per-decision notes and send-backs, and the agent's whole proposal, where today they get a list in chat. It is P2 because nothing breaks without it.

**Independent Test**: Run the script and read its output.

**Acceptance Scenarios**:

1. **Given** a session that starts, is cleared or is compacted, **When** the hook runs, **Then** it prints one JSON object whose `hookSpecificOutput.additionalContext` holds the instruction, and exits 0.
2. **Given** the instruction, **When** it is read, **Then** it names `loupe:human-decide`, the threshold of three decisions, chat and AskUserQuestion as what it replaces, what the human can do with each finding, and the exceptions.
3. **Given** no external command on `PATH`, **When** the script runs, **Then** it prints the same output.

---

### User Story 3 - The owner of a machine turns a hook off (Priority: P3)

A person's Claude Code starts without loupe on its `PATH`, because they install loupe with mise and activate it in their shell alone, or they want no instruction added. They set `LOUPE_NO_INSTALL_HINT=1` or `LOUPE_NO_DECIDE_HINT=1` in the environment Claude Code starts with.

**Why this priority**: The hooks speak at every session start without a prompt, so a person who does not want them needs a way out short of removing the plugin.

**Independent Test**: Run each script with its variable set and the state that would make it print.

**Acceptance Scenarios**:

1. **Given** `LOUPE_NO_INSTALL_HINT` set and no loupe, **When** a session starts, **Then** the notice prints nothing.
2. **Given** `LOUPE_NO_DECIDE_HINT` set, **When** a session starts, **Then** the nudge prints nothing.

### Edge Cases

- A host starts a hook without a usable `PATH`. Both scripts use shell builtins alone. Part 1 then finds a loupe only in the install directory and otherwise gives the install command, and part 2 prints its instruction.
- `plugin.json` holds no version, or one that is not a release version. The line gives the command for the latest release, and says the manifest names none.
- The plugin is loaded from a working tree with `mise run claude`. mise puts the build on `PATH`, so `loupe --version` runs and part 1 prints nothing.
- loupe runs from a directory that is neither on Claude Code's `PATH` nor the install directory, such as one that mise activates in the person's shell alone. The line gives the install command, which would install a second copy. The person puts loupe on that `PATH` or sets `LOUPE_NO_INSTALL_HINT`.
- Windows with Git Bash. No loupe build exists, so the command the line gives fails on that platform, and the line comes back at each session start. `LOUPE_NO_INSTALL_HINT` stops it.
- The human runs the install command in the middle of a session. The agent's next `loupe` runs, and its context still holds the line until a `/clear` or a compaction, which then adds nothing.
- The agent ignores either line and installs loupe, or lists its decisions anyway. Nothing catches it. The lines are suggestions, as a skill's description is.
- The decisions are not about local work, such as a choice between two libraries before any code exists. The instruction names local changes, a plan or a spec, so the agent asks in chat, or captures the question with `loupe capture --no-files`, which `human-decide` allows.
- Codex and Pi. loupe's Codex manifest names no hooks, and Pi loads the skills alone, so neither is meant to run either part, and the skills' own text stays the only pointer. Whether Codex finds `hooks/hooks.json` without a manifest field is not verified. If it did, with `CLAUDE_PLUGIN_ROOT` unset, each command would name `/hooks/...` and fail at every session start (the Unverified list).

## Requirements *(mandatory)*

### Functional Requirements

Part 1, the install notice:

- **FR-001**: `plugin/hooks/hooks.json` MUST declare a `SessionStart` entry with the matcher `startup|clear|compact` and one command hook, `sh "${CLAUDE_PLUGIN_ROOT}/hooks/suggest-install.sh"`, with `timeout` 10.
- **FR-002**: When `LOUPE_NO_INSTALL_HINT` is non-empty, the hook MUST exit 0 with no output.
- **FR-003**: When `loupe --version` exits 0 from `PATH`, the hook MUST exit 0 with no output.
- **FR-004**: Otherwise, when `<dir>/loupe --version` exits 0, where `<dir>` is `LOUPE_INSTALL_DIR` or else `$HOME/.local/bin`, the line MUST say that loupe is installed at `<dir>/loupe` and that running `loupe` does not reach it, and MUST say to put `<dir>` on the `PATH` that Claude Code starts with, ahead of any other loupe, and to restart Claude Code.
- **FR-005**: Otherwise the line MUST say that no loupe on `PATH` runs and give `curl -fsSL https://secondshift-labs.github.io/loupe/install.sh | LOUPE_VERSION=<version> LOUPE_NO_PLUGINS=1 sh`, with `<version>` read from `.claude-plugin/plugin.json` beside the script's directory. A version that is missing, does not start with `<digits>.<digits>.<digits>`, or holds anything but letters, digits, `.` and `-` MUST give instead a line that says the manifest names no release and gives the same command without `LOUPE_VERSION`.
- **FR-006**: The hook MUST print the line as one JSON object on stdout, with the line, prefixed `loupe plugin: `, in `systemMessage`, the same line followed by the instruction to the agent in `hookSpecificOutput.additionalContext`, and `hookEventName` `SessionStart`, and exit 0. The instruction MUST tell the agent to tell the human the line when a loupe skill is needed, and not to install loupe or change `PATH` unless the human asks. Text that is not a constant MUST be escaped for JSON.
- **FR-007**: The hook MUST NOT reach the network, write a file, or run any command but `loupe --version`, and apart from that MUST use no command outside the shell's builtins.

Part 2, the decide nudge:

- **FR-008**: `plugin/hooks/hooks.json` MUST declare a `SessionStart` entry with the matcher `startup|clear|compact` and one command hook, `sh "${CLAUDE_PLUGIN_ROOT}/hooks/suggest-human-decide.sh"`, with `timeout` 5.
- **FR-009**: When `LOUPE_NO_DECIDE_HINT` is non-empty, the hook MUST exit 0 with no output.
- **FR-010**: Otherwise it MUST print one JSON object on stdout whose `hookSpecificOutput` has `hookEventName` `SessionStart` and `additionalContext` holding the instruction, with no `systemMessage`, and exit 0. It MUST use no command outside the shell's builtins.
- **FR-011**: The instruction MUST say that when work on local changes, a plan or a spec leaves three or more decisions for the human, the agent hands them over with the `loupe:human-decide` skill instead of listing them in chat or asking them with AskUserQuestion. It MUST say that the skill files each decision as a finding with the change proposed, or with two or three options and the full proposal of each, and that the human decides each one in `loupe review` and can accept it, accept it with a note, exclude it or send it back. It MUST say to load the skill with the Skill tool before running a loupe command, and that fewer decisions, and questions the human asked to see in chat, stay in chat.

Both parts:

- **FR-012**: Each part MUST have its own script, its own `SessionStart` entry in `hooks.json`, its own test file and its own `shellcheck` argument in `mise run check`. Neither script MUST read the other's variable, file or output, and each test MUST find its own entry by its command.
- **FR-013**: The skills, the Codex manifest and the Pi package MUST NOT change.
- **FR-014**: Tests MUST run the scripts against stand-ins and MUST NOT reach a network host, use a pseudo-terminal or start an agent (Principle VII).
- **FR-015**: `docs/install.md` MUST describe each hook and its variable. The Unverified list in `specs/001-loupe-v1/validation.md` MUST name the live checks. The `plugin/` row of `AGENTS.md` MUST name the hooks.

### Key Entities

- **Install notice**: `plugin/hooks/suggest-install.sh`, run when a session starts, is cleared or is compacted.
- **Decide nudge**: `plugin/hooks/suggest-human-decide.sh`, run at the same three moments.

## Success Criteria *(mandatory)*

- **SC-001**: With the plugin and no loupe that runs, a session start shows the human and the agent one line with the step that makes loupe run: the directory to put on `PATH`, or the install command for the plugin's release.
- **SC-002**: Every session start, `/clear` and compaction in Claude Code adds the instruction to the agent's context, unless it is turned off.
- **SC-003**: With both variables set, neither hook prints anything. Neither hook ever downloads, installs or writes.
- **SC-004**: `mise run check` passes.

Whether either line changes what agents do, installing loupe or handing their decisions to `human-decide`, is not a criterion this repository can check. It needs sessions over time, like the questions on the Unverified list.

## How

1. This spec, in a commit of its own.
2. Part 1: its `SessionStart` entry in `plugin/hooks/hooks.json`, `plugin/hooks/suggest-install.sh`, `internal/cli/plugin_hook_install_test.go`, and the script's `shellcheck` argument in `mise.toml`.
3. Part 2: its `SessionStart` entry, `plugin/hooks/suggest-human-decide.sh`, `internal/cli/plugin_hook_decide_test.go`, and its `shellcheck` argument. Test first.
4. Documentation for each part in a commit of its own: its row in `docs/install.md`, its line of the Unverified list and its clause of the `AGENTS.md` row.

Neither part adds a runtime dependency. Both scripts use the shell's builtins alone, apart from part 1's `loupe --version`.

### How the amendment lands

The amendment is a commit of its own before this spec, as Governance asks: Principle I, the version, and the 5.0.0 entry that states what changed and why. Either part can still be removed alone: its commits go, its entry leaves `hooks.json`, and the amendment stands, since it permits such a hook and requires none.

### Constitution Check

| Principle | Result | How the design meets it |
| :--- | :--- | :--- |
| I. A tool for agents, not a tool that uses agents | Pass, as amended in 5.0.0 | Both hooks are Claude Code hooks, a mechanism that not every host offers, which 5.0.0 allows for instructions to the agent and a notice to the human. Part 1 runs `loupe --version` and prints a line, and part 2 prints a constant: neither downloads, installs or changes anything. Each has an off switch, and every workflow stays completable from `loupe --help` alone and from the skills on every host. The binary invokes, prompts and supervises no agent, and neither hook starts or prompts a model: both add text to a session the human started. |
| II. Nothing posts unread under a human's name | Pass | Nothing reaches GitHub. Part 2 makes no decision; it sends the agent toward per-finding decisions by the human. |
| III. Local files, no service | Pass | Neither hook reaches the network or writes a file. Part 1 gives the human the install command and runs none of it. |
| IV. Never touch the user's checkout | Pass | Neither hook runs Git. |
| V. Machine contract first | Pass | No command, result, refusal or run file changes. The hooks' output is Claude Code's hook protocol, not loupe's contract. |
| VI. Simplicity over ceremony | Pass | Two short scripts with no shared helper and no new dependency, in shell builtins apart from part 1's `loupe --version`. |
| VII. Verified means ran | Pass, with Unverified | Tests run both scripts, and the exact `hooks.json` commands, against stand-ins. Loading the hooks in a real Claude Code goes on the Unverified list. |

### Complexity Tracking

Both rows departed from Principle I as 4.0.0 stated it. The owner resolved both by amending the principle in 5.0.0, so neither departs from the constitution now. The rows keep the alternatives that were weighed.

| Departure | Why it is needed | Simpler alternative rejected because | Owner |
| :--- | :--- | :--- | :--- |
| Principle I: part 1, a Claude Code `SessionStart` hook, shows the human and the agent how to make loupe run where it does not | A machine with the plugin and no binary stops at the skills' first step with `command not found`, and nothing names the release that matches the plugin. Claude Code is the host this plugin declares hooks for | Installing from the hook, as this spec's first build did: it runs downloaded code with no human asking at that moment, which spec 055 refused for updates, and gives Claude Code users an install that the other hosts do not get. The skills' text alone: the agent meets the failure in the middle of a skill and may improvise an install by a route that checks nothing | Amended: constitution 5.0.0 (owner, 2026-12-05) |
| Principle I: part 2, a Claude Code `SessionStart` hook, adds an instruction to the session's context | An agent that holds many decisions writes them into chat, and a skill's description reaches it only when the host lists it, which Claude Code has been seen not to do | The skills' text alone: it reaches the agent only through the listing. A hook on AskUserQuestion: the agent does not use that tool for this case. A `Stop` hook that reads the reply: it would guess what is a question, and act after the human read the list | Amended: constitution 5.0.0 (owner, 2026-12-05) |
