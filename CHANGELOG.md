# Changelog

## [0.29.1](https://github.com/secondshift-labs/loupe/compare/v0.29.0...v0.29.1) (2026-12-12)


### Bug Fixes

* **cli:** name mise's command for a loupe under mise ([#189](https://github.com/secondshift-labs/loupe/issues/189)) ([813b2bc](https://github.com/secondshift-labs/loupe/commit/813b2bc0dd47a31759b80f8662649833683f8db3))

## [0.29.0](https://github.com/secondshift-labs/loupe/compare/v0.28.1...v0.29.0) (2026-12-11)


### ⚠ BREAKING CHANGES

* **draft:** `loupe summary` refuses `risk.tier` `"not-high"`. A reviewer MUST send `"low"` instead.

### Features

* **capture:** carry decisions across a rewritten head ([#183](https://github.com/secondshift-labs/loupe/issues/183)) ([2793ca1](https://github.com/secondshift-labs/loupe/commit/2793ca16bb6d48694707adde4c867afc0fcfbd7e))
* **draft:** keep the risk the human set from an agent's summary call ([#187](https://github.com/secondshift-labs/loupe/issues/187)) ([3ca19f0](https://github.com/secondshift-labs/loupe/commit/3ca19f0f7c303a07acb65721259166bd4ecf8aee))
* **draft:** replace not-high with the low and medium risk tiers ([#182](https://github.com/secondshift-labs/loupe/issues/182)) ([ece6730](https://github.com/secondshift-labs/loupe/commit/ece6730bd6cc8f5cda3bb9a7fdc220a50060e073))
* **review:** close the published screen after a countdown ([#177](https://github.com/secondshift-labs/loupe/issues/177)) ([3fff1c8](https://github.com/secondshift-labs/loupe/commit/3fff1c865e58c7470012d9f2db67bb1904d55946))
* **tui:** edit the risk verdict in loupe review ([#181](https://github.com/secondshift-labs/loupe/issues/181)) ([a78cb14](https://github.com/secondshift-labs/loupe/commit/a78cb14d0668d5a97462bba6853d1e3d4a543c6b))


### Bug Fixes

* address the first round of deep review findings ([#184](https://github.com/secondshift-labs/loupe/issues/184)) ([95829a7](https://github.com/secondshift-labs/loupe/commit/95829a750ceb7e0edde3e8f0d1d6b192c3bcd102))
* **deps:** bump Go to 1.27.5 and x/net to v0.64.0 ([#186](https://github.com/secondshift-labs/loupe/issues/186)) ([036f66f](https://github.com/secondshift-labs/loupe/commit/036f66fce6df14ee2a0de3cbf7e3a29797584c5f))

## [0.28.1](https://github.com/secondshift-labs/loupe/compare/v0.28.0...v0.28.1) (2026-12-08)


### Bug Fixes

* **update:** say loupe is up to date, not updated to its own version ([#173](https://github.com/secondshift-labs/loupe/issues/173)) ([c077b4a](https://github.com/secondshift-labs/loupe/commit/c077b4ac4dfc50034abf6f1f57f5ecbb8c10d67f))

## [0.28.0](https://github.com/secondshift-labs/loupe/compare/v0.27.0...v0.28.0) (2026-12-07)


### Features

* **plugin:** add session start hooks to the claude code plugin ([#169](https://github.com/secondshift-labs/loupe/issues/169)) ([7fa7aef](https://github.com/secondshift-labs/loupe/commit/7fa7aef89e7494a0cfa73eff2aaca268126a1814))
* **update:** update loupe in the background after a daily lookup ([#170](https://github.com/secondshift-labs/loupe/issues/170)) ([9930d9a](https://github.com/secondshift-labs/loupe/commit/9930d9a4e6c2901f8108f84d0556d169c0aac653))

## [0.27.0](https://github.com/secondshift-labs/loupe/compare/v0.26.0...v0.27.0) (2026-12-02)


### Features

* carry a reviewer's lenses on each finding ([#164](https://github.com/secondshift-labs/loupe/issues/164)) ([63db702](https://github.com/secondshift-labs/loupe/commit/63db70221a2160f3b79470a3cd51d15a02005738))
* **install:** install the loupe skills into antigravity ([#168](https://github.com/secondshift-labs/loupe/issues/168)) ([d127613](https://github.com/secondshift-labs/loupe/commit/d127613915c05a870852dbfb6745305cbbe3b11b))
* show the review's risk and lenses on the published review ([#165](https://github.com/secondshift-labs/loupe/issues/165)) ([f5d4811](https://github.com/secondshift-labs/loupe/commit/f5d4811951e85a550128ee12890427e6a8578c26))

## [0.26.0](https://github.com/secondshift-labs/loupe/compare/v0.25.2...v0.26.0) (2026-11-20)


### Features

* **tui:** show the pull request author in the review header ([#159](https://github.com/secondshift-labs/loupe/issues/159)) ([3ab7efc](https://github.com/secondshift-labs/loupe/commit/3ab7efcb1e6516950d9b876c1ee0a64f5e762790))
* **tui:** start the publish step on the agent's recommended verdict ([#161](https://github.com/secondshift-labs/loupe/issues/161)) ([ff485bb](https://github.com/secondshift-labs/loupe/commit/ff485bbd2bdefd29b8787e757bd2efeb534b26a0))

## [0.25.2](https://github.com/secondshift-labs/loupe/compare/v0.25.1...v0.25.2) (2026-11-17)


### Bug Fixes

* **ci:** hold the starter's lock from capture through publish ([#153](https://github.com/secondshift-labs/loupe/issues/153)) ([f73bc2a](https://github.com/secondshift-labs/loupe/commit/f73bc2ae71b642b0ddb15e6727945282640fdca3))

## [0.25.1](https://github.com/secondshift-labs/loupe/compare/v0.25.0...v0.25.1) (2026-11-16)


### Bug Fixes

* **capture:** pass the reviewing model to loupe capture ([#151](https://github.com/secondshift-labs/loupe/issues/151)) ([d0dea85](https://github.com/secondshift-labs/loupe/commit/d0dea85ee2ea21632d9acb04b173ad15e9bce479))

## [0.25.0](https://github.com/secondshift-labs/loupe/compare/v0.24.2...v0.25.0) (2026-11-16)


### Features

* ship ci/capture, ci/save and publish.yml for any reviewer ([#149](https://github.com/secondshift-labs/loupe/issues/149)) ([9fb8652](https://github.com/secondshift-labs/loupe/commit/9fb8652bde4e0c3b8fc941b2d35277ec9b581a8a))

## [0.24.2](https://github.com/secondshift-labs/loupe/compare/v0.24.1...v0.24.2) (2026-11-13)


### Bug Fixes

* **deps:** bump the go-modules group with 3 updates ([#140](https://github.com/secondshift-labs/loupe/issues/140)) ([4fbbce3](https://github.com/secondshift-labs/loupe/commit/4fbbce3c8e2583829b66573e18b4b6c094f1a602))

## [0.24.1](https://github.com/secondshift-labs/loupe/compare/v0.24.0...v0.24.1) (2026-11-12)


### Bug Fixes

* move loupe to secondshift-labs ([#142](https://github.com/secondshift-labs/loupe/issues/142)) ([74b1b11](https://github.com/secondshift-labs/loupe/commit/74b1b11239ad79b32e150ea8f69a43ef98f46342))

## [0.24.0](https://github.com/eriksaulnier/loupe/compare/v0.23.0...v0.24.0) (2026-11-12)


### Features

* let a local-run finding carry options the human picks from ([#137](https://github.com/eriksaulnier/loupe/issues/137)) ([091014d](https://github.com/eriksaulnier/loupe/commit/091014dc7f9ceb0303e0facded20a49a60ed028d))


### Bug Fixes

* **github:** retry reads on gateway errors, refuse when they persist ([#138](https://github.com/eriksaulnier/loupe/issues/138)) ([aa7cd57](https://github.com/eriksaulnier/loupe/commit/aa7cd574e38de1257da0d572580b9d774f78a26f))

## [0.23.0](https://github.com/eriksaulnier/loupe/compare/v0.22.1...v0.23.0) (2026-11-11)


### Features

* **publish:** approve a pull request whose head moved after capture ([#133](https://github.com/eriksaulnier/loupe/issues/133)) ([8012d17](https://github.com/eriksaulnier/loupe/commit/8012d17c3f9b8332bcd62f7ad6207df096c36ede))


### Bug Fixes

* **deps:** build with go 1.26.11 ([#134](https://github.com/eriksaulnier/loupe/issues/134)) ([de56807](https://github.com/eriksaulnier/loupe/commit/de568075ffb68246517f0f9ffa2cf8fb7c2c4c61))

## [0.22.1](https://github.com/eriksaulnier/loupe/compare/v0.22.0...v0.22.1) (2026-11-07)


### Bug Fixes

* **edit:** check --expect-version against the edited finding only ([#129](https://github.com/eriksaulnier/loupe/issues/129)) ([c006b45](https://github.com/eriksaulnier/loupe/commit/c006b45d3de09bc846f62ec12974589794dae4a5))

## [0.22.0](https://github.com/eriksaulnier/loupe/compare/v0.21.0...v0.22.0) (2026-11-07)


### Features

* **cli:** capture local work with --changed, --files and --no-files ([#112](https://github.com/eriksaulnier/loupe/issues/112)) ([66f8e82](https://github.com/eriksaulnier/loupe/commit/66f8e82eb2882475b2c041247e167ef26e3dd603))
* **cli:** return a local run's decisions to the agent ([#113](https://github.com/eriksaulnier/loupe/issues/113)) ([13ba359](https://github.com/eriksaulnier/loupe/commit/13ba359fc9f0b99f7adb5d864f3036cdd77989a2))
* **install:** manage agent plugins and add update and uninstall ([#127](https://github.com/eriksaulnier/loupe/issues/127)) ([1f64a22](https://github.com/eriksaulnier/loupe/commit/1f64a22451fcb6b96d8e27a4b5e7e6a2cd83efcc))
* **mode:** add local runs, draft schema 5 and the mode package ([#111](https://github.com/eriksaulnier/loupe/issues/111)) ([1d53efb](https://github.com/eriksaulnier/loupe/commit/1d53efbe5b8b7d51614573d909257e4f270680f3))
* **plugin:** add the human-decide skill for local runs ([#115](https://github.com/eriksaulnier/loupe/issues/115)) ([abd3587](https://github.com/eriksaulnier/loupe/commit/abd358785c69ade691ef6bd5fedfc9f284cc5b18))
* **tui:** decide local runs in apply mode ([#114](https://github.com/eriksaulnier/loupe/issues/114)) ([5be002b](https://github.com/eriksaulnier/loupe/commit/5be002b7d0722ad1234ed3e32d2bc2324b6899f9))
* **tui:** make keys case-insensitive and cancel only on purpose ([#125](https://github.com/eriksaulnier/loupe/issues/125)) ([16c13ba](https://github.com/eriksaulnier/loupe/commit/16c13ba397ffe2a2d1f458a82d08e4f3139019f2))
* **tui:** one design language for findings and a local header ([#119](https://github.com/eriksaulnier/loupe/issues/119)) ([684bd5f](https://github.com/eriksaulnier/loupe/commit/684bd5fae5cd314e707465ba264531fccf451768))
* **tui:** polish apply mode with a start screen and closing note ([#116](https://github.com/eriksaulnier/loupe/issues/116)) ([b40af61](https://github.com/eriksaulnier/loupe/commit/b40af618ec884cc869d879615acf4cbb4a331e97))


### Bug Fixes

* **capture:** keep untouched LFS files in --changed ([#122](https://github.com/eriksaulnier/loupe/issues/122)) ([86182bf](https://github.com/eriksaulnier/loupe/commit/86182bfaff81be8a77b7d1040871aba877329c99))
* name the finding behind an open note that blocks readiness ([#126](https://github.com/eriksaulnier/loupe/issues/126)) ([472bcdb](https://github.com/eriksaulnier/loupe/commit/472bcdb5ff0e9b9e4ecfbbadcf1fae800eb105ad))
* **tui:** hide the cursor again on each poll ([#124](https://github.com/eriksaulnier/loupe/issues/124)) ([0ebbe4a](https://github.com/eriksaulnier/loupe/commit/0ebbe4aad4ab98a2cd7c284b92f0d2c2f4b4185a))

## [0.21.0](https://github.com/eriksaulnier/loupe/compare/v0.20.0...v0.21.0) (2026-11-04)


### Features

* **review:** warn when the pull request merges, closes or moves ([#118](https://github.com/eriksaulnier/loupe/issues/118)) ([5def4d9](https://github.com/eriksaulnier/loupe/commit/5def4d9decb6098c84eb8ff2cc1708158f879286))


### Bug Fixes

* **render:** drop the compare link when a round re-reviews its commit ([#108](https://github.com/eriksaulnier/loupe/issues/108)) ([159830d](https://github.com/eriksaulnier/loupe/commit/159830d391fd151b07bb2745d62026fce48c24c8))

## [0.20.0](https://github.com/eriksaulnier/loupe/compare/v0.19.0...v0.20.0) (2026-11-02)


### Features

* **capture:** warn when a newer loupe release exists ([#105](https://github.com/eriksaulnier/loupe/issues/105)) ([10b8090](https://github.com/eriksaulnier/loupe/commit/10b8090a2092274f0159f32c527456479e46fdf0))
* **install:** add a curl install script ([#100](https://github.com/eriksaulnier/loupe/issues/100)) ([99fe624](https://github.com/eriksaulnier/loupe/commit/99fe6247de9f3163a057f3831095ff7405361566))

## [0.19.0](https://github.com/eriksaulnier/loupe/compare/v0.18.0...v0.19.0) (2026-10-30)


### Features

* **tui:** brand the header in amber and tidy the list, notes and diff ([#98](https://github.com/eriksaulnier/loupe/issues/98)) ([db38337](https://github.com/eriksaulnier/loupe/commit/db383379ae06ca60046d575e899366bb58d46416))

## [0.18.0](https://github.com/eriksaulnier/loupe/compare/v0.17.0...v0.18.0) (2026-10-30)


### ⚠ BREAKING CHANGES

* record why the agent withdrew a finding ([#92](https://github.com/eriksaulnier/loupe/issues/92))
* anchor a finding to a Markdown heading ([#91](https://github.com/eriksaulnier/loupe/issues/91))

### Features

* anchor a finding to a Markdown heading ([#91](https://github.com/eriksaulnier/loupe/issues/91)) ([e8c4794](https://github.com/eriksaulnier/loupe/commit/e8c479441c0f38ceb30979f5e6ab5285b6f7fe13))
* **cli:** add loupe stats ([#90](https://github.com/eriksaulnier/loupe/issues/90)) ([7f2a0d9](https://github.com/eriksaulnier/loupe/commit/7f2a0d9adb7fa55b2ce98403dce96a28514040c5))
* **cli:** capture a closed pull request with --allow-closed ([#85](https://github.com/eriksaulnier/loupe/issues/85)) ([47921c7](https://github.com/eriksaulnier/loupe/commit/47921c750b1a2c68a636ab26901f44d4182bca85))
* **pane:** open review in tmux, iTerm2 and Ghostty panes ([#89](https://github.com/eriksaulnier/loupe/issues/89)) ([3063063](https://github.com/eriksaulnier/loupe/commit/306306346d88453ab4b4d78935213fe3f0805926))
* record why the agent withdrew a finding ([#92](https://github.com/eriksaulnier/loupe/issues/92)) ([60d30df](https://github.com/eriksaulnier/loupe/commit/60d30df420655325a59308eb9057dda5e5510f63))
* refuse finding ids in published text ([#88](https://github.com/eriksaulnier/loupe/issues/88)) ([6a74dc1](https://github.com/eriksaulnier/loupe/commit/6a74dc1bb2b1a4844367923481a9a48940aa1f91))
* **tui:** let the human rewrite a finding ([#93](https://github.com/eriksaulnier/loupe/issues/93)) ([551a4a6](https://github.com/eriksaulnier/loupe/commit/551a4a65a4aa028504fea0edd218d79219442dc3))
* **tui:** polish the review screen from release testing ([#94](https://github.com/eriksaulnier/loupe/issues/94)) ([012821e](https://github.com/eriksaulnier/loupe/commit/012821e56c3bf0e5766d3ffcc836009c8a7dbd31))
* **tui:** redesign the review interface with titled panes ([#87](https://github.com/eriksaulnier/loupe/issues/87)) ([80b70bb](https://github.com/eriksaulnier/loupe/commit/80b70bb0265f28eb493debbc990c4282c05937cd))

## [0.17.0](https://github.com/eriksaulnier/loupe/compare/v0.16.1...v0.17.0) (2026-10-23)


### ⚠ BREAKING CHANGES

* **cli:** remove plain mode and --plain ([#79](https://github.com/eriksaulnier/loupe/issues/79))

### Features

* **cli:** remove plain mode and --plain ([#79](https://github.com/eriksaulnier/loupe/issues/79)) ([7888aeb](https://github.com/eriksaulnier/loupe/commit/7888aeb0e8ace911b3d167dce4b00ff55b5adf89))
* refuse a second review pane, show too-small and published screens ([#80](https://github.com/eriksaulnier/loupe/issues/80)) ([e127880](https://github.com/eriksaulnier/loupe/commit/e127880950cbd6a0b27c91ed4c1dd11e35a8a6fc))

## [0.16.1](https://github.com/eriksaulnier/loupe/compare/v0.16.0...v0.16.1) (2026-10-20)


### Bug Fixes

* **tui:** keep views readable when the window resizes or narrows ([#76](https://github.com/eriksaulnier/loupe/issues/76)) ([33a6171](https://github.com/eriksaulnier/loupe/commit/33a6171fd856cceae91bc29b9ddf03e64d2d55b5))
* **tui:** re-read the draft on every tick, not only while a note awaits ([#77](https://github.com/eriksaulnier/loupe/issues/77)) ([8d4606a](https://github.com/eriksaulnier/loupe/commit/8d4606ab096f9205f0c6a1e8d96a62152798f020))

## [0.16.0](https://github.com/eriksaulnier/loupe/compare/v0.15.0...v0.16.0) (2026-09-29)


### Features

* **render:** show and count findings carried open from earlier rounds ([#73](https://github.com/eriksaulnier/loupe/issues/73)) ([7431efb](https://github.com/eriksaulnier/loupe/commit/7431efb30194179ca467df5b021ef8280031791a))

## [0.15.0](https://github.com/eriksaulnier/loupe/compare/v0.14.0...v0.15.0) (2026-09-28)


### Features

* **publish:** never publish a review without its findings record ([#69](https://github.com/eriksaulnier/loupe/issues/69)) ([0ed2292](https://github.com/eriksaulnier/loupe/commit/0ed2292fb3ee503e46ccf04a6c12f40bf6626cd6))


### Bug Fixes

* **publish:** read a moved head from the pull request's commits ([#70](https://github.com/eriksaulnier/loupe/issues/70)) ([8de6915](https://github.com/eriksaulnier/loupe/commit/8de6915e71b1f08ab1e74347b939a47940d66db6))

## [0.14.0](https://github.com/eriksaulnier/loupe/compare/v0.13.0...v0.14.0) (2026-09-26)


### Features

* **cli:** carry open findings across review rounds ([#56](https://github.com/eriksaulnier/loupe/issues/56)) ([5b1100e](https://github.com/eriksaulnier/loupe/commit/5b1100eb7f30315376e802739f20d44c05511b50))
* **publish:** add --note for unattended sticky rounds ([#57](https://github.com/eriksaulnier/loupe/issues/57)) ([09506a2](https://github.com/eriksaulnier/loupe/commit/09506a2ad26e0039663a971e3b708eb0617784a0))
* **render:** anchor each round of a sticky review in data ([#65](https://github.com/eriksaulnier/loupe/issues/65)) ([a60eefe](https://github.com/eriksaulnier/loupe/commit/a60eefefbb24f8fae5fef45a7cb6907e307bfcf2))
* **render:** write the sticky round note as a quote ([#66](https://github.com/eriksaulnier/loupe/issues/66)) ([f3b78ef](https://github.com/eriksaulnier/loupe/commit/f3b78efb08b697989bb9894528d1bbdfe97df6b8))
* **run:** accept every schema up to the reader's own ([#64](https://github.com/eriksaulnier/loupe/issues/64)) ([b5233dd](https://github.com/eriksaulnier/loupe/commit/b5233dd65f7725c67ad26d828007e5396d6d9f78))

## [0.13.0](https://github.com/eriksaulnier/loupe/compare/v0.12.0...v0.13.0) (2026-09-25)


### Features

* **cli:** read other reviewers' feedback at capture ([#53](https://github.com/eriksaulnier/loupe/issues/53)) ([df45f75](https://github.com/eriksaulnier/loupe/commit/df45f753be17a1cea1bae4b70c2618a46733ed26))
* **render:** quote each collapsed sticky round ([#54](https://github.com/eriksaulnier/loupe/issues/54)) ([2705fa8](https://github.com/eriksaulnier/loupe/commit/2705fa859b44df565f1c39fdc87b0789e2e351fb))

## [0.12.0](https://github.com/eriksaulnier/loupe/compare/v0.11.0...v0.12.0) (2026-09-25)


### Features

* **capture:** read the previous round back from GitHub ([#48](https://github.com/eriksaulnier/loupe/issues/48)) ([01e2e92](https://github.com/eriksaulnier/loupe/commit/01e2e928f92447fa0e6e596a39703eda95fb0e50))
* **render:** keep each sticky round's footer with the round ([#50](https://github.com/eriksaulnier/loupe/issues/50)) ([e34b76c](https://github.com/eriksaulnier/loupe/commit/e34b76ce4fc1550bdf45784dd3e7e947e6bfa68e))
* **render:** polish sticky rounds and link the footer's commit ([#52](https://github.com/eriksaulnier/loupe/issues/52)) ([b55ae60](https://github.com/eriksaulnier/loupe/commit/b55ae60ad10cbfe767001ea805ee0324a3ab9e12))


### Bug Fixes

* **render:** refuse a sticky round whose disclosures do not balance ([#46](https://github.com/eriksaulnier/loupe/issues/46)) ([a11247e](https://github.com/eriksaulnier/loupe/commit/a11247ec408b090fc0f53881564ddf7c6634fbf4))

## [0.11.0](https://github.com/eriksaulnier/loupe/compare/v0.10.0...v0.11.0) (2026-09-25)


### Features

* **action:** add a composite action that installs loupe ([#41](https://github.com/eriksaulnier/loupe/issues/41)) ([c689a20](https://github.com/eriksaulnier/loupe/commit/c689a20125b8f4cbc8d87170248aaf77c5ac7b7d))
* **publish:** default --inline to none ([#42](https://github.com/eriksaulnier/loupe/issues/42)) ([47e9f90](https://github.com/eriksaulnier/loupe/commit/47e9f90e76ccb8f83609b9eccd88fdff83173afe))
* **publish:** edit one sticky review per pull request with --sticky ([#43](https://github.com/eriksaulnier/loupe/issues/43)) ([4c4ab73](https://github.com/eriksaulnier/loupe/commit/4c4ab73f289ff2f831b28e87947df2bac996fc32))
* **render:** carry human-gate counts in loupe-meta ([#33](https://github.com/eriksaulnier/loupe/issues/33)) ([d83f809](https://github.com/eriksaulnier/loupe/commit/d83f809ef5fac0fd7dad844f5394e4206d6f5b18))
* **render:** show the captured model in the review footer ([#40](https://github.com/eriksaulnier/loupe/issues/40)) ([77a88f1](https://github.com/eriksaulnier/loupe/commit/77a88f17f068004121a5f8076379656cc0b8a10f))
* **tui:** let p publish from the final confirmation ([#39](https://github.com/eriksaulnier/loupe/issues/39)) ([140e9ef](https://github.com/eriksaulnier/loupe/commit/140e9ef7004019f7ef39ad82a0de729573887bf2))


### Bug Fixes

* **handoff:** never switch the Orca view to the review split ([#38](https://github.com/eriksaulnier/loupe/issues/38)) ([c8748b1](https://github.com/eriksaulnier/loupe/commit/c8748b1688ebb6fa622a6eee8cc15dcf41766f8c))

## [0.10.0](https://github.com/eriksaulnier/loupe/compare/v0.9.0...v0.10.0) (2026-09-23)


### Features

* **render:** publish two sections with pill rows and readable findings ([#29](https://github.com/eriksaulnier/loupe/issues/29)) ([ee4b0a9](https://github.com/eriksaulnier/loupe/commit/ee4b0a9c9f0e893e45efb1093cf9391c58403e84))

## [0.9.0](https://github.com/eriksaulnier/loupe/compare/v0.8.0...v0.9.0) (2026-09-22)


### Features

* **cli:** name the run directory, publisher and every bad batch entry ([#23](https://github.com/eriksaulnier/loupe/issues/23)) ([c05b0b5](https://github.com/eriksaulnier/loupe/commit/c05b0b58c2486fc241b29ca828b417b1db900010))
* **handoff:** open review in an Orca split behind a pane host seam ([#26](https://github.com/eriksaulnier/loupe/issues/26)) ([529027a](https://github.com/eriksaulnier/loupe/commit/529027aa68929997efaad020e1b1eb54f35ba8e7))
* **handoff:** switch to the new pane only from an active Orca tab ([#27](https://github.com/eriksaulnier/loupe/issues/27)) ([357b6fc](https://github.com/eriksaulnier/loupe/commit/357b6fc81d4595dc9aeb7fe7f412e780ba408bf0))
* **review:** hand send-backs to the agent while review stays open ([#25](https://github.com/eriksaulnier/loupe/issues/25)) ([e538eb8](https://github.com/eriksaulnier/loupe/commit/e538eb811cff0419784df857afdd1b8b4c96aeab))
* **tui:** frame send-back notes and show note threads as conversations ([#24](https://github.com/eriksaulnier/loupe/issues/24)) ([55c8bc7](https://github.com/eriksaulnier/loupe/commit/55c8bc753c0fad4247cd2230a6dfc03d618aeacf))


### Bug Fixes

* **render:** render code spans in finding titles ([#21](https://github.com/eriksaulnier/loupe/issues/21)) ([259ed67](https://github.com/eriksaulnier/loupe/commit/259ed67edb99977f1380b52d62004ae39a6a9c6c))

## [0.8.0](https://github.com/eriksaulnier/loupe/compare/v0.7.0...v0.8.0) (2026-09-18)


### Features

* **publish:** let the human write the review's opening ([#19](https://github.com/eriksaulnier/loupe/issues/19)) ([cde9bb6](https://github.com/eriksaulnier/loupe/commit/cde9bb607a69d9c02bbbf8ee6d54128e3dc01ad8))
* show severity and order every surface by it ([#18](https://github.com/eriksaulnier/loupe/issues/18)) ([8561907](https://github.com/eriksaulnier/loupe/commit/85619078485ded5416994bd83450b876a45280dd))
* **tui:** reinstate a withdrawn finding from review ([#13](https://github.com/eriksaulnier/loupe/issues/13)) ([fcd0b12](https://github.com/eriksaulnier/loupe/commit/fcd0b1216911abf00ae0932b493323dbb99f3bf5))

## [0.7.0](https://github.com/eriksaulnier/loupe/compare/v0.6.0...v0.7.0) (2026-09-17)


### Features

* **cli:** add loupe show --diff ([#6](https://github.com/eriksaulnier/loupe/issues/6)) ([c8c2635](https://github.com/eriksaulnier/loupe/commit/c8c2635379a4c9edd921c5a146372e66ee90dc42))

## [0.6.0](https://github.com/eriksaulnier/loupe/compare/v0.5.0...v0.6.0) (2026-09-16)


### Features

* a footer for the people reading the review ([d80d6e7](https://github.com/eriksaulnier/loupe/commit/d80d6e763b42dbf6b9a6795e0fc4acf24a9d19da))
* add impact, verified, references and the reviewer's model ([9a048ff](https://github.com/eriksaulnier/loupe/commit/9a048ff03a0ae068b72d5b9ce4807d57e917d9bb))
* publish unattended for any review pipeline ([32b676a](https://github.com/eriksaulnier/loupe/commit/32b676aef39c26c8ca187cbaffd16081f27ac5b3))
* **review:** ask for a round with a label ([e7cb8d2](https://github.com/eriksaulnier/loupe/commit/e7cb8d2f92607b1d686cbbe2f4d39376f1e029f7))

## [0.5.0](https://github.com/eriksaulnier/loupe/compare/v0.4.0...v0.5.0) (2026-09-15)


### Features

* add loupe handoff and ship the plugin to codex and pi ([36bbb02](https://github.com/eriksaulnier/loupe/commit/36bbb020124b30352213761e6cbb744bf7a46825))
* **render:** drop the blocking callout and body finding dots ([9533218](https://github.com/eriksaulnier/loupe/commit/953321802154501e485e89a7cbeec46a9a65beed))
* **tui:** edit a finding's label and blocking in review ([03964b6](https://github.com/eriksaulnier/loupe/commit/03964b68efbfa31ebe95978a274666c303e364ad))


### Bug Fixes

* **tui:** drop keys typed as review opens ([3c157b5](https://github.com/eriksaulnier/loupe/commit/3c157b581359ae10432ffd1dfca02b14f4f28d48))
* **tui:** wrap the footer to two lines before dropping hints ([dc3f7b0](https://github.com/eriksaulnier/loupe/commit/dc3f7b05b3172bb67cadd1d3a44e8e26bf930506))

## [0.4.0](https://github.com/eriksaulnier/loupe/compare/v0.3.0...v0.4.0) (2026-09-15)


### Features

* **plugin:** open loupe review in a herdr split ([b95b13a](https://github.com/eriksaulnier/loupe/commit/b95b13a854277706d0dcc553b8cf926043b58176))
* **render:** lead each section heading with its chip's dot ([d15c1cd](https://github.com/eriksaulnier/loupe/commit/d15c1cde8855950caccf536a3aa7592c23c3a966))
* **tui:** close each header block with a dim rule ([2bf78af](https://github.com/eriksaulnier/loupe/commit/2bf78afc58729857901c30e09e4c5fc1f0810bb0))
* **tui:** flatten the review interface and lead with arrow keys ([49288cf](https://github.com/eriksaulnier/loupe/commit/49288cf15d9ace8be215392a23e64b7e87fb50d6))


### Bug Fixes

* **tui:** wrap finding bodies with glamour v2 and mark open notes ([050971e](https://github.com/eriksaulnier/loupe/commit/050971e7e37546dc57b01dc58d71553b142de8a8))

## [0.3.0](https://github.com/eriksaulnier/loupe/compare/v0.2.0...v0.3.0) (2026-09-14)


### Features

* **capture:** record an optional source in the footer and loupe-meta ([f0b4e84](https://github.com/eriksaulnier/loupe/commit/f0b4e84eb37aed6414d3f675892b4befb2a1be57))
* **publish:** publish at the captured head when the head moved forward ([cad8f41](https://github.com/eriksaulnier/loupe/commit/cad8f419881a1072291c518988116feba4f83936))
* **render:** recolor issue and suggestion dots ([97c640f](https://github.com/eriksaulnier/loupe/commit/97c640fcd6de616095666fde7bf678273617e6a4))
* **render:** show the callout only when findings block ([cbfe2a3](https://github.com/eriksaulnier/loupe/commit/cbfe2a3013ee7dcccf279bf3a5b4742eff817ef2))


### Bug Fixes

* **publish:** correct the moved-head publish against live GitHub ([6b2a129](https://github.com/eriksaulnier/loupe/commit/6b2a129cb9eee176c22a8f9d5fe620fc7f835e0d))
* **publish:** drop the capture round from the published report ([626fe4b](https://github.com/eriksaulnier/loupe/commit/626fe4b24c104fc152b7ce67ed34425f31fd4fb2))
* **publish:** number the published round by publications ([3195a84](https://github.com/eriksaulnier/loupe/commit/3195a84af3a1c827cd5ca0c2d75e2d0692366d4f))

## [0.2.0](https://github.com/eriksaulnier/loupe/compare/v0.1.0...v0.2.0) (2026-09-14)


### Features

* **wait:** block until the human hands notes back or publishes ([9f01cd3](https://github.com/eriksaulnier/loupe/commit/9f01cd3c09ed4e297ce6059e3b9e2de3e8f9754d))

## 0.1.0 (2026-09-14)


### Features

* **cli:** icons on one-shot output and the LOUPE_ICONS override ([a04db16](https://github.com/eriksaulnier/loupe/commit/a04db1654279f6438ab2d43385c6de8ee55197df))
* **style:** nerd icon tier, catppuccin palette and powerline band ([92c31cd](https://github.com/eriksaulnier/loupe/commit/92c31cd2f28eea1b57e2703c666bc0e654c9871f))


### Bug Fixes

* **tui:** keep wrap indents out of the collapsed summary ([893a886](https://github.com/eriksaulnier/loupe/commit/893a8864b24913ebf76e49155ddb70b752284bf2))
* **tui:** size the file-diff band by the brand's real width ([8b85566](https://github.com/eriksaulnier/loupe/commit/8b85566f3f77a1caba94a0dba4cf70be4c4f0679))
