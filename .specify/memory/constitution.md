# loupe Constitution

loupe gives any shell-capable agent a standard way to file review findings into a local draft, and gives the human a terminal interface to decide each finding. A run ends in one of two ways. For a pull request, loupe creates or edits exactly one GitHub review per publication: confirmed by the human, or sent by a GitHub App and marked unattended. For local work, loupe returns the human's decisions to the agent that will apply them, and contacts no service. These principles govern every specification, plan and task in this repository.

## Core Principles

### I. A tool for agents, not a tool that uses agents

loupe MUST NOT invoke, prompt, supervise, sandbox or authenticate a reviewer. Any agent with a shell is a first-class user, and every workflow MUST be completable from `loupe --help` alone. Host integrations (the plugin for Claude Code, Codex and Pi) MAY package instructions and commands, but MUST NOT add code paths that only one host can reach. A host integration MAY also add instructions to an agent's context, or a notice to the human's screen, through a mechanism that only one host offers, such as a hook, when every workflow stays completable without it and the person can turn it off. Such a mechanism MUST NOT download, install or change anything. Installing or updating loupe's own plugin through a host's plugin command is not invoking a reviewer. It MUST NOT prompt a model or start an agent session, and it MUST treat every host alike.

### II. Nothing posts unread under a human's name

Every finding that reaches GitHub under a human's identity MUST have been individually accepted by that human, the review body's opening prose MUST have been written by that human at the confirmation, and the review as a whole MUST have been confirmed by the human in one interactive command that sends exactly one GitHub request. No command MAY set that prose, because a command that writes the human's words is a command an agent can call. That one request MAY replace the body of a review loupe published earlier under the same identity instead of creating a review. The confirmation MUST then show the whole replacement body, earlier rounds included, because it overwrites text already published under that identity. That command MUST refuse without an interactive terminal. An unattended publication MAY skip the terminal and the per-finding decisions only when it authenticates with a GitHub App installation token. It MUST post as that App, MUST send a COMMENT review, MUST mark the review as unattended, MUST edit only a review a GitHub App published, and MAY take its opening prose from the draft's summary, so a review no one read never approves or blocks a merge and never reads as a person's. Agents working in a human's session are forbidden from publishing by contract. Per-finding sign-off is the product, not a safety rail: designs that let a human approve a batch without seeing each item are out of scope.

### III. Local files, no service

Run state is plain files on disk, one directory per run. There MUST be no daemon, no database and no network access beyond Git, the GitHub API, the downloads of loupe's own releases and the services that check those releases' provenance. A release download MUST be verified against that release's checksums before it is used. An update that loupe starts without a person asking MUST run as one process that ends, and MUST pass every check that `loupe update` makes. loupe MUST NOT delete a run directory or publication evidence automatically.

### IV. Never touch the user's checkout

Capture MAY write Git objects and loupe-owned private refs into the user's clone. It MUST NOT change working files, the index, the current branch or any other ref, and it MUST NOT create a checkout of its own.

### V. Machine contract first

Every agent-facing command MUST answer `--help` without run state, MUST accept structured input from a file or stdin, and with `--json` MUST emit exactly one versioned result object on stdout. Every refusal MUST name its reason and the corrective command. Stdout is machine output; diagnostics go to stderr. Run files and the findings record MUST follow the versioning rule in `docs/versioning.md`.

### VI. Simplicity over ceremony

Prefer a version number to a hash, a refusal to a recovery path, and the standard library to a dependency. Every runtime dependency MUST carry a one-line reason in the plan. Comments explain why, never what. New abstractions MUST be justified by a second concrete use, not a possible one.

### VII. Verified means ran

A completion claim MUST rest on a check that ran after the last edit, with its output shown. Tests MUST use a fake GitHub, local Git repositories and injected terminal input. Tests MUST NOT use a real pseudo-terminal, a real reviewer or real publication.

## Boundaries

- The browser feedback surface, MCP server mode and a `gh` extension alias are deferred, not rejected. Designs MUST NOT preclude them, and MUST NOT build toward them speculatively.
- The published comment format in `docs/comment-format.md` is a contract shared with humans reading GitHub. Changes to it require a spec amendment.
- Observed GitHub behavior recorded in `docs/github-facts.md` MUST be treated as evidence, not as a guarantee about future behavior.

## Development Workflow

- Each task follows failing test → implementation → passing check. The repository check is `mise run check`, which runs `go vet ./...`, `golangci-lint run`, `actionlint`, `scripts/check-tests.sh` and `go test ./...`; every one of them MUST pass before a commit.
- Commits MUST use Conventional Commits: `type(scope): subject`, imperative lowercase subject of at most 72 characters, no trailing period, blank line before a body. One logical change per commit.
- No push, release, GitHub review or PR MAY be created without an explicit request from the user.
- Live runs against GitHub MUST target a pull request the user names, on a repository the user controls.
- Documentation uses American spelling, RFC 2119 keywords for normative statements, one line per paragraph, and a final newline.

