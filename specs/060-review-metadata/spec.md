# Feature Specification: Carry the reviewer's lenses and risk verdict

**Feature Branch**: `feat/review-metadata`

**Created**: 2026-12-01

**Status**: Draft

**Input**: Brief from the gadfly side, 2026-12-01. gadfly runs a team review through several lenses (correctness, security, performance and so on), dedupes the results, and files them into loupe. Its users want each published finding to name the lenses that found it. loupe serves more than one company and more than one reviewer, so the field is generic: loupe stores and renders it, and gives it no meaning.

## At a glance

- **Subject**: two optional pieces of review metadata. Part 1: a `lenses` list on each finding, from `loupe add` and `loupe edit`. Part 2: the review's context, the `lenses` that ran and a `risk` verdict, from `loupe summary`.
- **Shape**: a lens is a slug, `^[a-z0-9][a-z0-9-]{0,39}$`, at most 8 to a list, repeats dropped. A risk is `{"tier": "high" | "not-high" | "unknown", "reasons": [...]}` with at most 10 one-line reasons. Absent means not stated, and nothing renders.
- **Rendering**: a finding names its lenses as code chips on its meta block. A risk gauge (red, green or gray by tier) ends the review's top line, and the review body shows the context in one block before the footer, from the structured fields, on attended and unattended reviews alike. The footer does not change. `loupe-meta` gains `risk=<tier>`. The review window shows a finding's lenses in a `Lenses` section after its references, and the risk, its reasons and the lenses that ran in the summary pane.
- **Size**: draft schemas 9 (part 1) and 10 (part 2), keys in the digest, help, contract and format text. No new command, flag or refusal code.
- **Open**: nothing. The two parts land as two stacked branches, `feat/review-metadata` and `feat/review-risk`.

## Relationship to earlier specifications

- It adds `lenses` to the `loupe add` input and to the `loupe edit` input in `specs/001-loupe-v1/contracts/cli.md`. It removes and renames nothing. No refusal code or exit code is added.
- It adds `findings.lenses` to the draft, which bumps the draft `schema` from 8 to 9 under `docs/versioning.md`. The bump only adds a field, so no reader migrates.
- It adds a `Lenses` part to the meta block in `docs/comment-format.md`, after `Verified`. An inline comment carries the meta block without its location, so the inline comment names the lenses too. A finding without lenses renders byte for byte as before.
- It appends a `lenses` key to each finding of the digest document (`internal/draft/digest.go`), as the digest's append-only rule requires. Every digest value changes, including a draft without lenses. That is safe: reconciliation searches GitHub for the digest the attempt recorded, and the confirmation compares two digests that one binary computed, so no reader compares a digest across versions.
- It adds a `Lenses` section to a finding's document in `docs/tui-design.md`, after `References`.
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

The human opens a finding in `loupe review` and sees `security · correctness` in its `Lenses` section. `loupe show` lists them too. An agent or the human changes them with `loupe edit <id> --from -`.

**Why this priority**: The human decides each finding and should see what the review publishes. Editing is a convenience.

**Independent Test**: Seed a draft with lenses. Render the finding in the review program with injected input, run `loupe show`, and edit the lenses.

**Acceptance Scenarios**:

1. **Given** a finding with lenses, **When** the human opens it in `loupe review`, **Then** a `Lenses` section after the references names them, dimmed like the references.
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
- **FR-010**: The review interface MUST show a finding's lenses in a `Lenses` section after its references, in the accent tone with a dimmed body, joined by the separator glyph and wrapped only between lenses (owner, 2026-12-01: the meta line read oddly as `lenses correctness` and wrapped too soon). `loupe show` MUST show them in a finding's meta, after verified.
- **FR-011**: `loupe show --json` MUST carry the lenses on each finding that has them.
- **FR-012**: `loupe add --help`, `loupe edit --help`, the `loupe add` and `loupe edit` sections of `specs/001-loupe-v1/contracts/cli.md`, the meta block of `docs/comment-format.md`, the section order and tones of `docs/tui-design.md` and the draft row of `docs/versioning.md` MUST describe the field. The help MUST name the field with the bare word `lenses`, which a reviewer can check for.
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
4. `internal/tui`: the `Lenses` section. `internal/cli/show.go`: the meta part.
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

