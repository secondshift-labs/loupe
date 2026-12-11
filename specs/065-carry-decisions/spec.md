# Feature Specification: Carry decisions across a rewritten head

**Feature Branch**: `feat/publish-after-rebase`

**Created**: 2026-12-10

**Status**: Implemented

**Input**: The owner, 2026-12-10. The owner reviews stacked pull requests whose authors rebase and force-push often. After such a push, `loupe publish` refuses a finished draft with `head-moved`: "the captured commit is no longer in the pull request's history; loupe capture <url>". That capture starts an empty round, so every decision is made again, although a rebase that replays the same commits onto a new base changes nothing the owner reviewed.

## At a glance

- **Subject**: `loupe capture <pr-url> --carry` starts the new round with the newest round's draft, decisions included, re-anchored to the new head.
- **Same-code test**: a finding keeps its decision when the diff hunk under it holds the same lines at the new head, in exactly one place. Its lines move by that hunk's offset.
- **Otherwise**: an accepted finding loses its acceptance and goes back to the human, and capture says which and why. A finding whose lines left the diff becomes a general finding with no decision.
- **Scope**: one capture flag, one capture result key, new fix text for `head-moved`, and one draft field, `recheck`, which takes the draft to schema 13. No other run file and no published format changes.
- **Open**: none blocking. The picks below are the owner's to overturn.

## Relationship to earlier specifications

- It amends the `loupe capture` section of `specs/001-loupe-v1/contracts/cli.md` with `--carry` and the `carried` result key, and the fix in the `head-moved` row of its error table.
- `specs/056-approve-moved-head` does not change. A head that only gained commits still publishes at the captured commit.
- It amends `docs/tui-design.md`, a contract, with the publish confirmation's top-border tags, which it had not described, and adds `recheck N` to them.
- `specs/067-review-carry-prompt` lets `loupe review` run this carry when publish refuses, and changes none of these rules.
- `draft.json` gains `recheck` and moves to schema 13 under `docs/versioning.md`: an added field, so no migration. `docs/comment-format.md` and every other run file keep their fields and schemas.

## Problem

When a pull request's head is rewritten, the captured commit leaves its history. loupe then has nothing to pin the review to, and refuses. The fix it names, `loupe capture <url>`, makes a new round with an empty draft. The old round's findings and decisions stay on disk but nothing reads them, so the agent reviews again and the human decides again.

Two facts shape the fix. First, capture holds the clone and computes both diffs with the same `git diff`, while publish reads only GitHub and runs in CI without a clone. So the code comparison belongs at capture. Second, nobody has observed whether GitHub accepts a review whose `commit_id` is a commit that left the pull request's history. A design that sends at the new head does not depend on it.

## Behavior

