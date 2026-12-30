# The review window's design language

This is the contract for how the review program draws a finding and its header. It governs `internal/style` and `internal/tui`. It does not govern the published review, which [comment-format.md](comment-format.md) owns. Where this document and a spec disagree, the spec wins and the conflict is a bug here. The reference frames are in `specs/052-finding-design-language/frames/`. They show synthetic content, and dynamic text MUST follow these rules rather than copy the fixture values.

It supersedes `specs/038-review-visual-design/contracts/layout.md` for the finding document and the header. That file's row budget and width tiers for the list and the publish screen still hold.

## Sections

A section is a bold heading in its tone, over a `┃` bar in the same tone. The bar runs down every line of the section's body, blank lines included, so a section reads as one block. A section MUST be drawn by `style.Section`. A screen MUST NOT style a heading or a bar inline.

Every block in a finding below the title and meta is a section, except the location pane. The body is the section `Why`. A blank row separates two sections.

A choice finding (`specs/057-decision-choices`) draws one section per option in the good tone, in place of the proposed change. A bold `<applier> will do one of these` line in the good tone leads the first option. Each heading is the key as a good chip, the label, then a good `recommended` chip on the recommended option and an accent `picked` chip on the option the human picked. The key chip is the cue that its digit picks the option. Without color the chips are bare words joined by the separator glyph, as in `2 · Use the second · recommended`. The body is the option's proposal.

Without color, the heading is plain text and the bar stays, so the structure survives `NO_COLOR`.

## Tone says whose words they are

| Tone | Whose words | Sections |
| :--- | :--- | :--- |
| Lavender (accent) | The finding's own case | `Why`, `Impact`, `References`, `Lenses` |
| Green (good) | The agent's proposed change | `Suggested fix` on a PR run, `<applier> will` on a local run |
| Amber (note) | The conversation between the human and the agent | Note threads and replies, and `A question for <applier>` on a local finding with no proposal |
| Muted (overlay) | Withdrawn content | `Withdrawn` and every section of a withdrawn finding |

- A tone MUST NOT be chosen for emphasis or importance. It names the speaker.
- `Suggested fix` and `<applier> will` MUST be drawn by one renderer. They are the same kind of content in two modes.
- A closed note recedes to muted, as it does today. An open note is amber.
- A section heading MUST NOT carry a leading glyph. The heading's words and tone carry its meaning.

## Boxes

A box is for code and for anything the human is editing. That is the location pane, the send-back and edit composers, the local start screen and the publish confirmation. Prose that the human reads but does not edit MUST NOT be boxed. It is a section.

The option picker is a box, since the human chooses in it (`specs/057-decision-choices`). It opens under a choice finding when the human accepts, tweaks or reinstates it. It holds one row per option: a cursor, the key, and the label cut to the row with the ellipsis, since the option section above shows it whole. It draws its own rows, because the other pickers pad a name column for action names that would leave a one-digit key far from its label. The recommended option is marked and the selection on the current pick or else the recommended option. `enter` picks the selected row and a digit picks that option at once. `esc` closes the picker and records nothing. Keys that pick are dropped for the settle window after the picker opens, so a repeated key cannot choose by accident. `t` opens the picker and then the note composer, and the decision records only when the note is saved.

The risk editor is a box, since the human edits in it (`specs/064-risk-editor`). `r` opens it under the findings on the overview, not in the finding detail, where `r` resolves a note. The overview's footer names `r risk` beside `tab summary` from 80 columns up. Narrower, help alone lists it, since the footer would need another row. It holds two fields: the tiers `high`, `medium`, `low`, `unknown` and `none`, each in its gauge's color and the picked one bold and bracketed as the label editor brackets a label, then a divider and the human's one-line reason. The top right names the field with the keys. `tab` moves between the fields, `left` and `right` move the tier, `enter` saves from either field, and `esc` closes it and records nothing. A save that changes the tier refuses without the human's reason, since the agent's reasons explain the agent's tier. A refusal leaves it open with what the human picked and typed. In the summary pane, the human's reason carries the `you` author chip that a note thread draws, or the bare word without color, in the context's label column. Reason text starts past that column, so an agent's reason cannot draw the mark.

The carry offer is a box, since the human chooses in it (`specs/067-review-carry-prompt`). It replaces the refusal's notice when publish refuses a captured commit that left the pull request's history. Its title is `Head moved`. It says, in the warn color, that the head moved from the captured commit to the live one, each by its first seven characters, and that the round cannot be published. Below that, it says what `y` does: carry the draft to the new head as the next round, keep each decision where the code under it is the same, bring back to decide an accepted finding whose code changed and any finding whose lines left the diff, and send nothing. A last line says that `n` keeps the round. A window too short for that drops the `n` line first, which the footer also names, then the blank rows, then shortens both sentences. `y` carries, and `n` or `esc` closes the box and records nothing. No other key answers it. While the carry runs, the screen is titled `Carry draft`, `ctrl+c` stops a carry that has not created its round and changes nothing, and every other key is dropped. A round the carry already created stays, and review shows it. A refused carry is a notice over the round review was on. A carry ends on the new round's list, under a notice that names the round's reference and the head and counts what to decide again, what moved and what to recheck. It also says that the pull request is closed when the old round was not captured closed.

