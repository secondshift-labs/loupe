# Feature Specification: Low and medium risk tiers

**Feature Branch**: `feat/risk-tiers`

**Created**: 2026-12-10

**Status**: Draft

**Input**: A reviewer agent reports the risk of a whole change as `high`, `not-high` or `unknown` (`specs/060-review-metadata`). One bit is too coarse: a reviewer whose rules raise `high` on any signal rates almost every change `high`, and then the tier tells a reader nothing. A reviewer that rates `low`, `medium` and `high` needs loupe to accept and draw those tiers first. A published review hotlinks its gauge from `main`, so a reviewer that emits a tier before loupe draws it publishes a broken image.

## At a glance

- **Subject**: `risk.tier` is `high`, `medium`, `low` or `unknown`. `low` replaces `not-high`, which input now refuses. This is a breaking change.
- **Shape**: `medium` draws two amber bars and `low` one green bar. A draft from before schema 12 reads a stored `not-high` as `low`. The `not-high` gauge files stay, because published reviews link to them.
- **Contracts**: `loupe summary` refuses `not-high`, the draft schema goes from 11 to 12, and `docs/comment-format.md`, `contracts/cli.md` and `loupe summary --help` name the new tiers. No field, flag or refusal code changes.
- **Size**: four SVGs, two words, one tone, a new tier list, one read migration. No new dependency.
- **Open**: nothing blocks.

## Relationship to earlier specifications

- It replaces the tier set of `specs/060-review-metadata` FR-015, the colors of its FR-023 and the gauge of its clarification on how the tier reads.
- It amends `specs/064-risk-editor` FR-002: the editor offers `high`, `medium`, `low`, `unknown` and `none`, each in its gauge's color, so `medium` is amber and `low` green. FR-005's rule that a changed tier needs the human's reason holds for the new tiers unchanged.
- It adds four files under `assets/review/v1/` and changes or removes none, as that directory requires.
- It bumps the draft `schema` from 11 to 12 under `docs/versioning.md`, with the first read migration that redefines a value.
- Constitution 6.0.0 is unchanged.

## Clarifications

- Q: Does `low` replace `not-high`, or sit beside it? → A: It replaces it, as a breaking change (owner, 2026-12-10). Two tiers that mean "not high" would split one verdict across two words. Input refuses `not-high` and says that `low` replaces it. The release is a major version, so a reviewer pinned to an older loupe keeps working.
- Q: What happens to a draft that already holds `not-high`? → A: A draft from before schema 12 reads it as `low`, and its next write stores `low` at schema 12. The tier means the same thing, so the reviewer's verdict survives. An older loupe refuses a schema 12 draft with `record` and the fix `upgrade loupe`, which it would not do if the schema stayed at 11 and the tier read `low`.
- Q: What happens to the `not-high` gauge? → A: New reviews never draw it, but its files stay under `assets/review/v1/`, because every review published with it hotlinks them. Its words stay too, so an earlier sticky round that carries the gauge still reads as `[risk not high]` in the terminal.
- Q: How do the new tiers look? → A: As the existing gauge, three bars at a code chip's height. `high` lights three red bars, `medium` two amber bars, `low` one green bar, and `unknown` shows a gray question mark. The amber is the `minor` pill's, `#e3b341` on dark. On light, the pill's `#9a6700` and the `not-high` gauge's `#1a7f37` fall below 4.5:1 against the gauge's ground, so the light gauges darken them to `#926200` and `#197934`. The words are `medium risk` and `low risk`. In the terminal, `medium` takes the warning tone and `low` the good tone.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - A reviewer reports a medium risk (Priority: P1)

A reviewer agent rates a change `medium`, with two reasons, and calls `loupe summary`. The human sees `risk medium` in the summary pane in amber, and the published review ends its top line with a two-bar amber gauge whose alt text is `medium risk`.

**Acceptance Scenarios**:

1. **Given** a summary input with `"risk": {"tier": "medium"}`, **When** the agent calls `loupe summary`, **Then** the draft stores `medium`.
2. **Given** a draft with tier `low` or `medium`, **When** the body is composed, **Then** the gauge names `risk-low` or `risk-medium`, and its alt text is `low risk` or `medium risk`.

### User Story 2 - An older reviewer sends not-high (Priority: P1)

A reviewer built for the two-tier loupe sends `not-high`. loupe refuses it and says what replaces it.

**Acceptance Scenarios**:

