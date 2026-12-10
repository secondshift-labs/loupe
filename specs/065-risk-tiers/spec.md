# Feature Specification: Low and medium risk tiers

**Feature Branch**: `feat/risk-tiers`

**Created**: 2026-12-10

**Status**: Draft

**Input**: A reviewer agent reports the risk of a whole change as `high`, `not-high` or `unknown` (`specs/060-review-metadata`). One bit is too coarse: a reviewer whose rules raise `high` on any signal rates almost every change `high`, and then the tier tells a reader nothing. A reviewer that rates `low`, `medium` and `high` needs loupe to accept and draw those tiers first. A published review hotlinks its gauge from `main`, so a reviewer that emits a tier before loupe draws it publishes a broken image.

## At a glance

- **Subject**: `risk.tier` accepts `low` and `medium` beside `high`, `not-high` and `unknown`. Each new tier has words, a terminal tone and a published gauge.
- **Shape**: `low` draws like `not-high`, one green bar. `medium` draws two amber bars. `not-high` stays accepted and drawn indefinitely, but the risk editor no longer offers it as a new pick.
- **Contracts**: `docs/comment-format.md`, `contracts/cli.md` and the `loupe summary --help` golden list the new tiers. No field, flag, refusal code or schema number changes.
- **Size**: four SVGs, two words, one tone, a wider tier list and the editor's choices. No new dependency.
- **Open**: nothing blocks.

## Relationship to earlier specifications

- It widens the tier set of `specs/060-review-metadata` FR-015, the colors of its FR-023 and the gauge of its clarification on how the tier reads.
- It amends `specs/064-risk-editor` FR-002, the editor's tiers.
- It adds four files under `assets/review/v1/` and changes none, as that directory requires.
- Constitution 6.0.0 is unchanged.

## Clarifications

- Q: Does `low` replace `not-high`? → A: For new picks, yes. A reviewer SHOULD emit `low`, and the editor offers `low`. loupe MUST keep accepting and drawing `not-high`, because drafts and older reviewers still carry it, and a published gauge never changes. Rejected: mapping `not-high` to `low` on read, because it rewrites what the reviewer said and changes a published review's alt text on its next sticky round.
- Q: What does the editor show when the stored tier is `not-high`? → A: It lists `not-high` after `low` and opens on it, so `enter` without a move changes nothing. It drops `not-high` from the list once the draft holds another tier. Rejected: opening on `low`, because a save with no move would change the tier.
- Q: How does each tier look? → A: As the existing gauge, three bars at a code chip's height. `high` lights three red bars, `medium` two amber bars, `low` and `not-high` one green bar, and `unknown` shows a gray question mark. The amber is the `minor` pill's: `#9a6700` light and `#e3b341` dark. The words are `low risk` and `medium risk`, beside `high risk`, `risk not high` and `risk unknown`. In the terminal, `medium` takes the warning tone and `low` the good tone, as `not-high` does.
- Q: Does the draft schema change? → A: No. The field and its meaning, the reviewer's tier, are unchanged, and only the accepted values grow. `docs/versioning.md` bumps a schema when a field is added, removed or redefined. An older loupe that meets a `medium` draft refuses at publish with `input`, as it refuses any tier it does not know, and nothing reads as damage. `loupe-meta`'s `risk=` key keeps its meaning, and nothing reads it.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - A reviewer reports a medium risk (Priority: P1)

A reviewer agent rates a change `medium`, with two reasons, and calls `loupe summary`. The human sees `risk medium` in the summary pane in amber, and the published review ends its top line with a two-bar amber gauge whose alt text is `medium risk`.

**Acceptance Scenarios**:

1. **Given** a summary input with `"risk": {"tier": "medium"}`, **When** the agent calls `loupe summary`, **Then** the draft stores `medium`.
2. **Given** a draft with tier `low` or `medium`, **When** the body is composed, **Then** the gauge names `risk-low` or `risk-medium`, and its alt text is `low risk` or `medium risk`.
3. **Given** a tier outside the five, **When** the agent calls `loupe summary`, **Then** it refuses with `input` and the message `risk.tier "<value>" must be high, medium, low, not-high or unknown`.

