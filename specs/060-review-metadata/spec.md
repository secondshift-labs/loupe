# Feature Specification: Carry the reviewer's lenses on each finding

**Feature Branch**: `feat/review-metadata`

**Created**: 2026-12-01

**Status**: Draft

**Input**: Brief from the gadfly side, 2026-12-01. gadfly runs a team review through several lenses (correctness, security, performance and so on), dedupes the results, and files them into loupe. Its users want each published finding to name the lenses that found it. loupe serves more than one company and more than one reviewer, so the field is generic: loupe stores and renders it, and gives it no meaning.

## At a glance

- **Subject**: an optional `lenses` list on each finding. `loupe add` and `loupe edit` accept it, the draft stores it, the review interface shows it, and the published finding names it on one meta line.
- **Shape**: short slugs, `^[a-z0-9][a-z0-9-]{0,39}$`, at most 8, duplicates dropped with order kept. Absent or empty means not stated, and nothing renders.
- **Size**: one finding field (draft schema 9), one digest key, one meta line in `docs/comment-format.md`, one meta part in the review interface, help and contract text. No new command, flag or refusal code.
- **Not here**: the lenses that ran for the whole review and a risk verdict. A second change, stacked on this one, adds them to `loupe summary` and amends this spec.
- **Open**: nothing.

## Relationship to earlier specifications

- It adds `lenses` to the `loupe add` input and to the `loupe edit` input in `specs/001-loupe-v1/contracts/cli.md`. It removes and renames nothing. No refusal code or exit code is added.
- It adds `findings.lenses` to the draft, which bumps the draft `schema` from 8 to 9 under `docs/versioning.md`. The bump only adds a field, so no reader migrates.
- It adds a `Lenses` part to the meta block in `docs/comment-format.md`, after `Verified`. An inline comment carries the meta block without its location, so the inline comment names the lenses too. A finding without lenses renders byte for byte as before.
- It appends a `lenses` key to each finding of the digest document (`internal/draft/digest.go`), as the digest's append-only rule requires. Every digest value changes, including a draft without lenses. That is safe: reconciliation searches GitHub for the digest the attempt recorded, and the confirmation compares two digests that one binary computed, so no reader compares a digest across versions.
- It adds a `lenses` part to a finding's meta in `docs/tui-design.md`.
- The findings record (`loupe-findings`), the attempt, the receipt, `loupe-meta` and `loupe stats` do not change. The record holds only the fields a previous round needs to be read back, and confidence and severity are not there either. `loupe stats` counts the human gate, which lenses do not change.
- Constitution 4.0.0 is unchanged.

## Clarifications

### Settled in this specification

- Q: Does loupe check lens names against a list? → A: No. A lens is a slug that the reviewer picks. loupe checks only its shape, so any reviewer can use its own words.
- Q: Why a slug, when a label accepts `_` and `.`? → A: The field contract was agreed with the gadfly side before this spec. A slug is also inert in Markdown, in a code span, in HTML and in a terminal, so it renders without escaping.
- Q: Are duplicates refused? → A: No. They are dropped, and the first place of each lens is kept. A deduped team review can name a lens twice when two reviewers ran it, and refusing would cost the agent a retry for no reader's benefit. The limit of 8 applies after the duplicates are dropped.
- Q: Is an empty list refused? → A: No. It is stored as absent, as an empty `references` list is.
- Q: Does a change to the lenses count as a publishable change? → A: Yes. The lenses render in the published finding, so a change bumps `rev`, clears the decision and enters the digest, as a change to confidence does.
- Q: Can the human change the lenses? → A: Through `loupe edit --from` with `"lenses"`, as for every other finding field. `null` or `[]` clears them. There is no flag for them on `add` or `edit`, since they come from a reviewer's batch input, and the review interface's edit composer does not offer them.
- Q: Where does the lens line go in the published finding? → A: In the meta block, after `Verified`, as ``**Lenses:** `security` `correctness` ``, one code chip per lens (owner, 2026-12-01, from the mockups). The meta block is already where the reviewer's own attributes go, it already reaches the inline comment, and a reader of `gh pr view` sees it as text. A line of its own outside the block would add a second place for attributes.
- Q: Does `loupe-meta` record the lenses? → A: No. A slug may hold `--`, which the marker's other values refuse, and nothing reads per-finding lenses back from GitHub.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - The published finding names its lenses (Priority: P1)