## Governance

This constitution supersedes every other practice in the repository. An amendment MUST state what changed and why, bump the version below (MAJOR for a removed or redefined principle, MINOR for a new principle or section, PATCH for wording), and update the specification and plan when a principle they rely on changes. Plans MUST include a Constitution Check and justify each violation in Complexity Tracking.

**Version**: 6.0.0 | **Ratified**: 2026-09-13 | **Last Amended**: 2026-12-06

**6.0.0** (2026-12-06): Principle III allows the services that check the provenance of loupe's releases, and states that an update loupe starts without a person asking runs as one process that ends and passes every check that `loupe update` makes. This is MAJOR because it widens what Principle III permits, as 4.0.0 did (owner, 2026-12-06). `specs/062-auto-update` makes loupe update itself in the background, and checks a release's build attestation with `gh attestation verify`, which fetches its trust roots from services beyond the GitHub API. Before this, an update ran only when a person ran `loupe update`, the answer that spec 055 gave. 5.0.0's rule that a host-only mechanism MUST NOT download or install stands. The reason it gave, spec 055's, no longer holds, but an install from a hook would reach one host's users alone and skip these checks.

**5.0.0** (2026-12-05): Principle I allows a host integration to add instructions to an agent's context, or a notice to the human's screen, through a mechanism that only one host offers, such as a hook, when every workflow stays completable without it and the person can turn it off. Such a mechanism MUST NOT download, install or change anything. This is MAJOR because it widens what Principle I permits, as 4.0.0 widened Principle III (owner, 2026-12-05). `specs/061-plugin-hooks` adds two `SessionStart` hooks to the Claude Code plugin: one tells the human and the agent how to make loupe run where it does not, and one tells the agent to hand three or more decisions for the human to `human-decide` instead of listing them in chat. Before this, Principle I forbade every code path that only one host can reach, so a skill was the only way to reach an agent, and an agent reaches for a skill through its description, which Claude Code has been seen to leave out of its listing. Text added to a session that the human started prompts no reviewer: like a skill's description, it starts no model and no session. An install from a hook stays out, because it would run downloaded code that no human asked for at that moment, the reason spec 055 gave against silent updates.

**4.0.0** (2026-11-06): Principle III allows the downloads of loupe's own releases, verified against their checksums. Principle I states that managing loupe's own plugin through a host's plugin command is not invoking a reviewer. This is MAJOR because it widens what Principle III permits, as 3.0.0 widened Principle II (owner, 2026-11-06). `specs/055-update-flow` makes the install script set up each agent's plugin at the binary's tag, and adds `loupe update`, which downloads and runs that script from the latest release. Before this, the plugin tracked `main` while the binary tracked a release. A person then had to remember the plugin, and a skill could name a flag that the binary lacked.

**3.2.0** (2026-11-03): The preamble names a second ending for a run. loupe returns the human's decisions on local work to the agent that will apply them, and contacts no service. This is MINOR because it widens the scope that the principles govern, and it removes or redefines no principle (owner, 2026-11-03, decision D1 of spec 049). The preamble said loupe files pull-request findings and ends each run in one GitHub review, and `specs/049-apply-mode` adds apply mode for local plans, specs and code. Principle II still covers everything that reaches GitHub, and an apply run reaches nothing there.

**3.1.0** (2026-09-26): Principle V gains a compatibility rule: run files and the findings record MUST follow the versioning rule in `docs/versioning.md`. This is MINOR because it adds a normative rule, which is more than wording, and it removes or redefines nothing (owner, 2026-09-26). Three fields reached the attempt and the receipt with no schema bump, and a file from a newer loupe read as damage with a fix that sent the human to inspect it rather than to upgrade. The rule now lives in one page, and a test pins each record's fields to its schema.

**3.0.0** (2026-09-24): A publication MAY edit one review's body instead of creating a review. This is MAJOR because it redefines what Principle II's one request may do (owner, 2026-09-25). The preamble and Principle II said a publication posts exactly one review, and sticky mode edits the review an earlier round posted so a pull request's timeline holds one loupe review instead of one per round (specs/025-sticky-review). The one-request rule, the COMMENT-only rule for an unattended review and the unattended marking are unchanged. An edit MUST show the human the whole replacement body, because it overwrites words already published under their name.

**2.0.2** (2026-09-18): Principle II now covers the review body's opening prose and not only its findings. The title always claimed it; the text left the one paragraph a reader sees first to an agent, which the human then published verbatim under their own name (specs/013-human-message).