1. **Given** a summary input with `"risk": {"tier": "not-high"}`, by the agent or by `--by human`, **When** `loupe summary` runs, **Then** it refuses with `input`, the message `risk.tier "not-high" must be high, medium, low or unknown; low replaces not-high`, and the draft is unchanged.
2. **Given** a schema 11 draft whose tier is `not-high`, **When** loupe loads it, **Then** the tier reads `low`, and the next write stores `low` at schema 12.

### User Story 3 - The human picks a new tier (Priority: P1)

The human presses `r` on the overview. The editor lists `high`, `medium`, `low`, `unknown` and `none`, in that order, each in its gauge's color. They pick `medium`, write why, and save. A save of `medium` or `low` over the agent's `high` with no reason refuses, as any changed tier does (`specs/064-risk-editor` FR-005).

### Edge Cases

- A sticky review whose earlier round drew the `not-high` gauge keeps that round verbatim, and the gauge still loads.
- `NO_COLOR` shows each tier as its word, and the picked tier in brackets, so no tier relies on color.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: `risk.tier` MUST be `high`, `medium`, `low` or `unknown`, in `loupe summary`, by agent and by human, in the risk editor and in the recheck at publish. A refusal MUST name the four. A refusal of `not-high` MUST also say that `low` replaces it.
- **FR-002**: The draft `schema` MUST go from 11 to 12. A draft from before schema 12 MUST read a stored `not-high` as `low`, and then reads as schema 12, so `loupe show --json` never reports `low` beside schema 11.
- **FR-003**: The body MUST draw `low` and `medium` with gauges under `assets/review/v1/`, light and dark, in the style of the existing gauges, with the words `low risk` and `medium risk`. The files MUST be pinned by hash beside the existing ones. Every tier MUST have words and both gauge files. The `not-high` files and words MUST stay.
- **FR-004**: The terminal MUST draw `medium` in the warning tone and `low` in the good tone, and no two tiers MAY share a tone.
- **FR-005**: The risk editor MUST offer `high`, `medium`, `low`, `unknown` and `none`, in that order, each in its gauge's color: `medium` in the warning tone and `low` in the good tone. A changed tier MUST still need the human's reason (`specs/064-risk-editor` FR-005).
- **FR-006**: `loupe summary --help`, `contracts/cli.md`, `docs/comment-format.md`, `docs/tui-design.md`, `docs/review-workflow.md` and the `human-review` skill MUST name the new tiers. The ones that describe input, `loupe summary --help`, `contracts/cli.md`, `docs/comment-format.md` and the skill, MUST say that `not-high` is refused. `docs/versioning.md` MUST record schema 12 and its migration.
- **FR-007**: Tests MUST use local Git repositories, the fake GitHub and injected terminal input (Principle VII).

## Success Criteria *(mandatory)*

- **SC-001**: A reviewer emits `low` or `medium`, and the published review draws a gauge that exists on `main`.
- **SC-002**: Every file under `assets/review/v1/` that existed before is byte for byte unchanged.
- **SC-003**: `mise run check` passes.

## How

1. `assets/review/v1/`: `risk-low.svg`, `risk-low-dark.svg`, `risk-medium.svg` and `risk-medium-dark.svg`, in the existing gauge's geometry: a 21-pixel chip, bars at x 7, 13 and 19, and a text length of 7.15 pixels a character. The pins go in `internal/render/body_test.go`.
2. `internal/render`: the words, and a test that every tier in `draft.RiskTiers` has words and both files.
3. `internal/style`: `RiskTone` for `medium` and `low`.
4. `internal/draft`: `RiskTiers` without `not-high`, the refusal's message, schema 12 and the read migration in `Load`, with the schema 12 field set in `internal/publish/schema_test.go`.
5. `internal/tui`: the editor's choices follow `RiskTiers`.
6. `internal/cli/summary.go`, `cmd/loupe-demo` and the documents in FR-006.

Each step is test-first.

### Constitution Check

- I (a tool for agents): no host-only path. Pass.
- II (nothing posts unread): the human still sees and MAY change the tier before it publishes. Pass.
- III (local files): no new file kind, service or network call. Pass.
- IV (never touch the checkout): no Git change. Pass.
- V (machine contract first): the `summary` input refuses one value it accepted, and its help and refusal say what replaces it. The draft follows the versioning rule with a bump and a read migration. Pass.
- VI (simplicity): two words, one tone, four static files and a three-line migration. Pass.
- VII (verified means ran): tests use local repositories, the fake GitHub and injected keys. Pass.

### Complexity Tracking

| Departure | Reason |
| :--- | :--- |
| `contracts/cli.md` refuses a value it accepted | The owner chose a breaking change over two tiers that both mean "not high". The release is a major version |
