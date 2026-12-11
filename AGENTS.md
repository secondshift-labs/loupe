# loupe

loupe collects a review agent's findings into a local draft so a human decides each one and publishes a single GitHub review, or, on a local run, returns the decisions to the agent that applies them. `README.md` is the human entry. `CONTRIBUTING.md` covers setup, how changes are made, tests, commits and pull requests, and applies to agents as much as to people. This file adds only what an agent working in the repository needs beyond that.

## Layout

| Path | What it is |
| :--- | :--- |
| `cmd/loupe` | The binary's `main` |
| `cmd/loupe-demo` | An unreleased `main` that runs loupe on seeded runs against the fake GitHub |
| `internal/cli` | Maps loupe's commands onto cobra and turns domain results and refusals into the output contract |
| `internal/diff` | The parsed `pr.diff` that both location validation and the review interface read |
| `internal/draft` | The review draft: findings, human decisions, send-back notes and replies |
| `internal/findingid` | Orders ids like `f-001` so that `f-999` sorts before `f-1000` |
| `internal/gitenv` | Filters the environment handed to git, shared by gitx and the test repositories |
| `internal/github` | loupe's narrow view of the GitHub REST API, behind an interface so tests can fake it |
| `internal/gitx` | Runs the few git commands loupe needs against the user's clone |
| `internal/integration` | Runs loupe's commands end to end against a local Git remote and a fake GitHub |
| `internal/markdown` | Checks authored Markdown against the allowlist in `docs/comment-format.md` |
| `internal/pane` | Opens review for the human in a new Herdr, tmux, Orca, iTerm2 or Ghostty pane; the only package that runs any of them |
| `internal/publish` | The publication state machine: gates, envelope, confirmation, one review request, receipt |
| `internal/refusal` | A leaf so every domain package can return refusals without importing `internal/cli` |
| `internal/render` | Composes what loupe shows and sends |
| `internal/run` | The on-disk layout of review runs: paths, references, atomic writes and locking |
| `internal/selfupdate` | Installs a release for `loupe update`: the download, the checksum, signer and attestation checks, the swap that keeps `loupe.previous`, and the way back. Also the daily lookup after a command and the background update it starts (specs/062-auto-update) |
| `internal/stats` | Rolls the human gate up across runs for `loupe stats`, counting each finding as the `loupe-meta` marker does |
| `internal/style` | The one place terminal appearance is decided: colors, glyphs and layout helpers |
| `internal/tui` | The human review interface: a full-screen Bubble Tea program |
| `internal/updatecheck` | Decides whether a newer release exists, from the cache file that the daily lookup after a command fills and that `capture` and `review` read |
| `internal/testutil` | `gitrepo`, a local stand-in for a GitHub repository, `fakegh`, an in-memory GitHub REST server, and `screen`, which types keys into the review program through a pipe and waits for what it draws. Also `gitfail`, a git on PATH that fails a chosen call, `golden`, the one `-update` flag and golden check, `refusaltest`, `sgrtest` and `herdrstub` |
| `plugin/` | The agent plugin: the `human-review` workflow skill for pull requests, the `human-decide` workflow skill for local runs, and the Claude Code and Codex manifests. `hooks/` holds `SessionStart` hooks for Claude Code, which the Codex manifest does not name (specs/061-plugin-hooks): `suggest-install.sh` tells the human and the agent how to make loupe run where it does not, and `suggest-human-decide.sh` tells the agent to hand three or more decisions for the human to `human-decide`. It ships no review skill and no command |
| `.claude-plugin/marketplace.json` | The marketplace entry that lets `claude plugin marketplace add secondshift-labs/loupe` find the plugin |
| `.agents/plugins/marketplace.json` | The same for `codex plugin marketplace add secondshift-labs/loupe` |
| `ci/` | The composite actions that a caller's review job runs around its agent: `capture` installs loupe, captures the pull request, lays out `review/` and decides a skip, and `save` uploads the run for `publish.yml` |
| `package.json` | Makes the repository a Pi package whose skills are `plugin/skills`; it holds no JavaScript |
| `install.sh` | The script behind `curl ... \| sh`, which installs a released binary. `loupe update` runs the copy inside the release archive, with `LOUPE_PLUGINS_ONLY` and `LOUPE_ARCHIVE`, to set up the plugins alone. `pages.yml` publishes it, and `TestInstallScript*` runs it against a fake `curl`. `ci/capture` runs it too |
| `action.yml` | The composite action that installs a released loupe in a GitHub Actions job. release-please stamps its `version` default at each release, and `TestInstallAction` pins it to the manifest. `publish.yml` runs it as a local action |
| `specs/NNN-topic/` | One directory per feature. Only `spec.md` is required; `plan.md`, `tasks.md` and other files are optional and depend on the tool that wrote the spec (`CONTRIBUTING.md`). `001-loupe-v1` also holds `contracts/cli.md` and `validation.md` |
| `docs/` | `comment-format.md` (the published review format, a contract), `tui-design.md` (how the review window draws a finding and its header, a contract) and `github-facts.md` (observed GitHub behavior). `tapes/` drives the README's terminal images in `assets/`, and `scripts/review-screenshot.sh` its picture of a published review; neither is read by the binary |
| `testdata/` | Diff fixtures and goldens |
| `assets/review/v1/` | The severity pill and risk gauge SVGs every published review hotlinks from `main`. A file here MUST NOT change once on `main`; a redesign adds `v2`. A test pins their hashes |
| `scripts/` | `check-tests.sh`, the test-hygiene grep that `mise run check` runs, and `review-screenshot.sh`, which `mise run review-screenshot` runs |
| `.github/workflows/` | `ci.yml` runs `mise run check` with a coverage profile, which a separate job uploads to Codecov by OIDC, and on pull requests runs `action.yml` and `install.sh` on each target; `release.yml` runs release-please, then goreleaser, then an `attest` job that writes each archive's build provenance, and `action.yml` and `install.sh` on each target against the new release, and, while a release pull request is open, an unpublished snapshot of `main` at that pull request's version; `prerelease.yml`, dispatched by an admin of the repository, builds an `X.Y.Z-rc.N` pre-release of a branch, publishes it with `gh` from a job that runs none of the branch's code, and installs it on each target; `pages.yml` publishes `install.sh` to GitHub Pages when it changes on `main`; `publish.yml`, the reusable workflow that restores a run the caller's review job saved, checks it names the pull request and source, and publishes it unattended; `vulncheck.yml` runs `mise run vulncheck` on each change and weekly |
| `.github/workflows/review.yml` | The caller for `secondshift-labs/ai-review-workflows`, the reference Claude reviewer built on `ci/` and `publish.yml`, which captures a pull request, runs an agent over the captured head and diff, and publishes unattended. This file holds only what is loupe's own: the triggers, the `REVIEW_ENABLED` kill switch, the permissions the called jobs are capped by, the model, and `sticky`, which edits one review per pull request in place. A round runs unasked when a pull request is opened ready or marked ready for review, and by the `ai-review` label for every round after that |
| `codecov.yml` | What Codecov leaves out of the totals: the test helpers and the demo binary |
| `.github/review-instructions.md` | loupe's half of that workflow's prompt: what the linters already cover, the constitution, the contracts `contracts/cli.md`, `comment-format.md` and `tui-design.md` pin, and how to read the goldens. Read from the default branch, never from the pull request |
| `.specify/memory/constitution.md` | The seven principles. Read first |
| `.specify/`, `.claude/skills/speckit-*` | spec-kit's templates, scripts and skills: one optional way to write a spec, not a required flow |

