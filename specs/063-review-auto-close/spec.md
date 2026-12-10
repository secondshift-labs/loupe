# Feature Specification: Review closes on its own after publish

**Feature Branch**: `063-review-auto-close`

**Created**: 2026-12-10

**Status**: Implemented

**Input**: The owner, 2026-12-10. After a publish, `loupe review` waits on its published screen until a key is pressed. `loupe handoff` types `loupe review <run> && exit` into a new pane, so that pane stays open until somebody comes back to it, and such panes pile up in review worktrees.

## At a glance

- **Subject**: the published screen of `loupe review` quits on its own after a countdown, so the `&& exit` that `loupe handoff` types closes the pane.
- **Default**: 15 seconds. `LOUPE_CLOSE_SECONDS` sets it. `0` or `off` keeps the wait for a key.
- **Scope**: only the screen after a successful publish. No other view, command, refusal code or published format changes. The one contract change is a new row in the Environment table of `specs/001-loupe-v1/contracts/cli.md`.

## Problem

The published screen ends the program on `o`, after the browser opens, or on any other key. Nothing else ends it. A pane that `loupe handoff` opened runs `review` and then `exit`, so the pane outlives the review until a key reaches it. A human who published and moved to another pane leaves it behind.

## Behavior

1. After a review is sent, the published screen MUST show a countdown in its footer, before its keys: `closing in 15s  │  o open in browser  │  any other key quits`.
2. The countdown MUST fall by one each second. At zero, review MUST quit as it does on a key, with exit status 0, and print the published line as it does today.
3. `o` MUST work as before. Pressing it MUST stop the countdown, since the human is present, so a failed open keeps its warning on screen until the next key.
4. Any other key MUST still quit at once.
5. `LOUPE_CLOSE_SECONDS` MUST accept `off` (any case) or an integer from 0 to 3600. Unset or empty means 15, as an empty `LOUPE_LOCK_TIMEOUT_MS` means its default. `0` and `off` MUST keep today's wait for a key, with no countdown shown. Any other value MUST refuse with `usage` (exit 2), after the terminal checks and before the run is resolved.
6. Without an interactive terminal, review MUST refuse with `tty` as before, whatever `LOUPE_CLOSE_SECONDS` holds.

## How

- `internal/tui`: `Config.CloseAfter` holds the duration. When a publish succeeds, the model arms a one-second `tea.Tick` and counts whole seconds down on the published screen. At zero it returns `tea.Quit`. `o` sets the count to zero, which also makes a tick already in flight do nothing. The footer adds the countdown as its own key group.
- `internal/cli`: `review` reads `LOUPE_CLOSE_SECONDS` the way `LOUPE_LOCK_TIMEOUT_MS` is read: an integer in range or a `usage` refusal with the valid range as the fix. The value goes to the model through `Config.CloseAfter`.
- An environment variable follows how loupe already configures run-time behavior. loupe has no config file, and `review` takes no tuning flags.
- `loupe handoff` does not forward the variable. The pane's shell loads the user's profile, which is where the human sets it, as with `LOUPE_ICONS` and `NO_COLOR`. Forwarding the agent's value would let the agent's environment override the human's choice for the human's own pane.

### Constitution Check

| Principle | Result | How the design meets it |
| :--- | :--- | :--- |
| I. A tool for agents, not a tool that uses agents | Pass | No model or session starts. |
| II. Nothing posts unread under a human's name | Pass | The countdown starts only after the review is sent. It confirms nothing and sends nothing. |
| III. Local files, no service | Pass | No file, network call or process is added. |
| IV. Never touch the user's checkout | Pass | Nothing reads or writes the checkout. |
| V. Machine contract first | Pass | The variable and its `usage` refusal are a new row in `contracts/cli.md`. No result envelope, refusal code or exit code changes. |
| VI. Simplicity over ceremony | Pass | One config field, one tick message and one parse function. No new dependency. |
| VII. Verified means ran | Pass, with Unverified | Tests drive the countdown and the parse. A live pane closing goes on the Unverified list. |

### Complexity Tracking

None. The change departs from no principle, research note or contract.

## Verification

- `internal/tui/published_test.go`: the countdown falls each tick and quits at zero; a zero `CloseAfter` shows no countdown and starts no tick; `o` stops the countdown; end to end through `teatest`, a publish with a shortened tick ends the program with no key.
- `internal/cli/review_test.go`: the variable's default, `0`, `off` and in-range values, and the `usage` refusal for values out of range or not integers, with the data root untouched.
- A live pane closing under `loupe handoff` is on the Unverified list in `specs/001-loupe-v1/validation.md`.
