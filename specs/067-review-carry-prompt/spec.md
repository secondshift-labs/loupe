# Feature Specification: Offer the carry in the review window

**Feature Branch**: `feat/review-carry-prompt`

**Created**: 2026-12-11

**Status**: Implemented

**Input**: The owner, 2026-12-10: "I wonder if 183 should be in the UI instead? like, when refused, ask the user if they want to override and post with the latest commit sha". #183 (`specs/065-carry-decisions`) added `loupe capture <url> --carry`. A human in `loupe review` whose publish refuses `head-moved` still has to leave the window and run that command.

## At a glance

- **Subject**: when publish from `loupe review` refuses because the captured commit left the pull request's history, the window offers to carry the draft to the new head, behind `y`.
- **Pick**: the carry returns to the draft. It never publishes. The human reads what came back pending and presses `p` again.
- **Same carry**: the window runs the capture code that `loupe capture --carry` runs, with its refusals and rules. Nothing about the carry changes.
- **Scope**: one offer box in the review window, `details.captured` and `details.head` on the `head-moved` refusal, and the review session moving to the new round.
- **Open**: none blocking. A `loupe wait` blocked on the old round is still not told about the new one, and an agent's reply sent while the carry runs can land on the old round alone. A carry from the shell has both gaps.

## Relationship to earlier specifications

- It builds on `specs/065-carry-decisions` and changes none of its rules. Rule 3's `review-open` refusal still holds: the window's probe looks past its own session for another review.
- It amends the `head-moved` row of `specs/001-loupe-v1/contracts/cli.md` with the two details, and the `loupe review` section with the offer.
- It amends `docs/tui-design.md`, a contract, with the offer box.

## Behavior rules

1. When publish from `loupe review` refuses `head-moved` for a captured commit that left the pull request's history, and the round was captured with a user token, review MUST show the offer instead of the refusal's notice. The refusal MUST carry `details.captured` and `details.head`, the captured and the live head, so the window does not parse its message. The refusal for a comparison GitHub refused with HTTP 403 MUST carry neither, since the captured commit may still be in the history and `contents: read` would let the round publish.
2. The offer is a box titled `Head moved`. It MUST name both heads by their first seven characters, say that this round cannot be published, and say what `y` does: carry the draft to the new head as the next round, keep each decision where the code under it is the same, bring back to decide an accepted finding whose code changed and any finding whose lines left the diff, and send nothing. `y` carries. `n` and `esc` close it, say that nothing changed, and leave the round as it was. No other key answers it. `ctrl+c` quits review, as it does on the list.
3. `y` MUST run the same capture as `loupe capture <url> --carry --allow-closed --repo <clone>`, with `<clone>` the clone the round was captured from, and `--allow-closed` since review publishes to a closed pull request too (spec 039), and MUST NOT carry by other code. Before it runs, review MUST record the hand-back that quitting would record. The carry refuses `review-open` while any session is open on the round, and a shared flock cannot be counted, so the window's probe MUST upgrade its own shared lock to exclusive in place, which fails while another review holds one, and take the shared lock back. Other probes then see the session open throughout, but for the instants the kernel swaps the lock. Review MUST hold its session on the new round's files before capture renames them into place, so the round is held from the moment it appears, and only then release the one on the old round. A `loupe handoff` then finds one of them held whenever it probes. Holding the old round longer would send a handoff of it to wait on a round that is never published. A review of the round in another terminal still refuses the carry. A failure after the fetch leaves private refs that the next capture of that round updates in place, so the window names no cleanup for them: a removal after a retry would delete the new round's refs. The carry MUST name the round on screen and the offered head, since the human agreed to those. It MUST refuse with `changed` when a newer round exists, whose draft a carry would copy instead, and with `head-moved` when the pull request's head is no longer the offered one. That refusal carries no details and its fix is to publish again, since the new head may hold the captured commit again, and publish decides whether to offer a carry.
4. While the carry runs, review MUST ignore every key but `ctrl+c`, which MUST cancel the carry's GitHub reads and its fetch, so a stalled network cannot trap the human. A carry stopped before it created its round leaves the round as it was. A round it already created stays, and review shows it as carried. A program that ends on a signal, the hangup of a closed terminal included, MUST cancel the carry, wait for it to end, and end with its error when it failed. Only a failure the cancel caused reads as canceled: a git the cancel killed, the last check before the round, or a GitHub read the cancel cut short. Any other refusal keeps its fix. The window's git runs in a session of its own, so a cancel kills its transport with it, and a passphrase or host-key prompt fails at once with git's error, which ends review, rather than stopping unseen in the background. Known limit: a carry waiting on a lock that another loupe command holds sees the cancel only when the wait ends, which takes at most the lock's one minute. Review MUST end with an error, not go on, when it cannot hold a session again after a carry.
5. After a carry, review MUST hold its session on the new round and show the new round's draft in the list, with the cursor on the first pending finding. A notice MUST name the new round by its reference, which a waiting agent needs, and its head, and count the findings to decide again, the moved findings and the assessments to recheck. It MUST also say that the pull request is closed when the old round was not captured closed, since a round captured closed gives no such warning at publish. The offer MUST NOT publish. The findings the carry could not place come back pending, and an attended publish refuses until every finding is decided, so none is sent before the human has seen it.
6. When the carry refuses, review MUST keep its session on the old round, show the refusal as the notice, and change nothing else. A `review-open` refusal MUST say to close the other review and press `p` again, since a capture from the shell would refuse the same way. Another fix that runs `loupe capture` MUST say to quit review first, since the open review would refuse it, and name the clone to run it in unless it names its own `--repo`. An error that is not a refusal ends review, as other such errors do.
7. When review ends, the hand-back it records and the `--json` result's `run` and `dir`, on success or error, MUST name the round it ended on. A check of the pull request that started on the old round MUST NOT tag the new one.
8. The offer is not made for a head that moved while the confirmation was open, which publish refuses with a different fix, for a comparison GitHub refused, for a round an installation token captured, whose fix is a plain capture, or from the standalone `loupe publish` confirmation, which has no draft to return to.