1. `loupe capture <pr-url> --carry` MUST capture the pull request as it does today, then fill the new round's draft from the source round, the pull request's newest round, instead of an empty draft.
2. `--carry` MUST refuse with `usage` on a local capture form, before anything is read.
3. `--carry` MUST refuse with `not-found` when the pull request has no earlier round, and when the source round holds a receipt, since its decisions are already on GitHub and `show --previous` lists them. It MUST refuse with `token` for an installation token, since a pipeline has no human decisions to carry, and with `viewer` when the source round was captured by a pipeline or by another GitHub account, since each acceptance is that account's own. It MUST refuse with `attempt` when the source round holds an unresolved attempt, and with `review-open` when a review session is open on it. Each refusal MUST come before any fetch, and the fix MUST name the command that resolves it. `token` comes first, right after the pull request is read and before `same-head`. `viewer` and the `not-found` for no earlier round follow `same-head`. Capture MUST then take the source round's run lock before the receipt, `attempt` and `review-open` checks and hold it until the new round exists, so no decision or publication lands in the source round in between. A review that opens on the source round during those seconds is not held off, and its decisions stay in that round: claiming the review session would make `loupe handoff` read the capture as an open review, and `loupe review` picks its round before it would wait.
4. A source round at the pull request's live head still refuses with `same-head`, as today.
5. The carried draft MUST hold the source draft's summary, verdict, lenses, risk, findings, decisions, notes, replies, assessments and `assessedAgainst`, with each finding's id, rev and history as stored. Its `version` MUST start at 0, with no `changedIn`. The source round's `handback.json` MUST be copied when it exists, and a damaged one MUST refuse with `record`.
6. For each finding with a location, capture MUST find the diff hunk that holds its last line on its side in the source round's diff. Hunks are alike when their lines and the section git prints after the hunk header match. When the old file holds that hunk's lines in exactly one hunk, and the new diff holds a hunk with the same lines, in the same order, of the same kinds and with the same final newline, in exactly one place in the same file, with the same rename source and the same modes, the finding is **moved**: its `line` and `startLine` shift by that hunk's offset on the finding's side, and its decision stays.
7. A located finding with no such hunk is **changed** when its location is still in the new diff, and keeps its location. Its hunk changed, so the code at that line number may not be the code it was about, and its anchor SHOULD be checked before it is accepted again. It is **gone** when its location is not in the new diff: it MUST become a general finding, its rev MUST go up by one, and any decision on it MUST be dropped, since lines outside the diff can be neither shown in `loupe review` nor published.
8. A general finding keeps its decision when the two diffs hold the same changes: the same files in the same order, with the same old and new names and modes, each with hunks of the same lines, positions aside. An entry with no hunk, such as a binary file or a mode change, counts as the same only when its index line's blob ids match exactly, since the diff shows none of its content. Otherwise the finding is **diff-changed**.
9. A changed or diff-changed finding with a current acceptance MUST lose that acceptance, so it is pending again. An exclusion on a changed or diff-changed finding MUST stay, since an excluded finding publishes nothing. A withdrawn finding stays withdrawn. A moved finding keeps its rev, since the code it points at is the same.
10. The result MUST carry `carried: {from, same, recheck, moved, redecide}`. `from` is the source round. `same` is whether the two diffs hold the same changes by rule 8; when it is false, the verdict and the risk with the human's risk reason MUST be cleared, since each judged a change that is no longer the whole of this one, and capture MUST say so. The assessments and `assessedAgainst` MUST stay, and every assessment's ref MUST be listed in the draft's `recheck` and in `carried.recheck`, since a rewrite can drop the fix an addressed one relied on. `loupe assess` MUST take a ref off `recheck` as it records that ref, and clear the list when it drops the assessments. `loupe show --json` MUST carry `recheck` while it is not empty, `loupe review` MUST open on a notice that names how many assessments need a recheck, beside any update notice, and the publish confirmation MUST name the refs, since they publish as they stand. A later carry MUST keep a ref no assessment has cleared, and report it in `carried.recheck` even when its diff is the same. The draft's schema goes to 13 for the field. When assessments are kept and capture could not read the previous round back, it MUST refuse with `previous-unreadable` before creating the round, and its fix MUST carry again. `moved` lists the ids of moved findings whose lines changed. `redecide` lists `{id, why}` for each finding that lost an acceptance, and for each included finding that is gone. `why` is `changed`, `gone` or `diff-changed`, and a gone or changed finding also carries `was`, the location it had in the source round: a gone finding's draft no longer holds one, and a changed finding's anchor may now point at other code. Capture's line for changed findings MUST say to check each anchor. Without `--json`, capture prints one line per list that is not empty. When the carried draft holds findings or a summary, `next` names the human's step, `loupe review`, where the human decides and publishes, since those came with the draft. When `recheck` is not empty, `next` first names the agent's `loupe show --previous` and `loupe assess` of those refs. A carried draft with neither keeps the agent's steps, since nothing was filed yet.
11. The new round MUST take the source round's `source` and `model` when `--source` or `--model` is not given at all, and an empty value given asks for none, since the carried findings came from that reviewer. Every refusal from a carry whose fix runs capture again MUST keep `--carry` in that command, except a `not-found`, `token` or `viewer` refusal. A `not-found`, `token` or pipeline `viewer` refusal fixes with a capture without it, and an account-mismatch `viewer` refusal names the account to sign in as before carrying again.
12. The `head-moved` refusal for a captured commit that left the history MUST name `loupe capture <url> --carry` as the fix, without `--source`, since capture takes the source from the round it copies. For a run captured with an installation token, the fix stays a plain capture.

## Picks

Each pick is the owner's to overturn. Known limit: a moved finding anchored to a Markdown heading keeps the heading's text as stored, so a section renamed outside its hunk shows the old name in `loupe review`.

| Question | Pick | Why |
| :--- | :--- | :--- |
| Carry by default, or behind a flag? | A flag, `--carry` | An agent that captures a new round to review again would get the old findings and file them twice. The human asks for the carry, and the refusal names it. |
| Send at the old commit, or at the new head? | The new head, through a new round | GitHub's answer to a `commit_id` outside the history is unobserved. A new round also gives the human the new code to read in `loupe review`. |
| What counts as the same code? | The hunk under the finding has the same lines, in one place | See the table below. |
| What happens to a changed finding's exclusion? | It stays | An exclusion posts nothing, so keeping it cannot put unread code under the human's name. |
| What happens to a general finding? | It keeps its decision only when the whole diff is the same | A general finding is about the change as a whole, so any change to the diff may change it. |
| Where does a gone finding go? | It becomes a general finding at a new rev, pending | Finding ids are append-only, so it cannot be dropped. `loupe review` cannot open a finding whose lines are not in the diff, and GitHub refuses the whole review for one. Withdrawing it would record loupe's act as the agent's. The agent can still move it back onto a line with `loupe edit`. |
| Does an exact rename or a mode change prove the same change without blob ids? | Yes | Git omits the ids when the pull request changes no content there. Content the base changed is not the pull request's change, as for a hunk that only moved. A stricter rule would send every general finding back on any pull request with a pure rename. |
| What happens to assessments when the diff changed? | They stay, flagged in `recheck` until `loupe assess` records them again | The owner's decision, 2026-12-11. Clearing them lost the agent's work, and keeping them unmarked could publish an addressed finding whose fix the rewrite dropped. `assessedAgainst` names the previous round, not a commit, and a mismatch there refuses as `previous-moved`, so the mark is a new field on the draft, not on each assessment, which receipts and attempts also embed. |
| Which round is the source? | The newest, and it MUST be unpublished | A published round's findings already reach the next round through `show --previous`. |

