# Feature Specification: Edit the risk verdict in loupe review

**Feature Branch**: `feat/178-risk-editor`

**Created**: 2026-12-10

**Status**: Draft

**Input**: Issue #178, "Draft spec: edit the risk verdict in loupe review". A reviewer agent can attach a risk verdict to a draft: a tier (`high`, `not-high` or `unknown`) and up to 10 reasons. `loupe review` shows it, and the published review shows the tier as a gauge in its top line. The human publishes that verdict under their own name, but the review screen gives them no way to change it. `loupe summary --by human` can, and nobody reviewing in the TUI drops to a JSON call to correct a tier, so an agent's wrong tier gets published as is.

## At a glance

- **Subject**: a risk editor on the overview of `loupe review`. `r` opens it. The human picks a tier or clears the risk, and writes one reason of their own, which a changed tier MUST have.
- **Shape**: the human's reason goes first among the risk's reasons, and the draft records which reason is the human's in a new top-level `humanRiskReason` field, draft schema 11. The review window and `loupe show` mark that reason. The published review does not.
- **Contracts**: the `loupe show --json` contract, `docs/comment-format.md` and the goldens under `testdata/golden/cli` do not change. The 2026-12-11 amendment adds `riskKept` to the `loupe summary` result, because an agent call now keeps the risk the human set.
- **Size**: one draft field, one editor in `internal/tui`, one mark in `loupe show`. No new command, flag, refusal code or dependency.
- **Open**: nothing blocks. Each of the issue's four open questions has a pick below, with the options it rejected, so the owner can overturn it.

## Relationship to earlier specifications

- It adds the overview's risk editor to the review window. `specs/060-review-metadata` FR-025 drew the context read-only. This spec keeps that drawing and adds a mark on the human's reason.
- It adds `humanRiskReason` to the draft, which bumps the draft `schema` from 10 to 11 under `docs/versioning.md`. The bump only adds a field, so no reader migrates.
- `loupe summary` keeps its input. An agent call keeps a risk that holds the human's reason, and its result gains `riskKept` (the 2026-12-11 amendment below). That narrows `specs/060-review-metadata` FR-016, under which every agent call set the risk. A `--by human` call keeps the human's mark only while its text stays among the reasons (FR-007).
- `loupe show --json` does not change. The mark stays out of it, so an agent that sends back the risk from `show` sends back exactly what `summary` accepts today.
- The published review does not change (open question 1). The digest does not change, because the mark does not publish.
- It amends `docs/tui-design.md` with the editor, and the summary pane in `specs/038-review-visual-design/contracts/layout.md` with the mark.
- Constitution 6.0.0 is unchanged.

## Clarifications

### The issue's open questions

- Q1: Should the published review say that the human changed the tier, or show only the final tier? → **A: Only the final tier.** An attended review is the human's as a whole, and its visible text marks no other human change: a rewritten finding or a changed label publishes without a mark. Rejected: "risk: not-high (set by the reviewer; the agent said high)", because it publishes the agent's overruled tier under the human's name, and changes `docs/comment-format.md`, the goldens and the gauge's alt text. Rejected: a bare "set by the reviewer" mark, because the reader cannot act on who set the tier, and the format would still change. Rejected for now: a hidden `loupe-meta` key, as `regraded=` counts a human's label changes. Nothing reads it yet, and a later spec MAY add it without a bump.
- Q2: Which key opens the editor? → **A: `r`, on the overview only.** It names the risk, and no key on the overview uses it in either mode. Rejected: `e`, because the finding detail uses it to edit a finding's label, and on the list it would read as editing the selected finding. Rejected: `v`, because loupe already calls the agent's recommended action its verdict (`specs/059-recommended-verdict`). Rejected: `R` or another capital, because review folds a capital letter to its lowercase key (`specs/054-forgiving-keys`). The finding detail keeps `r` for resolving a note. The help groups keys by screen, so the two do not meet.
- Q3: May the human delete or edit an agent's reason, or only add one of their own? → **A: Only add one of their own, which they MAY later change or empty. A save that changes the tier MUST carry it** (owner, 2026-12-10): the agent's reasons explain the agent's tier, so after a change they no longer match the gauge, and the human's reason, which goes first, explains the new one. Clearing the risk needs no reason, and neither does keeping the tier. It keeps the editor to one line of text, and it keeps each reason in one author's words, so the mark can say whose words they are. A human who rejects the agent's reasons clears the risk, then sets their own tier and reason. `loupe summary --by human` still replaces the whole risk. Rejected: deleting an agent's reason, because it needs a cursor over the list, a second mode in the editor. Rejected: editing an agent's reason, because the edited line would hold the words of two authors under one mark.
- Q4: Which principles does this touch? → **A: II, V, VI and VII.** The Constitution Check in How has the detail. II gains, because the human can now correct the tier and reasons that publish under their name, where they read them. V holds, because no command's contract changes, and the draft follows the versioning rule. Rejected: touching I. The editor is in the review window, which every host runs alike.