A team review finds one bug through the security and correctness lenses. The agent files it with `"lenses": ["security", "correctness"]`. The human accepts it and publishes with `--inline blocking`. The finding's disclosure in the review body and its inline comment each show ``**Lenses:** `security` `correctness` `` on the meta block.

**Why this priority**: This is the ask. A reader sees which kind of review found each finding.

**Independent Test**: File findings with and without lenses against local Git repositories and the fake GitHub, publish, and read the request body and inline comments.

**Acceptance Scenarios**:

1. **Given** a finding with lenses `security` and `correctness`, **When** the review publishes, **Then** its meta block in the body ends with ``**Lenses:** `security` `correctness` ``, and its inline comment's meta block does too.
2. **Given** a finding with lenses and no confidence, severity or verified, **When** the review publishes, **Then** the inline comment's meta block holds the lens line alone.
3. **Given** a finding without lenses, **When** the review publishes, **Then** its rendering is byte for byte what loupe 0.26.0 sends. Only the digest in the reconciliation marker differs, because the digest gains a key (FR-007).

---

### User Story 2 - The agent files the lenses (Priority: P1)

The agent passes `"lenses"` in `loupe add` input. loupe drops duplicates, keeps the order and stores the list. A bad entry refuses the whole batch with `input`.

**Why this priority**: Without the field nothing can render.

**Independent Test**: Run `loupe add` with each valid and invalid case, and read the stored draft and the refusals.

**Acceptance Scenarios**:

1. **Given** `"lenses": ["security", "correctness", "security"]`, **When** the agent runs `loupe add`, **Then** the draft stores `["security", "correctness"]`.
2. **Given** `"lenses": []`, **When** the agent runs `loupe add`, **Then** the finding has no `lenses` key in the draft.
3. **Given** a lens that does not match the slug pattern, such as `Security` or `a b`, **When** the agent runs `loupe add`, **Then** loupe refuses `input`, names the lens and the pattern, and stores nothing.
4. **Given** nine distinct lenses, **When** the agent runs `loupe add`, **Then** loupe refuses `input` and names the limit of 8.
5. **Given** no run, **When** the agent runs `loupe add --help`, **Then** the help shows `"lenses"` in the input sample and states the rules.

---

### User Story 3 - The human sees and changes the lenses (Priority: P2)

The human opens a finding in `loupe review` and sees `lenses security · correctness` in its meta line. `loupe show` lists them too. An agent or the human changes them with `loupe edit <id> --from -`.

**Why this priority**: The human decides each finding and should see what the review publishes. Editing is a convenience.

**Independent Test**: Seed a draft with lenses. Render the finding in the review program with injected input, run `loupe show`, and edit the lenses.

**Acceptance Scenarios**:

1. **Given** a finding with lenses, **When** the human opens it in `loupe review`, **Then** its meta line names them after verified and before `general`.
2. **Given** a finding with lenses, **When** the human runs `loupe show`, **Then** the finding's meta names them.
3. **Given** a finding with lenses, **When** `loupe edit` sends `"lenses": ["performance"]`, **Then** the draft stores `["performance"]`, `rev` goes up and the decision is cleared.
4. **Given** a finding with lenses, **When** `loupe edit` sends `"lenses": null` or `[]`, **Then** the lenses are cleared.
5. **Given** a finding with lenses `["a", "b"]`, **When** `loupe edit` sends `["a", "b", "a"]`, **Then** nothing changes and loupe reports no change.

### Edge Cases