A pane title MUST be drawn by a `style` helper. A screen MUST NOT style a pane title inline.

## Order

A finding's document has one order in both modes:

1. Title and meta.
2. `Withdrawn`, when the agent withdrew the finding.
3. The notice that the agent changed text the human wrote, when it did. It is one line in the note color with the note glyph, not a section, because it reports an event rather than holding anyone's words.
4. The location pane.
5. `Why`.
6. The proposed change: `Suggested fix`, `<applier> will`, or `A question for <applier>`. A choice finding shows its `<applier> will do one of these` lead and one section per option here instead, in key order. A suggested fix that sits beside a proposal, a question or options follows it as its own `Suggested fix` section.
7. `Impact`.
8. `References`.
9. `Lenses`: the reviewer's lenses, dimmed like the references, joined by the separator glyph and wrapped only between lenses (`specs/060-review-metadata`, owner 2026-12-01).
10. Notes.

- The meta under the title holds, in order: the severity pill, the blocking tag, the label, the confidence scale, the verified mark, and `general` for a finding with no location. An absent part leaves nothing, and the meta breaks only between parts.
- A missing section collapses. The rest keep their order.
- Importance MUST NOT move a section. Severity, the blocking mark and the list order already carry importance.
- `Withdrawn` is a state, not content. It sits above the evidence so the human judges the withdrawal before reinstating the finding. A finding that shows `Withdrawn` is muted throughout, including after the human excludes it.

## The location pane

The location pane has a maximum height: one third of the detail viewport, and at least eight code rows. A hunk taller than that shows a window of its code, so the proposed change stays near it. The window MUST open on the finding's first line with up to two lines of context above it. The anchored heading, when there is one, MUST stay whole above the window. The pane's bottom border MUST say how many lines are shown and that `f` shows all of them, and its scrollbar MUST mark where the window sits. The ordinary scroll keys move the document, never the window. The whole-file view is the way to the rest.

## The header

The header is one row, then one blank row, then the body.

| Run | Anatomy |
| :--- | :--- |
| Pull request | `badge  owner/repo#N  by @login  rN  title  [tag]  progress  N/M decided` |
| Local | `badge  [local · returns to X]  <repo> @ <branch> · <capture>  title  progress  N/M decided` |

- A pull request's reference is bold and underlined, and links to the pull request.
- `by @login` names the pull request's author as capture recorded it, with `by` in the overlay color. A bot keeps the login GitHub gives it, such as `dependabot[bot]`, and the viewer's own pull request names the viewer. A run captured with no author shows none, and so does the standalone confirmation. A local run MUST NOT show one.
- The round gives way first, then the author, before the title would keep fewer than 16 cells, or fewer than its own width when it is shorter. The round is bookkeeping, and the author changes how the human judges each finding. With a reference like `acme/widgets#42`, 124 and 100 columns show both beside a long title, and 80 columns shows the author but not the round. Below 80 columns the title and the bar are gone, and the round and then the author give way only to keep the tag and the count. The title then gives way, then the bar, and then the reference shortens in its middle.
- `[tag]` is the pull request's live state when it needs the human's eye (`PR merged`, `PR closed`, `head moved`, `state unknown`), bold in the warn color (spec 050). Like the count, it MUST NOT give way. A local run never shows one.
- The publish confirmation's top border carries what will be sent: the action, then the inline choice, then a tag for each of `PR merged` or `PR closed`, `head moved +N`, `recheck N` (assessments a carry flagged, `specs/065-carry-decisions`) and `edits in place` that applies, in the warn color. The confirmation opens scrolled past the blocks that explain them, so the action and the tags MUST NOT give way, and the inline choice does.
- A local run MUST NOT show its reference (`owner/repo:local#N`) in the header. Nothing in it is a link. `loupe list` and `loupe show` still name the run by its reference.
- `<repo>` is the repository name from the run's prefix, or the base name of its root when there is no prefix.
- `<capture>` summarizes what `loupe capture` took: `N files` for `--files`, `changes since <base>` for `--changed --base <base>`, `uncommitted changes` for `--changed` alone, and `no files` for `--no-files`.

The local header has three forms. It MUST draw the richest form that fits with room for up to 16 cells of the title:

| Form | Badge | Place | Progress bar |
| :--- | :--- | :--- | :--- |
| Full | `local · returns to X` | `<repo> @ <branch> · <capture>` | Shown |
| Medium | `local · X` | `<repo> @ <branch>` | Shown |
| Short | `local` | `<branch>`, or `<repo>` on a detached head | Dropped |

In the frames, 124 columns draws the full form, 100 the medium form and 80 the short form. The title then takes what is left and truncates. The bold `N/M decided` count MUST NOT give way.