## Rules

- The constitution outranks every other document. Research and contracts outrank your preferences; departing from them requires a line in the plan's Complexity Tracking. Adopt `contracts/cli.md`, do not redesign it.
- Never push, release, open a pull request, create a GitHub review or run against a live pull request unless the human you are working for asks, naming the pull request.
- `origin` is `github.com/secondshift-labs/loupe`; `main` is its default branch. Releases are cut from `main` by release-please and goreleaser, and pre-releases of a branch by `prerelease.yml`, which only an admin of the repository dispatches. An agent MUST NOT tag, create a release or edit the release manifest by hand.

## Contracts that tests pin

- The `--json` result envelopes, refusal codes and exit codes (0 success, 1 refusal, 2 usage).
- The `error: <message>` and `fix: <fix>` stderr shape under `NO_COLOR`.
- The published review format in `docs/comment-format.md`.
- Goldens under `testdata/golden/cli`. Regenerate deliberately with `go test ./internal/cli/ -update` and read the diff.

## Commands

`CONTRIBUTING.md` has setup, `mise run check` and the test rules. For an agent, also:

- `mise run build` writes `dist/loupe`. Inside the repository mise puts `dist/` first on PATH, so `loupe` is that build, not the installed release.
- `mise run claude` builds, then starts Claude Code with the plugin loaded from `plugin/`; `mise run pi` does the same for Pi.
- `mise run link` symlinks this worktree's build over the human's installed `loupe` and installs the Claude Code plugin from this worktree. `mise run unlink` restores the latest release and the plugin from GitHub. Both change the human's global install, so an agent MUST NOT run either unless asked.
- `mise run demo [-- <loupe args>]` runs the working tree against seeded runs and the in-memory fake GitHub (`cmd/loupe-demo`); use it for by-eye checks instead of seeding a `LOUPE_HOME` by hand. Driving it needs a terminal, so an agent captures it through tmux. `LOUPE_DEMO_HOME=<dir>` keeps the seeded root between commands, which `loupe-demo handoff` needs, since its pane reuses the root. `LOUPE_DEMO_PR_STATE=merged` or `closed` makes every seeded pull request report that state, for the review header's tag and the confirmation.
- `mise run screenshots` redraws the README's terminal images in `docs/assets/` by replaying the tapes in `docs/tapes/` against the demo. vhs records headless, so unlike `mise run demo` this needs no terminal, but it does need `ttyd` and `ffmpeg` from the platform's package manager. A gif's frame timing varies run to run, so each gif re-renders to a different file whether or not anything changed. Regenerate deliberately and read the diff, as with the goldens; nothing checks that they are current.
- `mise run review-screenshot` redraws `docs/assets/review.png` and `review-dark.png`, the README's picture of a published review, from GitHub's own render. It composes the demo's review with `loupe-demo body`, posts it as a COMMENT review on `eriksaulnier/loupe-sandbox#1`, and captures it with a pinned Playwright package installed into a temporary directory; its Chromium goes into Playwright's shared browser cache and stays there, and a bare Linux host may need `playwright install --with-deps`. It needs `gh` auth, the network, `go`, `node`, `pnpm`, `jq`, `perl`, and the current commit pushed, since the pills load from it. `LOUPE_SCREENSHOT_REVIEW=<id>` recaptures a review already posted. `LOUPE_SCREENSHOT_STICKY=1` posts the three-round sticky body from `loupe-demo body --sticky` instead and writes the CI page's `docs/assets/review-sticky.png` and `review-sticky-dark.png`. Every run that posts leaves one review on that pull request, which cannot be deleted. It creates a GitHub review, so an agent MUST NOT run it unless the human asks. Rerun it whenever a change alters the published format, and read the images.
- `scripts/check-tests.sh` greps tracked test files for pseudo-terminals, network hosts and `CreateReview` calls outside `internal/publish`.

## Unverified by design

The checks only a maintainer can run are the Unverified list in `specs/001-loupe-v1/validation.md`. Report them as unverified; do not restate them.