## Part 2: the review's context

Amended on 2026-12-01 for `feat/review-risk`. gadfly runs several lenses over a change and computes a risk verdict for the whole change. Its users want the published review to say which lenses ran and what the verdict was. loupe stores and renders both and gives neither a meaning.

### Relationship to earlier specifications

- It adds `"lenses"` and `"risk"` to the `loupe summary` input in `specs/001-loupe-v1/contracts/cli.md`, and both keys to the `loupe show --json` result. It removes and renames nothing.
- It adds `lenses` and `risk` to the draft, which bumps the draft `schema` from 9 to 10. The bump only adds fields.
- It appends `lenses` and `risk` to the digest document, after `findings`.
- It adds the context block to the body composition of `docs/comment-format.md`, and the `risk=` key to `loupe-meta`. The footer and its read-back are unchanged.
- It adds the review's context to the summary pane in `specs/038-review-visual-design/contracts/layout.md`. The header in `docs/tui-design.md` does not change.
- `specs/059-recommended-verdict` does not change. The risk is not the verdict and does not move the publish step's start.

### Clarifications

- Q: Who may set the context? → A: The agent, with `loupe summary`, as it sets the verdict. Each agent call sets the summary, the verdict and the context together, so a call without `"lenses"` or `"risk"` clears the one before. A stale verdict is worse than none, and the same holds for a risk. A `--by human` call changes only the keys it names: a value replaces the agent's, `null` clears it, and an absent key keeps it (owner, 2026-12-01, picked over leaving them agent-only and over dropping the reasons from attended reviews). The block publishes under the human's name on an attended review, so the human MUST be able to correct or drop it.
- Q: Does a local run take them? → A: Yes, unlike the verdict. A local run has no publish step, but the human still reads the risk tier and its reasons in the summary pane while deciding, and a reviewer that files local runs need not tell the two kinds apart.
- Q: Why not in the footer? → A: The footer is one line that a reader acts on, and `internal/render/sticky_legacy.go` reads old footers by their shape. A longer footer would make the risk reasons a run-on line and risk a footer that read-back no longer recognizes. A block of its own leaves the footer byte for byte as it was.
- Q: Where does the block go? → A: Last among the round's sections, after `### Still open from earlier rounds` and before the footer's divider. It describes the review, not a finding, so it does not interrupt the findings, and it sits beside the footer, which says who reviewed. A sticky round that collapses keeps its sections, so the collapsed round keeps its block with no change to the read-back.
- Q: Why a `<details>`? → A: The tier is what a reader scans, and up to ten reasons and eight lenses are evidence a reader opens on demand. The summary line holds the gauge and counts only, so eight lenses of 40 characters cannot stretch it. A block with nothing inside is a single line, not an empty disclosure.
- Q: How does the tier read at a glance? → A: As a gauge, one image per tier beside the severity pills: three red bars for `high`, one green bar for `not-high`, a gray question mark for `unknown`. It ends the top line, after the count chips, and opens the context block. It is drawn at a code chip's height on a chip's ground, so it lines up with the count chips. Its words are its alt text, and a terminal shows them in brackets (owner, 2026-12-01, from four rounds of mockups: picked over a pill like severity, over a code chip with an emoji, and over moving the block above Must fix, which outranks the risk).
- Q: Does the human see the block before it posts? → A: Yes. The publish confirmation shows the whole body. The summary pane shows the tier and the reasons from the start. This is text the agent wrote, published under the human's name on an attended review, like the findings the human accepts. The human reads it at the confirmation, and can replace or clear it with `loupe summary --by human` before publishing.
- Q: Does `loupe-meta` record the lenses that ran? → A: No, only `risk=<tier>`. A tier is one of three fixed words. A slug MAY hold `--`, which the marker's other free values refuse.
- Q: Does `loupe stats` count the risk? → A: No. `loupe stats` reads the human gate from drafts. Counting reviews by risk tier is a feature of its own.