- A schema 8 draft has no lenses. It reads as none.
- An older loupe reads a schema 9 draft. It refuses `record` with the fix `upgrade loupe`, as `docs/versioning.md` requires.
- An older loupe receives `"lenses"` in `loupe add` input. It refuses `input` with `input has unknown field "lenses"`, because the input decoder refuses unknown keys. A reviewer that must run against older loupe releases checks `loupe add --help` for the word `lenses` before it sends the field.
- A draft edited by hand carries a lens that breaks the pattern. Publish refuses `input` with the fix `loupe edit <id> --from -`, as it does for a bad reference, so no unchecked text reaches the meta block.
- A finding is withdrawn. Its lenses stay in the draft and render nowhere.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: `loupe add` input MUST accept an optional `lenses` array of strings on each finding.
- **FR-002**: Each lens MUST match `^[a-z0-9][a-z0-9-]{0,39}$`. A lens that does not MUST refuse `input`, naming the lens and the pattern.
- **FR-003**: loupe MUST drop a repeated lens and keep the first place of each. After that, more than 8 lenses MUST refuse `input`.
- **FR-004**: An absent or empty `lenses` MUST be stored as absent.
- **FR-005**: `loupe edit` input MUST accept `lenses` with the same rules. `null` or `[]` MUST clear them. A change MUST be a publishable change: it bumps `rev`, clears the decision and is recorded in the history.
- **FR-006**: The draft MUST gain an optional `findings.lenses` field, and the draft `schema` MUST go from 8 to 9 under `docs/versioning.md`. The schema test MUST pin the schema 9 field set.
- **FR-007**: The digest document MUST gain a `lenses` key on each finding, last, always present, `[]` when there are none.
- **FR-008**: The meta block of a published finding MUST end with `**Lenses:** ` and each lens as a code span, joined by a space, when the finding has lenses. The line MUST appear in the review body and in an inline comment. A finding without lenses MUST render unchanged.
- **FR-009**: Publish MUST check each lens again before it composes the review, and refuse `input` with the fix `loupe edit <id> --from -` when one fails.
- **FR-010**: The review interface MUST show `lenses` and the lenses joined by the separator glyph in a finding's meta, after verified. `loupe show` MUST show them in a finding's meta, after verified.
- **FR-011**: `loupe show --json` MUST carry the lenses on each finding that has them.
- **FR-012**: `loupe add --help`, `loupe edit --help`, the `loupe add` and `loupe edit` sections of `specs/001-loupe-v1/contracts/cli.md`, the meta block of `docs/comment-format.md`, the meta parts of `docs/tui-design.md` and the draft row of `docs/versioning.md` MUST describe the field. The help MUST name the field with the bare word `lenses`, which a reviewer can check for.
- **FR-013**: Tests MUST use local Git repositories, the fake GitHub and injected terminal input (Principle VII).

### Key Entities

- **Lens**: a slug that names one way a reviewer looked at the change. loupe gives it no meaning.
- **Finding lenses**: the ordered, duplicate-free list of lenses that produced a finding, or absent.

## Success Criteria *(mandatory)*

- **SC-001**: A finding filed with lenses shows them on its meta block in the body and in its inline comment.
- **SC-002**: A review whose findings carry no lenses publishes the same bytes as before this change, apart from the digest value in the reconciliation marker.
- **SC-003**: `mise run check` passes.

## How

1. `internal/draft`: add `Lenses` to `Finding`, `FindingInput`, `EditInput` and the digest. Validate and dedupe in one function that add, edit and publish share. Bump `SchemaVersion` to 9 and pin the field set in `internal/publish/schema_test.go`.
2. `internal/render`: add `Lenses` to `render.Finding`, and the lens line to `metaBlock`.
3. `internal/publish`: copy the lenses into the render input, and check them in `Build`.
4. `internal/tui` and `internal/cli/show.go`: add the meta part.
5. Help, contract, `docs/comment-format.md`, `docs/tui-design.md` and `docs/versioning.md`.

Each step is test-first.

### Constitution Check

- I (a tool for agents): the field is optional input that any shell agent can pass. Pass.
- II (nothing posts unread): the lenses publish only on a finding the human accepted, and the human sees them in the review interface first. Pass.
- III (local files): no new file, service or network call. Pass.
- IV (never touch the checkout): no Git change. Pass.
- V (machine contract first): the help documents the field, the input stays strict, and the draft follows the versioning rule. Pass.
- VI (simplicity): one field, no new package, no dependency. Pass.
- VII (verified means ran): tests use the fakes. Pass.

### Complexity Tracking

None.