### User Story 2 - The human picks a new tier (Priority: P1)

The human presses `r` on the overview. The editor lists `high`, `medium`, `low`, `unknown` and `none`. They pick `medium` and save.

**Acceptance Scenarios**:

1. **Given** a draft with tier `high`, **When** the human opens the editor, **Then** it lists `high`, `medium`, `low`, `unknown` and `none`, and no `not-high`.
2. **Given** a draft with tier `not-high`, **When** the human opens the editor and presses `enter`, **Then** nothing is written, and the list showed `not-high` after `low`.

### Edge Cases

- A draft written before this change with `not-high` publishes the same gauge it did.
- `NO_COLOR` shows each tier as its word, and the picked tier in brackets, so no tier relies on color.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: `risk.tier` MUST accept `high`, `medium`, `low`, `not-high` and `unknown`, in `loupe summary` and in the recheck at publish. A refusal MUST name all five.
- **FR-002**: The body MUST draw `low` and `medium` with gauges under `assets/review/v1/`, light and dark, in the style of the existing gauges, and with the words `low risk` and `medium risk`. The files MUST be pinned by hash beside the existing ones. Every accepted tier MUST have words and both gauge files.
- **FR-003**: The terminal MUST draw `medium` in the warning tone and `low` in the good tone. `high`, `medium`, `low` and `unknown` MUST NOT share a tone.
- **FR-004**: The risk editor MUST offer `high`, `medium`, `low`, `unknown` and `none`, in that order. It MUST add `not-high` after `low` only while the stored tier is `not-high`. This amends `specs/064-risk-editor` FR-002.
- **FR-005**: `loupe summary --help`, `contracts/cli.md`, `docs/comment-format.md`, `docs/tui-design.md`, `docs/review-workflow.md` and the `human-review` skill MUST name the new tiers, and MUST say that `not-high` is still accepted.
- **FR-006**: Tests MUST use local Git repositories, the fake GitHub and injected terminal input (Principle VII).

## Success Criteria *(mandatory)*

- **SC-001**: A reviewer emits `low` or `medium`, and the published review draws a gauge that exists on `main`.
- **SC-002**: Every file under `assets/review/v1/` that existed before is byte for byte unchanged.
- **SC-003**: `mise run check` passes.

## How

1. `assets/review/v1/`: `risk-low.svg`, `risk-low-dark.svg`, `risk-medium.svg` and `risk-medium-dark.svg`, in the existing gauge's geometry: a 21-pixel chip, bars at x 7, 13 and 19, and a text length of 7.15 pixels a character. The pins go in `internal/render/body_test.go`.
2. `internal/render`: the words, and a test that every tier in `draft.RiskTiers` has words and both files.
3. `internal/style`: `RiskTone` for `medium` and `low`.
4. `internal/draft`: `RiskLow` and `RiskMedium` in `RiskTiers`, and the refusal's message.
5. `internal/tui`: the editor's choices.
6. `internal/cli/summary.go`, the golden, and the documents in FR-005.

Each step is test-first.

### Constitution Check

- I (a tool for agents): no host-only path. Pass.
- II (nothing posts unread): the human still sees and MAY change the tier before it publishes. Pass.
- III (local files): no new file kind, service or network call. Pass.
- IV (never touch the checkout): no Git change. Pass.
- V (machine contract first): the `summary` input accepts more values, and its help and refusal name them. No field or schema changes, as Clarifications explains. Pass.
- VI (simplicity): two words, one tone and four static files. Pass.
- VII (verified means ran): tests use local repositories, the fake GitHub and injected keys. Pass.

### Complexity Tracking

| Departure | Reason |
| :--- | :--- |
| None | |