### Settled in this specification

- Q: Does the editor refuse when the agent wrote in between, as `--expect-version` does? → A: It refuses when the risk or the human's mark changed since the human opened the editor, and says so. It does not refuse when the agent changed something else. This departs from the issue's wording, which named `--expect-version`. Every other write in review is scoped the same way: a decision refuses only when its own finding changed (`decide`). gadfly sends the risk back unchanged on each later `summary`, which moves the draft's version but not the risk, and a whole-draft check would refuse the human for nothing. Rejected: the whole-draft version, for that reason.
- Q: Where is the mark stored? → A: In a top-level draft field, `humanRiskReason`, that holds the human's reason text. The text also stays in `risk.reasons`, so `loupe show --json` and an agent's echo carry it as a plain reason. Rejected: a field inside `risk`, because `loupe show --json` would print it, gadfly would send it back, and `summary` would then accept a mark from an agent. No command MAY set the mark, since a command that claims the human's words is a command an agent can call (Principle II).
- Q: Why does the human's reason go first? → A: It explains the tier the human set, which may differ from the agent's, and the human publishes the review. Rejected: last, where it would read as an afterthought to the agent's case.
- Q: What if the risk already holds 10 reasons? → A: The editor refuses to add the human's. It says to leave it empty or to drop one with `loupe summary --run <ref> --by human --from -`, with the run under review named, and on a new tier, which needs the human's reason, only to drop one. Rejected: allowing 11, because an agent that sends the risk back would then be refused by `summary`'s limit of 10.
- Q: What if the human types a reason the agent already gave? → A: It is not added twice. That reason becomes the human's and moves first.
- Q: Does a local run get the editor? → A: Yes. The summary pane shows the risk on both kinds of run, and the overview's key handling is shared. A local run returns the draft to the agent, which reads the human's tier there.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - The human corrects the tier (Priority: P1)

The agent's risk is `high`, with two reasons. The human reads the change and disagrees. On the overview they press `r`, move the tier to `not-high`, press `tab`, write why, and press `enter`. The summary pane shows `risk not-high` with their reason first and the agent's two reasons after it. The published review's gauge reads `not-high risk`.

**Why this priority**: This is the ask. A wrong tier no longer publishes under the human's name.

**Independent Test**: Seed a draft with a risk. Drive the review program with injected keys, then read the stored draft and the composed body.

**Acceptance Scenarios**:

1. **Given** a risk `high` with reasons, **When** the human presses `r`, moves to `not-high`, writes a reason and presses `enter`, **Then** the draft's tier is `not-high`, their reason leads the agent's, which are unchanged, its summary, verdict and lenses are unchanged, and a notice says `risk is now not-high`.
2. **Given** that change, **When** the review publishes, **Then** the top line ends with the `not-high` gauge and the body says nothing about who set it.
3. **Given** a draft without a risk, **When** the human presses `r`, picks `unknown`, writes a reason and saves, **Then** the draft holds the risk `unknown` with that reason.
4. **Given** a risk, **When** the human picks `none` and saves, **Then** the draft has no risk and no mark, and the notice says `risk cleared`.
5. **Given** the editor open, **When** the human presses `esc`, **Then** nothing is written and the editor closes.
6. **Given** the editor opened on the stored tier, **When** the human saves without a change, **Then** nothing is written and the editor closes.
7. **Given** a risk `high`, **When** the human moves to another tier and saves with the reason empty, **Then** nothing is written, the editor stays open, and the notice says a new tier needs their reason. Adding a risk where there was none is a new tier too.

---

### User Story 2 - The human gives their own reason (Priority: P1)

The human sets the tier to `not-high` and types "Only the docs build changes" as their reason. The summary pane lists it first, marked `you`, above the agent's reasons. The published block lists it first as a plain reason.

**Why this priority**: A changed tier with only the agent's reasons under it reads as unexplained.

**Independent Test**: As in story 1, with typed text, then read the draft, the summary pane and `loupe show`.