### User Story 4 - The published review shows the review's context (Priority: P1)

The agent sets the summary with `"lenses": ["security", "correctness"]` and `"risk": {"tier": "high", "reasons": ["Changes how code is deployed"]}`. The human publishes. The top line ends with a red three-bar gauge reading `high risk`. Above the footer, a disclosure opens on the same gauge and `1 reason · 2 lenses`, and holds the lens chips and the reason.

**Acceptance Scenarios**:

1. **Given** a risk with reasons and lenses, **When** the review publishes, attended or unattended, **Then** the top line ends with the tier's gauge, and the body holds the block described in FR-019, after the last section and before the footer's divider. The attended human's message does not change either.
2. **Given** a risk with no reasons and no lenses, **When** the review publishes, **Then** the block is the gauge alone, with no disclosure.
3. **Given** lenses and no risk, **When** the review publishes, **Then** the block is the line ``**Lenses:** `security` `correctness` ``, and the top line has no gauge.
4. **Given** neither, **When** the review publishes, **Then** the body holds no block, and `loupe-meta` has no `risk=` key.
5. **Given** a risk, **When** the review publishes, **Then** `loupe-meta` carries `risk=<tier>` after the carried keys and before `sticky=`.
6. **Given** a sticky review whose newest round has a block, **When** a later round publishes, **Then** the collapsed round keeps the block inside its quote, and the series reads back.

### User Story 5 - The agent sets the context (Priority: P1)

**Acceptance Scenarios**:

1. **Given** a run, **When** the agent passes `"lenses"` and `"risk"` to `loupe summary --from`, **Then** the draft stores them in the same mutation as the summary.
2. **Given** a draft with a context, **When** the agent runs `summary` again without them, **Then** the draft has neither.
3. **Given** `--by human`, **When** the input carries `"lenses"` or `"risk"`, **Then** the draft stores the value it names, or clears it on `null`. **When** it carries neither, **Then** the stored context stays.
4. **Given** a tier outside the three words, more than 10 reasons, or a reason that is empty, holds a line break, passes 200 characters, fails the allowlist or names a finding id, **When** the agent runs `summary`, **Then** loupe refuses with `input`, or `markdown` for the allowlist and the finding id, names `risk.tier` or `risk.reasons[N]`, and leaves the draft unchanged.
5. **Given** no run, **When** the agent runs `loupe summary --help`, **Then** the JSON input sample shows `"lenses"` and `"risk"` as keys, and the help states the rules.
6. **Given** a draft with a context, **When** the agent runs `loupe show --json`, **Then** the result carries `lenses` and `risk`, and omits each key the draft lacks.

### User Story 6 - The human sees the risk while deciding (Priority: P2)

**Acceptance Scenarios**:

1. **Given** a draft with a risk, **When** the human opens `loupe review`, **Then** the header is unchanged, and the summary pane shows `risk` and the tier in the gauge's color: `high` bold red, `not-high` green, `unknown` gray.
2. **Given** the summary pane collapsed, by `tab` or to fit, **When** the draft has a risk, **Then** the pane's one line leads with the tier.
3. **Given** a draft with a risk, reasons and lenses, **When** the human opens `loupe review`, **Then** the summary pane shows the tier, each reason and the lenses under the summary.

### Edge Cases

- A schema 9 draft has no context. It reads as none. An older loupe refuses a schema 10 draft with `record`.
- An older loupe receives `"lenses"` or `"risk"` in `summary` input. It refuses `input` with `input has unknown field`. A reviewer gates on `loupe summary --help` showing `"risk"` and `"lenses"`.
- A draft edited by hand holds a bad lens, tier or reason. Publish refuses before composing, with the fix `loupe summary --from -`.
- A reason holds Markdown. It passes the allowlist that a withdrawal reason passes and renders as Markdown in a list item.

### Functional Requirements