## Picks

| Question | Pick | Why |
| :--- | :--- | :--- |
| Publish straight after `y`, or return to the draft? | Return to the draft | A carry drops each acceptance whose code changed and turns a finding whose lines left the diff into a general one with no decision. Those are pending, so a publish would refuse for readiness anyway. A carry over a changed diff also clears the verdict and risk and flags assessments. The human has to see all of it before anything is sent. |
| Run the carry in process, or start `loupe capture` as a child? | In process, through the function `loupe capture` calls | One implementation and structured refusals. A child would need the executable's path and would parse the JSON result back. |
| Where does the review session go? | It moves with the carry | `loupe handoff` reads the session to tell the agent the human is still in review. It MUST point at the round the human is on. |

## How

- `internal/publish`: `leftHistory` sets `details.captured` and `details.head`. `CarryHead(target, err)` returns the live head when the error is that refusal and the round has a viewer.
- `internal/cli/capture.go`: the work of `runCapture` moves to `capturePR(ctx, deps, captureRequest)`, which the command and the review window both call. The command keeps its flag parsing and its output. The window's request adds `from` and `head`, the round and the head it offered, and capture checks both under its lock.
- `internal/run`: `(*Session).Alone` is the probe that keeps the session held. `OpenSession`, which `loupe handoff` runs, lists the rounds again after a scan that found none open, so a round that appeared during the scan is probed too.
- `internal/cli/review.go`: a `heldRound` holds the review's directory, ref and session. Its `carry` records the hand-back and calls `capturePR` with `carry`, the target's clone path and its own `probe` as the source round's session probe. Capture's `staged` hook, run by `run.CreateRunStaged` before the rename, holds the session on the new round's files, and the old one is released after.
- `internal/tui`: `Config.Carry` is that function. `publishFinished` opens the offer for the refusal `CarryHead` accepts. `y` starts the carry as a command, and its result loads the new round into the model.

### Constitution Check

| Principle | Result | How the design meets it |
| :--- | :--- | :--- |
| I. A tool for agents, not a tool that uses agents | Pass | The CLI path stays. The window only saves the human a trip to the shell. |
| II. Nothing posts unread under a human's name | Pass | The offer sends nothing. The carry's rules hold, and publish still needs the confirmation. |
| III. Local files, no service | Pass | The carry is the capture that exists. No new service. |
| IV. Never touch the user's checkout | Pass | Capture fetches into its private refs as today. |
| V. Machine contract first | Pass | The two details amend `contracts/cli.md`. No result shape and no schema changes. |
| VI. Simplicity over ceremony | Pass | One box and one callback. No new dependency. |
| VII. Verified means ran | Pass, with Unverified | Tests use `gitrepo` and `fakegh`. A live force-pushed pull request stays on the Unverified list from spec 065. |

### Complexity Tracking

None.

## Verification

- `internal/tui`: the offer opens for the refusal and names both heads. `n` and `esc` change nothing. `y` loads the carried round. A carry that moves a finding and one that drops a finding's lines show the counts, and the dropped finding is pending and blocks publish. A refused carry stays on the old round. No offer for a pipeline's round or without `Config.Carry`.
- `internal/cli`: `loupe review` on a rebased pull request publishes, is refused, carries with `y`, sends nothing, then publishes one review at the new head with its receipt in the new round, and ends there with the session there. A handoff of round 1 after the carry names the open review on round 2. The window's probe answers for other reviews only and keeps its own session held.
- `internal/cli`: a carry from the window refuses `head-moved` without details when the head moved again, and `changed` when a newer round exists.
- `internal/tui`: a carry refused for a head that moved again is a notice, not a second offer. A carry that failed after a signal is the command's error. A pull request check from the old round is dropped. At 60x12 the offer still says what `y` does.
- `internal/publish`: the rewritten-history refusal carries both details, and a refused comparison carries none.