**Acceptance Scenarios**:

1. **Given** a risk with agent reasons, **When** the human types a reason and saves, **Then** `risk.reasons` starts with it, the agent's reasons follow in their order, and `humanRiskReason` holds it.
2. **Given** a human reason, **When** the human reopens the editor, **Then** the reason field holds it. **When** they change it and save, **Then** the new text replaces the old in first place. **When** they empty it and save, **Then** it leaves the reasons and the mark clears.
3. **Given** a human reason, **When** the summary pane draws the context, **Then** `you` stands in that reason's label column, drawn as a note thread draws the human's author chip. **When** `loupe show` prints the context, **Then** that reason's line starts `human:` where every other reason starts `- `.
4. **Given** a reason that holds a line break, passes 200 characters, fails the Markdown allowlist or names a finding id, **When** the human saves, **Then** nothing is written, the editor stays open with the text, and the notice gives the refusal.
5. **Given** a risk with 10 reasons and no human reason, **When** the human saves a reason, **Then** nothing is written, and the notice says the risk holds the most reasons it can, with the fix to drop one with `loupe summary --run <ref> --by human --from -`, naming the run under review. When the tier is unchanged, the fix also offers leaving the reason empty, which a new tier cannot.
6. **Given** `none` picked and a reason typed, **When** the human saves, **Then** nothing is written and the notice says a reason needs a tier.

---

### User Story 3 - The agent's later calls keep the human's edit (Priority: P1)

After the human's edit, gadfly runs `loupe summary` again and sends back the risk from `loupe show --json`, unchanged.

**Acceptance Scenarios**:

1. **Given** a human tier and reason, **When** an agent `summary` call sends back the risk that `loupe show --json` printed, **Then** the tier, the reasons and the mark all stay.
2. **Given** a human reason, **When** an agent `summary` call sends another risk, or no risk, **Then** the tier, the reasons and the mark all stay, and the result says `riskKept: true` (amended 2026-12-11). **When** a `--by human` call sends a risk without that text among its reasons, or `null`, **Then** the mark clears.
3. **Given** a human reason, **When** `loupe show --json` prints the risk, **Then** the risk holds the human's reason as a plain reason, and the result has no other new key.

---

### User Story 4 - A write in between refuses (Priority: P2)

**Acceptance Scenarios**:

1. **Given** the editor open, **When** an agent call changes the risk before the human saves, **Then** nothing is written, the notice names the tier the risk changed to, the summary pane shows the new risk, and the editor stays open with what the human picked and typed.
2. **Given** the editor open, **When** an agent call changes only a finding or the summary text, **Then** the human's save is written.

### Edge Cases