The same-code test, compared:

| Test | Trade-off | Verdict |
| :--- | :--- | :--- |
| The hunk under the finding, matched by its lines | Survives a moved base and changes elsewhere in the file. A change in the same hunk counts as changed, which is conservative. Needs only the two stored diffs | Chosen |
| The file's whole patch | Any base change that shifts the file's lines, or any change elsewhere in it, counts as changed | Rejected: too coarse for the stacked case |
| `git range-diff` | Matches commits, not findings, and needs both commit ranges in the clone | Rejected: heavier and answers a different question |
| The file's content at the finding's lines | Misses changes to the context the human read around the finding, and needs both blobs | Rejected |

## How

- `internal/diff`: `(*Diff).Shift(old *Diff, path, side string, line int) (offset int, ok bool)` finds the hunk in `old` that holds `line`, unique in its file, then the one alike hunk in `d` under the same rename source and modes. `(*Diff).SameChanges(old *Diff) bool` compares the two diffs positions aside. Hunks are alike when their lines, final newline and section match.
- `internal/draft`: `Carry(d *Draft, oldDiff, newDiff *diff.Diff) Carried` applies rules 5 to 10 to `d` in place, the draft capture just loaded from the source round, and returns the lists.
- `internal/cli/capture.go`: `--carry` checks rule 3 before the fetch in the order rule 3 gives, the last three under the capture lock and the source round's run lock, and holds that run lock until the new round exists, releasing it with the capture lock before anything prints. After the new diff parses, capture loads the source draft and diff, calls `draft.Carry`, refuses rule 10's `previous-unreadable` case, writes the carried draft in place of the empty one, and copies `handback.json` through the optional files. The result and the human output gain `carried`.
- `internal/gitx`: the captured diff pins `--submodule=short`, `--ignore-submodules=none` and `--full-index`, so user config cannot hide a gitlink change or vary blob id length.
- `internal/publish`: `leftHistory` names `carryCommand(target)`: `loupe capture <url> --carry` without `--source`, or `RecaptureCommand(target)` for a run an installation token captured.

### Constitution Check

| Principle | Result | How the design meets it |
| :--- | :--- | :--- |
| I. A tool for agents, not a tool that uses agents | Pass | A flag and a refusal, reachable from `--help`. No host-only path. |
| II. Nothing posts unread under a human's name | Pass | An acceptance carries only where the code under the finding is the same. Any other acceptance is dropped, and the human decides again at the new code. The confirmation and its one request do not change. |
| III. Local files, no service | Pass | The carry reads two local runs. No network call is added. |
| IV. Never touch the user's checkout | Pass | Capture fetches into its private refs as today. The carry reads only run files. |
| V. Machine contract first | Pass | `--carry`, `carried` and the refusals are amendments to `contracts/cli.md`. The draft's added `recheck` field bumps its schema to 13, and `schema_test.go` pins the new field set. |
| VI. Simplicity over ceremony | Pass | Two diff helpers and one draft function. No new dependency. |
| VII. Verified means ran | Pass, with Unverified | Tests use `gitrepo` and `fakegh`. A live force-pushed pull request goes on the Unverified list. |

### Complexity Tracking

None. The change departs from no principle, research note or contract.

## Verification

- `internal/diff`: `Shift` for a hunk moved by a base change on each side, for a changed hunk, for a hunk that appears twice, and for a file missing from the new diff. `SameChanges` for an equal, shifted and changed diff.
- `internal/draft`: `Carry` keeps and moves an accepted finding, drops a changed one's acceptance, keeps an exclusion, turns a gone finding general, and treats general findings by rule 8.
- `internal/cli`: `capture --carry` after a rebase onto a moved base carries every decision; after an amend, lists the changed finding; refuses each case of rule 3; and `--carry` on a local form refuses with `usage`.
- `internal/publish`: the rewritten-history refusal names `--carry` for an attended run and a plain capture for a pipeline's.
- Unverified: a live force-pushed pull request carried and published, on the Unverified list in `specs/001-loupe-v1/validation.md`.