- **FR-014**: `loupe summary` input MUST accept optional `"lenses"`, with the rules of FR-002 to FR-004, and optional `"risk"`, an object with a required `tier` and optional `reasons`. There MUST be no flag for either.
- **FR-015**: `tier` MUST be `high`, `not-high` or `unknown`. `reasons` MUST hold at most 10 entries, each non-empty, on one line, at most 200 characters, passing the Markdown allowlist of a withdrawal reason and free of finding ids. An empty `reasons` MUST be stored as absent.
- **FR-016**: An agent's `summary` call MUST set the summary, the verdict, the lenses and the risk in one mutation, clearing whichever it omits. A `--by human` call MUST change only the keys its input names: a value replaces the stored one, `null` clears it, and an absent key keeps it. The same checks apply to both callers.
- **FR-017**: The draft MUST gain optional `lenses` and `risk` fields, and the draft `schema` MUST go from 9 to 10.
- **FR-018**: The digest document MUST gain `lenses` (`[]` for none) and `risk` (`null` for none) after `findings`.
- **FR-019**: When the draft has a risk or lenses, the body MUST end its sections with one context block, before the footer's divider, and with a risk the top line MUST end with the tier's gauge. With a risk and reasons or lenses, the block is a `<details>` whose `<summary>` is the gauge and the counts of reasons and lenses it holds, and which holds `**Lenses:**` with one code chip per lens, then one list item per reason. A risk with neither is the gauge alone. Lenses with no risk are the `**Lenses:**` line alone. The gauges are `assets/review/v1/risk-<tier>.svg` and `risk-<tier>-dark.svg`, pinned by hash like the severity pills. The footer MUST NOT change.
- **FR-020**: `loupe-meta` MUST carry `risk=<tier>` after `carried=` and `carriedblocking=` and before `sticky=`, only when the draft has a risk.
- **FR-021**: Publish MUST check the lenses and the risk again before composing, and refuse with the fix `loupe summary --from -`.
- **FR-022**: `loupe show --json` MUST carry `lenses` and `risk` when the draft has them.
- **FR-023**: The review window's header MUST NOT show the risk. The summary pane carries it (FR-025), and a collapsed pane's line leads with `risk` and the tier in the gauge's color: bold in the bad color for `high`, the good color for `not-high` and the overlay color for `unknown` (owner, 2026-12-01: the header had grown crowded, and the pane now shows the tier and its reasons; this replaces an earlier rule that drew the tier in the header and kept a high one ahead of the author).
- **FR-025**: The review window's summary pane MUST end with the review's context, parted from the summary by a blank line, as a labeled block: `risk` and the tier in the gauge's color, each reason as a bullet hanging under the tier, then `lenses` and the lenses that ran, lined up with the reasons (owner, 2026-12-01, picked a blank line over a divider). It counts toward the pane's height, so the existing collapse and clip rules of `specs/038-review-visual-design/contracts/layout.md` apply to it. A clipped pane points at `loupe show`, so `loupe show` without `--json` MUST print the same context under its summary. The reasons publish under the human's name, so the human reads them while deciding, not first at the confirmation (owner, 2026-12-01, raised by the automated review on #165).
- **FR-024**: `loupe summary --help` and `loupe show --help`, the `loupe summary` and `loupe show` sections of `contracts/cli.md`, the body composition and markers of `docs/comment-format.md`, the summary pane in `specs/038-review-visual-design/contracts/layout.md` and the draft row of `docs/versioning.md` MUST describe the context. The JSON input sample of `loupe summary --help` MUST show `"lenses"` and `"risk"`.

### How

1. `internal/draft`: `Risk`, its check, the two draft fields, `SetSummary`, the digest and schema 10.
2. `internal/cli`: `summary` input and help, `show --json`.
3. `internal/render` and `internal/publish`: the context block, the marker key and the recheck.
4. `internal/style` and `internal/tui`: the summary pane's context and the tier's color.
5. Contract and docs.

The Constitution Check of part 1 holds. Principle II: the block is agent text that an attended review posts under the human's name. The human reads it in the confirmation, which shows the whole body, the summary pane shows the tier and the reasons from the start, and a `--by human` summary call can replace or clear it, so nothing posts unread or uncorrectable. Principle VI: no new package or dependency.