- A schema 10 draft has no mark. It reads as none. An older loupe refuses a schema 11 draft with `record` and the fix `upgrade loupe`.
- A draft edited by hand holds a mark that is not among the reasons. Nothing is marked, and the next write through `summary` clears it.
- A window at the minimum size, 60 by 12, still opens the editor and shows both fields. The too-small screen passes no key, so `r` does nothing there.
- `NO_COLOR` draws the picked tier in brackets, as the label editor draws the picked label, and the mark as the bare word `you`.
- While the editor is open, a poll does not reload the draft under the human, as with every other editor. The draft is read again when the editor closes.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: On the overview, `r` MUST open a risk editor in its own pane under the findings, on a run with a risk and on one without. The finding detail's `r` MUST keep its meaning.
- **FR-002**: The editor MUST offer the tiers `high`, `not-high` and `unknown`, then `none`, which clears the risk. It MUST open on the stored tier, or on `none` when the draft has no risk. Each tier MUST be drawn in its gauge's color, as the summary pane draws it, and the picked tier MUST be bold and bracketed, so the pick reads without color (owner, 2026-12-10).
- **FR-003**: The editor MUST hold one line of text, the human's reason, filled with the stored human reason when there is one. A line break typed or pasted into it, U+0085, U+2028 and U+2029 included, MUST become a space. `ctrl+v` MUST NOT act in it, because review does not route the clipboard's answer back to the input. The terminal's own paste works.
- **FR-004**: `tab` and `shift+tab` MUST move between the tier and the reason. On the tier, `left`, `right`, `h` and `l` MUST move the pick. `enter` MUST save from either field. `esc` MUST close the editor and write nothing. The pane's top right MUST name the field with the keys, so focus reads without color.
- **FR-005**: Saving with a tier MUST store that tier, and reasons that are the human's reason, when not empty, then the agent's reasons in their order. The agent's reasons are the stored reasons less the stored human reason. A human reason equal to an agent's reason MUST be stored once, first. The result MUST pass the checks of a `summary` risk (`specs/060-review-metadata` FR-015). Saving a tier other than the stored one, or a tier where no risk is stored, MUST refuse when the reason is empty, and say that a new tier needs the human's reason. Saving the stored tier needs no reason. Saving `none` MUST clear the risk and the mark, and MUST refuse when the reason is not empty. The summary, the verdict and the lenses MUST NOT change.
- **FR-006**: The draft MUST gain an optional `humanRiskReason` string, and the draft `schema` MUST go from 10 to 11 under `docs/versioning.md`. A save MUST set it to the human's reason, or clear it when the reason is empty. No command MAY set it.
- **FR-007**: An agent `summary` call MUST keep a risk that holds the human's reason, as FR-014 says. Every other `summary` call, by agent or by human, MUST keep `humanRiskReason` only when the risk it leaves holds that text among its reasons, and MUST clear it otherwise (amended 2026-12-11).
- **FR-008**: A save MUST refuse, write nothing and say so, naming the stored tier, when the stored risk or mark differs from the one the editor opened on. A small window gives the notice the summary's rows, so the notice is where the human sees the new tier. A change elsewhere in the draft MUST NOT refuse it. On any refusal the editor MUST stay open with the human's pick and text, and the overview MUST show the draft as it now is.
- **FR-009**: The summary pane MUST mark the human's reason with `you` in the context's label column, drawn as a note thread draws the human's author chip. `loupe show` without `--json` MUST start that reason's line with `human:` in place of the `- ` bullet. Each mark MUST sit where no reason's text can reach, so an agent cannot write a reason that reads as the human's. Neither the published review, `loupe show --json` nor the digest MAY carry the mark.
- **FR-010**: The overview's help MUST list `r` in both modes. From 80 columns up, the overview's footer MUST also name `r risk` in its move group, so the human learns of the editor without opening help (owner, 2026-12-10, picked over a hint in the summary pane's border). Below 80 columns the footer MUST NOT name it, because it would add a row the 60 by 12 window cannot spare. The editor's footer MUST list its keys.
- **FR-011**: The editor MUST meet the width tiers, `NO_COLOR` and monochrome rules of `docs/tui-design.md` and `specs/038-review-visual-design/contracts/layout.md`, and MUST work by keyboard alone.
- **FR-012**: `docs/tui-design.md`, the summary pane of `specs/038-review-visual-design/contracts/layout.md` and the draft row of `docs/versioning.md` MUST describe the change.
- **FR-013**: Tests MUST use local Git repositories, the fake GitHub and injected terminal input (Principle VII).
- **FR-014**: While the risk holds the human's reason, an agent `summary` call MUST leave the risk and the mark as they are, whatever risk it sends, and MUST still refuse a risk that fails the checks of FR-005. It MUST set the summary, the verdict and the lenses as before. Its result MUST carry `riskKept: true`, and every other `summary` result MUST carry `riskKept: false`. A `--by human` call MAY still replace or clear the risk, as `specs/060-review-metadata` FR-016 allows (amended 2026-12-11).

### Key Entities

- **Human risk reason**: the one reason the human wrote, stored first in `risk.reasons` and named again in `humanRiskReason`, so the review window can mark it. It publishes as a plain reason.

## Success Criteria *(mandatory)*

- **SC-001**: A human changes the tier, adds a reason and clears the risk from `loupe review` with the keyboard alone.
- **SC-002**: An agent call that sends back the risk from `loupe show --json` keeps the human's tier, reason and mark.
- **SC-003**: The published format and the CLI goldens are byte for byte unchanged.
- **SC-004**: `mise run check` passes.

## How

1. `internal/draft`: `HumanRiskReason` on `Draft`, schema 11, and its field set in `internal/publish/schema_test.go`. `SetHumanRisk`, which builds and checks the risk from a tier and a reason. `SetContext` keeps or clears the mark (FR-007). `HumanReason` returns the mark when it is among the reasons.
2. `internal/tui`: the editor's state on `Model`, `r` in `updateList`, `updateRisk`, `riskView` under the findings pane, the editor in `editorRows`, `pollHeld`, the paste route and the key fold, the help rows and the mark in `contextLines`.
3. `internal/cli/show.go`: the `human:` mark.
4. `docs/tui-design.md`, `specs/038-review-visual-design/contracts/layout.md` and `docs/versioning.md`.

Each step is test-first.

### Constitution Check

- I (a tool for agents): the editor lives in the review window, which every host runs alike. No host-only path. Pass.
- II (nothing posts unread): the tier and reasons publish under the human's name on an attended review. The human now changes them where they read them, and the mark claims the human's words only through the review window, which no agent can drive. The published review shows only the final tier, as it shows every other edit the human makes. Pass, and stronger than before.
- III (local files): no new file, service or network call. Pass.
- IV (never touch the checkout): no Git change. Pass.
- V (machine contract first): no command's input changes. The 2026-12-11 amendment adds `riskKept` to the `loupe summary` result and its help, and `specs/001-loupe-v1/contracts/cli.md` records it. The draft gains one field under the versioning rule. Pass.
- VI (simplicity): one field, one editor that reuses the label editor's picker and the rewrite editor's input. No new package or dependency. Pass.
- VII (verified means ran): tests use local repositories, the fake GitHub and injected keys. Pass.

### Complexity Tracking

| Departure | Reason |
| :--- | :--- |
| The save checks only the risk and the mark for a write in between, where issue #178 named `--expect-version` | gadfly's echo moves the draft's version on every `summary` call, and every other write in review is scoped to what it changes. See Clarifications |

## Amendment: an agent call keeps the human's risk

Amended on 2026-12-11. The first version let an agent's next `summary` call replace the tier the human picked in review. The agent's call restored its own tier with no refusal. When that call repeated the human's reason text, the reason kept its human mark under a tier the human did not pick. Now that a new tier needs the human's reason, such a call also drops words the human was made to write.

### Relationship to earlier specifications

- It narrows `specs/060-review-metadata` FR-016: an agent call sets the risk only while the risk holds no human reason.
- It narrows `specs/060-review-metadata` FR-021: when publish's recheck refuses a risk that holds the human's reason, as a draft edited by hand can, the fix is `loupe summary --run <ref> --by human --from -`, with the run being published named, because an agent call would keep that risk and a `--by human` call takes no `--expect-findings` to refuse another run.
- It adds `riskKept` to the `loupe summary` result in `specs/001-loupe-v1/contracts/cli.md`, `loupe summary --help` and the `human-review` skill. It removes and renames nothing.
- The draft, its schema, `loupe show --json`, the published review and the review window do not change.

### Clarifications

- Q: Which risk does an agent call keep? → A: A risk that holds the human's reason, which is the risk the human saved in review. A new tier needs that reason (FR-005), so every tier the human picked holds it. A reason the human wrote under the agent's tier counts as well, because a human who saves a tier with their own reason has decided it. Rejected: a separate draft flag for a picked tier. It needs a schema bump, and it leaves a reason the human wrote free to stand under the agent's next tier, the fault this amendment removes.
- Q: What does the agent call do with the risk it sends? → A: It checks it as before and then drops it. The call does not refuse, because the summary, the verdict and the lenses still land, and gadfly sends a risk on every call. Rejected: refusing the call, because the agent would have to drop its risk and call again to set a summary.
- Q: How does the agent learn of it? → A: The result carries `riskKept`, `true` when the call kept the human's risk and `false` otherwise, and the text output adds `; the human's risk stays` to its sentence. `loupe show --json` still carries no mark, so the agent learns of the human's risk from the call it makes, not from a key it could send back.
- Q: How does the human hand the risk back? → A: In review, by emptying their reason and saving, with the tier kept or set to `none`, which also clears the risk. The editor opens with their reason filled in, and `none` with a reason refuses (FR-005), so both saves start by emptying it. Either leaves no human reason, so the agent's next call sets the risk. These are the editor's existing saves, so the editor gains no key. A `--by human` call replaces the risk as before, since it is the human's own correction.

### Acceptance Scenarios

1. **Given** a risk the human set in review, **When** an agent `summary` call sends another risk and new lenses, **Then** the risk and the mark stay, the summary and the lenses change, and the result has `riskKept: true`.
2. **Given** a risk the agent set and no human reason, **When** an agent `summary` call sends a risk, **Then** the risk is replaced and the result has `riskKept: false`.
3. **Given** a risk the human set, **When** the human empties their reason in review and saves, with the tier kept or set to `none`, and then an agent `summary` call sends a risk, **Then** the risk is the agent's and the result has `riskKept: false`.
4. **Given** a risk the human set, **When** an agent `summary` call sends a risk that fails the checks, **Then** the call refuses as before and the draft is unchanged.
