package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/secondshift-labs/loupe/internal/diff"
	"github.com/secondshift-labs/loupe/internal/draft"
	"github.com/secondshift-labs/loupe/internal/github"
	"github.com/secondshift-labs/loupe/internal/gitx"
	"github.com/secondshift-labs/loupe/internal/local"
	"github.com/secondshift-labs/loupe/internal/publish"
	"github.com/secondshift-labs/loupe/internal/refusal"
	"github.com/secondshift-labs/loupe/internal/run"
	"github.com/secondshift-labs/loupe/internal/updatecheck"
)

// WarnUpdateAvailable is the warning code a capture result carries when a newer loupe release exists.
const WarnUpdateAvailable = "update-available"

const captureHelp = `Capture a GitHub pull request into a new review round.

Resolves the pull request through the GitHub API, verifies that the clone's origin is the
pull request's repository, fetches base and head into private refs under refs/loupe/,
stores the diff and its SHA-256, and creates an empty draft. The working files, index,
current branch and every other ref of the clone are left untouched.

It also finds the round loupe show --previous will list. An earlier local round with a
receipt from the same publisher wins. Without one, capture reads the publisher's newest
loupe review on the pull request back from GitHub, the viewer's own, or with an App token
a [bot]'s whose source name matches --source, and stores its findings in the run, so loupe
show --previous answers offline. A review that cannot be read back, or a listing that fails,
is stored as a reason instead, marked unreadable. That never refuses the capture, except a
--carry that keeps assessments of that round's findings.

It also reads everyone else's feedback on the pull request for loupe show --comments:
submitted reviews, inline review threads and top-level comments, every page of each. It
leaves out loupe's own reviews for this source: a loupe review whose source name, version
aside, matches --source and whose author is the viewer, or with an App token a [bot]. A
listing that fails is stored as a reason, never as empty lists.

A closed pull request, merged or not, is refused with pr unless --allow-closed is given.
With it, capture runs as for an open one. target.prState records the state GitHub
reported, open or closed, so a reader can tell a closed pull request's run apart.

--carry starts the new round with the newest round's draft instead of an empty one, for a
head the author rewrote, as a rebase does. That round must be unpublished. A finding keeps
its decision when the diff hunk under it holds the same lines at the new head, and its lines
move with that hunk. An acceptance on code that changed is dropped, so the human decides
again; an exclusion stays. A finding whose lines left the diff becomes a general finding,
with no decision. A general finding keeps its decision only when the whole diff is the same.
The result's carried lists the moved findings and, under redecide, each finding to decide
again with why: changed, gone or diff-changed, and for changed and gone, was, where it
pointed. A changed finding keeps that line number, so check that it still sits on its code.

The clone is --repo, or the working directory.

At most once a day, any loupe command looks up loupe's latest release once its own work is
done. When the release it found is newer than this build, capture warns on stderr and lists
update-available in the result's warnings. LOUPE_NO_UPDATE_CHECK=1 turns this off.

Result (--json):
  {"loupe": 1, "ok": true, "command": "capture", "run": "owner/repo#123@1",
   "dir": "/path/to/run", "version": 0,
   "target": {"schema": 3, "owner": "owner", "repo": "repo", "number": 123,
              "url": "https://github.com/owner/repo/pull/123", "title": "...", "author": "...",
              "viewer": "...", "baseSha": "...", "headSha": "...", "round": 1,
              "capturedAt": "2026-09-13T12:00:00Z", "clonePath": "/path/to/clone",
              "baseRef": "refs/loupe/owner/repo/123/1/base", "headRef": "refs/loupe/owner/repo/123/1/head",
              "mergeBaseSha": "...", "diffSha256": "...", "source": "my-reviewer@1.0.0",
              "model": "anthropic/claude-sonnet-5", "prState": "open"},
   "refs": {"base": "refs/loupe/owner/repo/123/1/base", "head": "refs/loupe/owner/repo/123/1/head"},
   "cleanup": ["git -C /path/to/clone update-ref -d refs/loupe/owner/repo/123/1/base",
               "git -C /path/to/clone update-ref -d refs/loupe/owner/repo/123/1/head"],
   "next": ["loupe add --run owner/repo#123@1 --from <file> --json",
            "loupe summary --run owner/repo#123@1 --from <file> --expect-findings <n> --json",
            "then the human runs: loupe review owner/repo#123@1"],
   "previous": {"from": "github", "round": 1, "head": "...",
                "reviewUrl": "https://github.com/owner/repo/pull/123#pullrequestreview-123", "findingCount": 2},
   "comments": {"read": true, "reviews": 2, "threads": 1, "comments": 3}}
  target.previousRound is present from round 2 on; target.source only when --source was given, and target.model only
  when --model was, or when --carry took them from the round it copied. previous.from is receipt (with round),
  github (with round, reviewUrl and findingCount) or none (with reason, and unreadable: true when a loupe review
  exists but cannot be read back, or the reviews could not be listed). previous.head, the commit the previous round
  reviewed, is present with receipt or github unless it could not be read back. Run loupe show --previous when it is
  receipt or github. comments is {read: true} with the three counts, or {read: false, reason}. Run loupe show
  --comments when read is true. warnings, an array of warning codes, appears only when nonempty. With --carry,
  the result adds carried, as
  {"from": 1, "same": false, "recheck": ["e-1"], "moved": ["f-001"],
   "redecide": [{"id": "f-002", "why": "changed"}]},
  and when the carried draft holds findings or a summary, next holds the human's loupe review,
  after loupe show --previous and loupe assess of the refs when recheck is not empty.

Local work (apply mode) is captured instead into a local run, local#<n>, whose decisions go back
to the agent rather than to GitHub. It makes no network call, and warns of a newer release only
from what an earlier command's lookup found:
  --changed [--base <ref>]    the worktree's staged, unstaged and untracked changes against HEAD,
                              or against the merge base with --base, read through a temporary
                              index so the user's index, refs and files stay untouched
  --files <path>...           each file whole; repeat --files for more
  --no-files --title <title>  no file, for findings that are all general
Each takes --title and --applier, the name of who applies the decisions. Binary, empty, deleted,
submodule and files over 1 MiB are listed under local.skipped instead of captured.

Result for a local run (--json):
  {"loupe": 1, "ok": true, "command": "capture", "run": "owner/repo:local#7",
   "dir": "/path/to/run", "version": 0,
   "target": {"schema": 3, "kind": "local", "title": "...", "applier": "Claude",
              "capturedAt": "...", "diffSha256": "...",
              "local": {"n": 7, "prefix": "owner/repo", "repository": "owner/repo",
                        "capture": "changed", "root": "/path/to/worktree", "branch": "feat/x",
                        "baseRef": "main", "mergeBase": "...",
                        "files": [{"path": "docs/plan.md", "abs": "/path/to/worktree/docs/plan.md"},
                                  {"path": "notes.txt", "abs": "...", "new": true}],
                        "skipped": [{"path": "logo.png", "reason": "binary"}]}},
   "headings": {"docs/plan.md": [{"heading": "Goals", "level": 2, "line": 3}]},
   "next": ["loupe add --run owner/repo:local#7 --from <file> --json",
            "loupe handoff --run owner/repo:local#7 --json"]}
  Anchor findings to local.files[].path. headings lists each captured Markdown file's headings.`

const prURLFix = "loupe capture https://github.com/<owner>/<repo>/pull/<number>"

func newCaptureCmd(deps Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "capture [<pr-url> | --changed | --files <path>... | --no-files --title <title>]",
		Short:   "Capture a pull request, or local work, into a new run",
		Long:    captureHelp,
		Example: "  loupe capture https://github.com/owner/repo/pull/123 --json\n  loupe capture https://github.com/owner/repo/pull/123 --repo ~/src/repo\n  loupe capture https://github.com/owner/repo/pull/123 --allow-closed --json\n  loupe capture https://github.com/owner/repo/pull/123 --carry --json\n  loupe capture --changed --base main --json\n  loupe capture --files docs/plan.md --applier Claude --json",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			form, err := captureForm(cmd, args)
			if err != nil {
				return err
			}
			if form != "" {
				return runLocalCapture(cmd, deps, form)
			}
			return runCapture(cmd, deps, args[0])
		},
	}
	cmd.Flags().Bool("changed", false, "capture the changed files of the current Git worktree: staged, unstaged and untracked, against HEAD or --base")
	cmd.Flags().String("base", "", "with --changed, diff against the merge base of HEAD and this ref instead of HEAD")
	cmd.Flags().StringArray("files", nil, "capture this file whole; repeat for more files")
	cmd.Flags().Bool("no-files", false, "capture no file, for findings that are all general; needs --title")
	cmd.Flags().String("title", "", "a local run's title, one line of at most 120 characters")
	cmd.Flags().String("applier", "", "who will apply a local run's decisions, as the human knows them, at most 64 characters")
	cmd.Flags().String("repo", "", "path to a clone of the pull request's repository (default: the working directory)")
	cmd.Flags().String("source", "", "the tool filing the findings, as name[@version]; shown in the published review's footer")
	cmd.Flags().Bool("allow-closed", false, "accept a closed or merged pull request; without it capture refuses one with pr")
	cmd.Flags().Bool("carry", false, "start the new round with the newest round's draft and decisions, re-anchored to the new head; that round must be unpublished")
	cmd.Flags().String("model", "", "the model that produces the findings, as you name it, matching "+run.ModelPattern+", at most 64 characters, no --; recorded in the published review's footer and loupe-meta, never required")
	return cmd
}

func wantJSON(cmd *cobra.Command) bool {
	v, err := cmd.Flags().GetBool("json")
	return err == nil && v
}

var prPathPattern = regexp.MustCompile(`^/([A-Za-z0-9._-]+)/([A-Za-z0-9._-]+)/pull/([1-9][0-9]*)(/.*)?$`)

func parsePRURL(s string) (owner, repo string, number int, err error) {
	u, parseErr := url.Parse(s)
	if parseErr != nil || u.Scheme != "https" || u.Host != "github.com" {
		return "", "", 0, refusal.New(refusal.PR, fmt.Sprintf("%q is not a github.com pull request URL", s), prURLFix)
	}
	m := prPathPattern.FindStringSubmatch(u.Path)
	if m == nil || run.DotName(m[1]) || run.DotName(m[2]) {
		return "", "", 0, refusal.New(refusal.PR, fmt.Sprintf("%q is not a github.com pull request URL", s), prURLFix)
	}
	number, err = strconv.Atoi(m[3])
	if err != nil {
		return "", "", 0, refusal.New(refusal.PR, fmt.Sprintf("%q has an invalid pull request number", s), prURLFix)
	}
	return m[1], m[2], number, nil
}

func runCapture(cmd *cobra.Command, deps Deps, rawURL string) error {
	req := captureRequest{url: rawURL, sourceSet: cmd.Flags().Changed("source"), modelSet: cmd.Flags().Changed("model"), lockBusy: deps.LockBusy}
	req.carry, _ = cmd.Flags().GetBool("carry")
	req.allowClosed, _ = cmd.Flags().GetBool("allow-closed")
	req.source, _ = cmd.Flags().GetString("source")
	req.model, _ = cmd.Flags().GetString("model")
	req.repo, _ = cmd.Flags().GetString("repo")
	c, err := capturePR(cmd.Context(), deps, req)
	if err != nil {
		return err
	}
	if err := recordRun(cmd, c.ref, c.dir); err != nil {
		return err
	}
	root, err := run.DataRoot(deps.Getenv)
	if err != nil {
		return err
	}
	var warnings []string
	if available := cachedUpdate(deps, root); available != "" {
		if run, ok := cachedAdvice(deps, root); ok {
			warnings = append(warnings, WarnUpdateAvailable)
			es := deps.errStyle()
			_, _ = fmt.Fprintf(deps.Stderr, "%s %s. Ask the human to run %s\n", es.Emphasis(es.Warn).Render("warning:"), available, run)
		}
	}

	next := filingSteps(c.ref)
	if c.carried != nil {
		next = carryNext(c.ref, c.draft)
	}
	if wantJSON(cmd) {
		payload := map[string]any{
			"target":   c.target,
			"refs":     map[string]string{"base": c.target.BaseRef, "head": c.target.HeadRef},
			"cleanup":  c.cleanup,
			"next":     next,
			"previous": c.previous,
			"comments": c.comments,
		}
		if c.carried != nil {
			payload["carried"] = c.carried
		}
		if len(warnings) > 0 {
			payload["warnings"] = warnings
		}
		return writeSuccess(deps.Stdout, commandName(cmd), *invocationOf(cmd), &c.draft.Version, payload)
	}
	return printCapture(deps, c.ref, c.target, c.cleanup, next, c.previous, c.comments, c.carried)
}

// publishAgainFix answers a head that moved after the review window offered a carry: publish checks the new head and
// offers again when the captured commit left its history.
const publishAgainFix = "publish again, which checks the new head"

// captureRequest is what a pull request capture takes from its flags, or from the review window's carry.
type captureRequest struct {
	url                string
	carry, allowClosed bool
	source, model      string
	// sourceSet and modelSet say the flags were given, so a carry keeps them rather than the source round's.
	sourceSet, modelSet bool
	// repo is the clone, absolute or relative to the working directory, which an empty one names.
	repo     string
	lockBusy func()
	// from and head, when set, are the round and the head the review window offered to carry from and to. A carry
	// refuses when the newest round or the pull request's head is another, since the human agreed to these.
	from int
	head string
	// staged runs on the new round's files before they appear as the round, so the window's session is held there
	// from the moment anything can find the round.
	staged func(dir string) error
	// sessionOpen probes the source round for an open review. The window replaces it, since its own session is open
	// there; nil is run.SessionOpen.
	sessionOpen func(dir string) (bool, error)
}

// captured is the round a capture created and what its result reports.
type captured struct {
	ref                         run.Ref
	dir                         string
	target                      run.Target
	cleanup                     []string
	previous, comments, carried map[string]any
	draft                       *draft.Draft
	carry                       draft.Carried
}

// capturePR creates the pull request's next round. loupe capture and the review window's carry both run it, so a
// carry has one implementation (specs/067-review-carry-prompt).
func capturePR(ctx context.Context, deps Deps, req captureRequest) (_ captured, err error) {
	if req.carry {
		// A capture without --carry after a failed carry starts an empty round, which then is the newest to carry from.
		defer func() {
			if r, ok := refusal.As(err); ok && !slices.Contains([]refusal.Code{refusal.NotFound, refusal.Token, refusal.Viewer}, r.Code) && strings.HasPrefix(r.Fix, "loupe capture ") && !strings.Contains(r.Fix, "--carry") {
				r.Fix += " --carry"
			}
		}()
	}
	owner, repo, number, err := parsePRURL(req.url)
	if err != nil {
		return captured{}, err
	}
	canonical := fmt.Sprintf("https://github.com/%s/%s/pull/%d", owner, repo, number)
	carry, source, model := req.carry, req.source, req.model
	// again is what a fix tells the human to run again, so a retried carry does not start an empty round instead.
	again := canonical
	if carry {
		again += " --carry"
	}
	if err := run.ValidateSource(source); err != nil {
		return captured{}, err
	}
	if err := run.ValidateModel(model); err != nil {
		return captured{}, err
	}
	client, err := deps.GitHub()
	if err != nil {
		return captured{}, err
	}
	pr, err := client.PullRequest(ctx, owner, repo, number)
	if err != nil {
		return captured{}, githubReadRefusal(err, again)
	}
	if pr.State != "open" && (pr.State != "closed" || !req.allowClosed) {
		fix := prURLFix
		if pr.State == "closed" {
			fix = "loupe capture " + again + " --allow-closed"
		}
		return captured{}, refusal.New(refusal.PR, fmt.Sprintf("pull request %s/%s#%d is %s, not open", owner, repo, number, pr.State), fix)
	}
	if req.head != "" && pr.HeadSHA != req.head {
		// The new head may be the captured commit again, or hold it, so publish decides afresh rather than this refusal
		// offering a carry.
		return captured{}, refusal.New(refusal.HeadMoved,
			fmt.Sprintf("the pull request head moved again, to %s, after the carry to %s was offered; nothing was carried", pr.HeadSHA, req.head),
			publishAgainFix)
	}
	// An installation token gets 403 on GET /user, so an empty viewer is what marks the run as pipeline-captured.
	var viewer string
	if client.TokenKind() != github.Installation {
		viewer, err = client.Viewer(ctx)
		if err != nil {
			return captured{}, githubReadRefusal(err, again)
		}
	} else if carry {
		return captured{}, refusal.New(refusal.Token, "--carry carries a human's decisions, and an installation token publishes with none",
			"loupe capture "+canonical)
	}

	root, err := run.DataRoot(deps.Getenv)
	if err != nil {
		return captured{}, err
	}
	// Two captures choosing the same round would force-fetch into the same refs before either creates the run, so the
	// winner's head ref could end up at the loser's sha.
	prDir := filepath.Dir(run.RunDir(root, owner, repo, number, 1))
	if err := os.MkdirAll(prDir, 0o755); err != nil {
		return captured{}, fmt.Errorf("create %s: %w", prDir, err)
	}
	held, err := run.LockNotifying(prDir, "capture", deps.Getenv, req.lockBusy)
	if err != nil {
		return captured{}, err
	}
	defer func() {
		if held == nil {
			return
		}
		if unlockErr := held.Unlock(); unlockErr != nil && err == nil {
			err = unlockErr
		}
	}()
	newest, err := run.Newest(root, owner, repo, number)
	if err != nil {
		return captured{}, err
	}
	if req.from > 0 && newest != req.from {
		return captured{}, refusal.New(refusal.Changed,
			fmt.Sprintf("round %d of %s/%s#%d is newer than round %d, so a carry would copy its draft, not the one on screen; nothing was carried", newest, owner, repo, number, req.from),
			fmt.Sprintf("quit, then run loupe review %s/%s#%d@%d", owner, repo, number, newest))
	}
	var newestTarget run.Target
	if newest > 0 {
		if newestTarget, err = refuseSameHead(root, run.Ref{Owner: owner, Repo: repo, Number: number, Round: newest}, pr.HeadSHA); err != nil {
			return captured{}, err
		}
	}
	ref := run.Ref{Owner: owner, Repo: repo, Number: number, Round: newest + 1}
	var carryDir string
	// release frees the source round's lock. It runs before the result prints once the round exists, and on any
	// earlier return through the defer, so a failed release never follows a printed success.
	release := func() error { return nil }
	defer func() { err = cmp.Or(err, release()) }()
	if carry {
		// Each acceptance is the viewer's own, so it cannot pass to another account.
		if newest > 0 && newestTarget.Viewer == "" {
			return captured{}, refusal.New(refusal.Viewer,
				fmt.Sprintf("round %d was captured by a pipeline, which records no human decisions to carry", newest),
				"loupe capture "+canonical)
		}
		if newest > 0 && newestTarget.Viewer != viewer {
			return captured{}, refusal.New(refusal.Viewer,
				fmt.Sprintf("round %d was decided as %q, not %q, so its decisions cannot be carried", newest, newestTarget.Viewer, viewer),
				"sign in as "+newestTarget.Viewer+" and run loupe capture "+canonical+" --carry again, or loupe capture "+canonical+" to review afresh")
		}
		sessionOpen := req.sessionOpen
		if sessionOpen == nil {
			sessionOpen = run.SessionOpen
		}
		dir, sourceRelease, err := carrySource(root, run.Ref{Owner: owner, Repo: repo, Number: number}, newest, canonical, deps.Getenv, sessionOpen)
		if err != nil {
			return captured{}, err
		}
		carryDir, release = dir, sourceRelease
		// The carried findings came from the source round's reviewer, so the footer keeps crediting it.
		if !req.sourceSet {
			source = newestTarget.Source
		}
		if !req.modelSet {
			model = newestTarget.Model
		}
	}

	clone := req.repo
	if clone == "" {
		clone = deps.WorkDir
	} else if !filepath.IsAbs(clone) {
		clone = filepath.Join(deps.WorkDir, clone)
	}
	clone = filepath.Clean(clone)
	if err := gitx.OriginMatches(clone, owner, repo); err != nil {
		return captured{}, err
	}

	refBase := fmt.Sprintf("refs/loupe/%s/%s/%d/%d/", owner, repo, number, ref.Round)
	baseRef, headRef := refBase+"base", refBase+"head"
	cleanup := []string{
		fmt.Sprintf("git -C %s update-ref -d %s", shellQuote(clone), baseRef),
		fmt.Sprintf("git -C %s update-ref -d %s", shellQuote(clone), headRef),
	}
	if err := gitx.FetchPR(ctx, clone, number, pr.BaseSHA, baseRef, headRef); err != nil {
		return captured{}, err
	}
	leftRefs := func(err error) error { return &cleanupError{err: err, cleanup: cleanup} }
	fetchFix := "rerun loupe capture " + again
	if req.head != "" {
		fetchFix = publishAgainFix
	}
	for _, check := range []struct{ ref, want string }{{baseRef, pr.BaseSHA}, {headRef, pr.HeadSHA}} {
		got, err := gitx.RevParseContext(ctx, clone, check.ref)
		if err != nil {
			return captured{}, leftRefs(err)
		}
		if got != check.want {
			return captured{}, leftRefs(refusal.New(refusal.HeadMoved,
				fmt.Sprintf("%s fetched as %s but GitHub reports %s; the pull request changed during capture", check.ref, got, check.want),
				fetchFix))
		}
	}
	mergeBase, err := gitx.MergeBaseContext(ctx, clone, baseRef, headRef)
	if err != nil {
		return captured{}, leftRefs(err)
	}
	diffBytes, err := gitx.DiffContext(ctx, clone, baseRef, headRef)
	if err != nil {
		return captured{}, leftRefs(err)
	}
	parsed, err := diff.Parse(diffBytes)
	if err != nil {
		return captured{}, leftRefs(fmt.Errorf("git diff of %s...%s does not parse: %w", baseRef, headRef, err))
	}
	outline, err := local.Outline(parsed, func(path string) ([]byte, error) { return gitx.BlobContext(ctx, clone, headRef, path) })
	if err != nil {
		return captured{}, leftRefs(err)
	}
	outlineJSON, err := run.EncodeOutline(outline)
	if err != nil {
		return captured{}, leftRefs(err)
	}

	// One listing of the reviews serves both reads, so a round adds a single review request to GitHub.
	reviews, reviewsErr := client.ListReviews(ctx, owner, repo, number)
	previous, previousJSON, err := capturePrevious(root, ref, reviews, reviewsErr, viewer, source)
	if err != nil {
		return captured{}, leftRefs(err)
	}
	feedback := publish.ReadComments(ctx, client, reviews, reviewsErr, owner, repo, number, viewer, source)
	commentsJSON, err := publish.EncodeComments(feedback)
	if err != nil {
		return captured{}, leftRefs(err)
	}
	optional := map[string][]byte{run.CommentsFile: commentsJSON, run.OutlineFile: outlineJSON}
	if previousJSON != nil {
		optional[run.PreviousFile] = previousJSON
	}
	comments := map[string]any{"read": false, "reason": feedback.Reason}
	if feedback.Read {
		comments = map[string]any{"read": true, "reviews": len(feedback.Reviews), "threads": len(feedback.Threads),
			"comments": len(feedback.Comments)}
	}

	prURL := pr.URL
	if prURL == "" {
		prURL = canonical
	}
	target := run.Target{
		Schema:       run.TargetSchema,
		Owner:        owner,
		Repo:         repo,
		Number:       number,
		URL:          prURL,
		Title:        pr.Title,
		Author:       pr.Author,
		Viewer:       viewer,
		BaseSHA:      pr.BaseSHA,
		HeadSHA:      pr.HeadSHA,
		Round:        ref.Round,
		CapturedAt:   deps.Now().UTC(),
		ClonePath:    clone,
		BaseRef:      baseRef,
		HeadRef:      headRef,
		MergeBaseSHA: mergeBase,
		DiffSHA256:   run.DiffSHA256(diffBytes),
		Source:       source,
		Model:        model,
		PRState:      pr.State,
	}
	if newest > 0 {
		target.PreviousRound = newest
	}
	empty := draft.NewEmpty()
	var carried map[string]any
	var c draft.Carried
	if carryDir != "" {
		if empty, c, err = carryDraft(carryDir, newestTarget, parsed, optional); err != nil {
			return captured{}, leftRefs(err)
		}
		carried = map[string]any{"from": newest, "same": c.Same, "recheck": c.Recheck, "moved": c.Moved, "redecide": c.Redecide}
		// Kept assessments name the previous round's findings, which publish and assess read from this capture's copy.
		if len(empty.Assessments) > 0 && previous["from"] == "none" {
			fix := "rerun this loupe capture --carry command, with the same flags, once GitHub answers"
			if req.head != "" {
				// The window's human typed no capture command.
				fix = "publish again once GitHub answers, which offers the carry again"
			}
			return captured{}, leftRefs(refusal.New(refusal.PreviousUnreadable,
				fmt.Sprintf("round %d assessed the previous round's findings, but capture could not read that round back: %v", newest, previous["reason"]),
				fix))
		}
	}
	draftJSON, err := json.MarshalIndent(empty, "", "  ")
	if err != nil {
		return captured{}, leftRefs(fmt.Errorf("encode draft: %w", err))
	}
	// A canceled carry may have read reviews and comments as missing rather than failed, so it stops before the round.
	if err := ctx.Err(); err != nil {
		return captured{}, leftRefs(fmt.Errorf("capture canceled before round %d was created: %w", ref.Round, err))
	}
	dir := run.RunDir(root, owner, repo, number, ref.Round)
	// The last check of a cancel comes as late as it can, just before the files become the round.
	staged := func(tmp string) error {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("capture canceled before round %d was created: %w", ref.Round, err)
		}
		if req.staged != nil {
			return req.staged(tmp)
		}
		return nil
	}
	if err := createRound(dir, target, diffBytes, append(draftJSON, '\n'), optional, again, staged); err != nil {
		return captured{}, leftRefs(err)
	}
	unlockErr := errors.Join(release(), held.Unlock())
	release, held = func() error { return nil }, nil
	if unlockErr != nil {
		return captured{}, unlockErr
	}
	return captured{ref: ref, dir: dir, target: target, cleanup: cleanup, previous: previous, comments: comments,
		carried: carried, draft: empty, carry: c}, nil
}

func filingSteps(ref run.Ref) []string {
	return []string{
		fmt.Sprintf("loupe add --run %s --from <file> --json", ref),
		fmt.Sprintf("loupe summary --run %s --from <file> --expect-findings <n> --json", ref),
		fmt.Sprintf("then the human runs: loupe review %s", ref),
	}
}

// carryNext is what is left after a carry. Findings and a summary came with the draft, so the review is the human's,
// unless nothing was filed yet. Assessments a carry flagged are the agent's to redo first.
func carryNext(ref run.Ref, d *draft.Draft) []string {
	if len(d.Findings) == 0 && d.Summary == "" {
		return filingSteps(ref)
	}
	human := fmt.Sprintf("the human runs: loupe review %s, decides what came back, and publishes with p", ref)
	if len(d.Recheck) == 0 {
		return []string{human}
	}
	return []string{
		fmt.Sprintf("loupe show --previous --run %s --json", ref),
		fmt.Sprintf("loupe assess %s --status open|addressed --run %s --json", strings.Join(d.Recheck, " "), ref),
		"then " + human,
	}
}

// carrySource checks the round --carry reads before anything is fetched, and returns its directory and a release.
// Until release, capture holds the round's run lock, which every draft write and publication takes, so no decision or
// publication lands there between the check and the new round. A published round already reaches the next one through
// show --previous, and an unknown attempt or an open review could still change what its draft holds. A review that
// opens on the round during the carry is not held off: claiming its session would make handoff read capture as a
// review, and the review picks its round before it would wait (specs/065-carry-decisions).
func carrySource(root string, pr run.Ref, newest int, prURL string, getenv func(string) string, sessionOpen func(string) (bool, error)) (dir string, release func() error, err error) {
	if newest == 0 {
		return "", nil, refusal.New(refusal.NotFound, fmt.Sprintf("%s has no earlier round to carry decisions from", pr), "loupe capture "+prURL)
	}
	ref := pr
	ref.Round = newest
	dir = run.RunDir(root, pr.Owner, pr.Repo, pr.Number, newest)
	held, err := run.Lock(dir, "capture", getenv)
	if err != nil {
		return "", nil, err
	}
	if err := carryable(dir, ref, prURL, sessionOpen); err != nil {
		return "", nil, errors.Join(err, held.Unlock())
	}
	return dir, held.Unlock, nil
}

func carryable(dir string, ref run.Ref, prURL string, sessionOpen func(string) (bool, error)) error {
	// Loading, not only finding, the receipt refuses a damaged one with its own fix before calling the round published.
	_, published, err := publish.LoadReceipt(dir)
	if err != nil {
		return err
	}
	if published {
		return refusal.New(refusal.NotFound,
			fmt.Sprintf("%s was published, so its decisions are already on GitHub and loupe show --previous lists its findings; there is nothing to carry", ref),
			"loupe capture "+prURL)
	}
	if _, found, err := publish.LoadAttempt(dir); err != nil || found {
		if err != nil {
			return err
		}
		// After a rewrite a retry refuses head-moved, so the attempt never clears by publishing. Only the human can tell
		// that no review went out, since an edited marker also hides one from reconciliation.
		return refusal.New(refusal.Attempt, fmt.Sprintf("%s has a publication whose outcome is unknown, so its draft cannot be carried yet", ref),
			fmt.Sprintf("run loupe publish %s --action comment, which looks for the review on GitHub; if it finds none, check %s yourself, and only when no review from this round is there, delete %s and run loupe capture %s --carry again",
				ref, prURL, filepath.Join(dir, "attempt.json"), prURL))
	}
	open, err := sessionOpen(dir)
	if err != nil {
		return err
	}
	if open {
		r := refusal.New(refusal.ReviewOpen, fmt.Sprintf("loupe review is open for %s, so decisions made there could be left behind", ref),
			"finish or quit loupe review of "+ref.String()+", then run loupe capture "+prURL+" --carry again")
		r.Details = map[string]any{"run": ref.String()}
		return r
	}
	return nil
}

// carryDraft re-anchors the draft in dir to the new diff, and adds the notes that round handed back to optional.
func carryDraft(dir string, target run.Target, newDiff *diff.Diff, optional map[string][]byte) (*draft.Draft, draft.Carried, error) {
	oldDiff, err := run.LoadDiff(dir, target)
	if err != nil {
		return nil, draft.Carried{}, err
	}
	d, err := draft.Load(dir)
	if err != nil {
		return nil, draft.Carried{}, err
	}
	path := filepath.Join(dir, draft.HandBackFile)
	handBack, err := os.ReadFile(path)
	switch {
	case err == nil:
		optional[draft.HandBackFile] = handBack
	case !errors.Is(err, fs.ErrNotExist):
		return nil, draft.Carried{}, run.RecordRefusal(path, err)
	}
	// Loading too refuses a damaged record here rather than in the new round's first wait or review.
	if _, err := draft.LoadHandBack(dir); err != nil {
		return nil, draft.Carried{}, err
	}
	return d, draft.Carry(d, oldDiff, newDiff), nil
}

// cachedUpdate reads the release that the lookup after an earlier command cached (specs/062-auto-update), so that
// capture makes no lookup of its own.
func cachedUpdate(deps Deps, root string) string {
	current := deps.loupeVersion()
	if !updatecheck.Enabled(current, deps.Getenv) {
		return ""
	}
	return updatecheck.Available(current, updatecheck.Cached(updatecheck.CachePath(root)))
}

// capturePrevious finds the round show --previous will list. A local receipt from the same publisher is the exact
// envelope loupe sent, so it wins over the reviews. Without one, the publisher's newest loupe review is read back and
// stored in the run, so show --previous answers offline, as a CI reviewer with no GitHub access needs.
func capturePrevious(root string, ref run.Ref, reviews []github.Review, listErr error, viewer, source string) (map[string]any, []byte, error) {
	round, _, err := publish.PreviousReceipt(root, ref, viewer, source)
	if err == nil {
		previous := map[string]any{"from": "receipt", "round": round}
		if target, err := run.LoadTarget(run.RunDir(root, ref.Owner, ref.Repo, ref.Number, round)); err == nil && target.HeadSHA != "" {
			previous["head"] = target.HeadSHA
		}
		return previous, nil, nil
	}
	if r, ok := refusal.As(err); !ok || r.Code != refusal.NotFound {
		return nil, nil, err
	}
	p := publish.ReadPrevious(reviews, listErr, ref.Owner, ref.Repo, ref.Number, viewer, source)
	data, err := publish.EncodePrevious(p)
	if err != nil {
		return nil, nil, err
	}
	if !p.Found && p.Unreadable {
		return map[string]any{"from": "none", "reason": p.Reason, "unreadable": true}, data, nil
	}
	if !p.Found {
		return map[string]any{"from": "none", "reason": p.Reason}, data, nil
	}
	previous := map[string]any{"from": "github", "round": p.Round, "reviewUrl": p.ReviewURL, "findingCount": len(p.Findings)}
	if p.Commit != "" {
		previous["head"] = p.Commit
	}
	return previous, data, nil
}

// refuseSameHead runs under the capture lock so two captures at an unchanged head cannot both pass it. A published
// round at the same head may be followed by a new one. It returns the newest round's target for --carry.
func refuseSameHead(root string, newest run.Ref, headSHA string) (run.Target, error) {
	dir := run.RunDir(root, newest.Owner, newest.Repo, newest.Number, newest.Round)
	target, err := run.LoadTarget(dir)
	if err != nil {
		return run.Target{}, err
	}
	if target.HeadSHA != headSHA {
		return target, nil
	}
	published, err := run.HasReceipt(dir)
	if err != nil || published {
		return target, err
	}
	return run.Target{}, refusal.New(refusal.SameHead,
		fmt.Sprintf("%s is unpublished and already at the pull request's head %s", newest, headSHA),
		"--run "+newest.String())
}

// githubReadRefusal keeps the client's own refusals (not found, auth) and reports any other failed read, a 5xx or a
// transport error, as GitHub's problem rather than a loupe defect.
func githubReadRefusal(err error, prURL string) error {
	if _, ok := refusal.As(err); ok {
		return err
	}
	return refusal.New(refusal.GitHub, err.Error(), fmt.Sprintf("retry loupe capture %s; check network access to api.github.com", prURL))
}

// createRound reports a lost race for the round directory as lock. The capture lock should already rule that out;
// this keeps the outcome a refusal if two captures still reach the same round.
func createRound(dir string, target run.Target, diffBytes, draftJSON []byte, optional map[string][]byte, prURL string, staged func(string) error) error {
	err := run.CreateRunStaged(dir, target, diffBytes, draftJSON, optional, staged)
	if r, ok := refusal.As(err); ok && r.Code == refusal.Internal {
		if _, statErr := os.Lstat(dir); statErr == nil {
			pr := run.Ref{Owner: target.Owner, Repo: target.Repo, Number: target.Number}
			return refusal.New(refusal.Lock,
				fmt.Sprintf("another capture created round %d of %s at the same time", target.Round, pr),
				"rerun loupe capture "+prURL)
		}
	}
	return err
}

func printCapture(deps Deps, ref run.Ref, target run.Target, cleanup, steps []string, previous, comments, carried map[string]any) error {
	s, width := deps.outStyle(), deps.width()
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s %s  %s\n", s.Emphasis(s.Good).Render(s.Glyphs.Accepted), s.Emphasis(s.Good).Render("captured"),
		s.Accent.Render(ref.String()), s.TruncRight(oneLine(target.Title), max(20, width-len(ref.String())-14)))
	if target.PRState == "closed" {
		fmt.Fprintf(&b, "%s\n", s.Dim.Render("  pull request is closed"))
	}
	fmt.Fprintf(&b, "%s\n", s.Dim.Render(fmt.Sprintf("  refs written to %s", oneLine(target.ClonePath))))
	for _, r := range []string{target.BaseRef, target.HeadRef} {
		fmt.Fprintf(&b, "  %s\n", s.Dim.Render(oneLine(r)))
	}
	fmt.Fprintf(&b, "%s\n", s.Dim.Render("  previous round: "+previousLine(previous)))
	fmt.Fprintf(&b, "%s\n", s.Dim.Render("  other reviewers: "+commentsLine(comments)))
	for _, line := range carriedLines(carried) {
		fmt.Fprintf(&b, "%s\n", s.Dim.Render("  "+line))
	}
	fmt.Fprintf(&b, "\n%s  %s\n", s.Heading("cleanup"), s.Dim.Render("remove the refs when done with"))
	for _, c := range cleanup {
		fmt.Fprintf(&b, "  %s\n", s.Accent.Render(oneLine(c)))
	}
	fmt.Fprintf(&b, "\n%s\n", s.Heading("next"))
	for _, step := range steps {
		fmt.Fprintf(&b, "  %s\n", paintCommand(s, oneLine(step)))
	}
	_, err := io.WriteString(deps.Stdout, b.String())
	return err
}

func previousLine(p map[string]any) string {
	switch p["from"] {
	case "receipt":
		return fmt.Sprintf("round %v, from its local receipt", p["round"])
	case "github":
		return fmt.Sprintf("%v, read back from GitHub with %v %s", oneLine(fmt.Sprint(p["reviewUrl"])), p["findingCount"],
			plural(p["findingCount"].(int), "finding"))
	}
	return "none; " + oneLine(fmt.Sprint(p["reason"]))
}

// carriedLines says what --carry kept and what the human decides again, one line per list that is not empty.
func carriedLines(c map[string]any) []string {
	if c == nil {
		return nil
	}
	lines := []string{fmt.Sprintf("carried from round %v", c["from"])}
	if c["same"] == false {
		lines = append(lines, "the pull request's changes differ from the reviewed ones; read the new head; the verdict and risk were cleared")
	}
	if recheck, _ := c["recheck"].([]string); len(recheck) > 0 {
		lines = append(lines, "assess again with loupe assess, since the rewrite may have dropped a fix: "+strings.Join(recheck, ", "))
	}
	if moved := c["moved"].([]string); len(moved) > 0 {
		lines = append(lines, "moved to the new head's lines: "+strings.Join(moved, ", "))
	}
	byWhy := map[string][]string{}
	for _, r := range c["redecide"].([]draft.Redecide) {
		id := r.ID
		if r.Was != nil {
			id += fmt.Sprintf(" (was %s:%d)", r.Was.Path, r.Was.Line)
		}
		byWhy[r.Why] = append(byWhy[r.Why], id)
	}
	for _, why := range []struct{ key, text string }{
		{draft.WhyChanged, "decide again and check each anchor, since the code under them changed"},
		{draft.WhyDiffChanged, "decide again, the pull request's changes differ"},
		{draft.WhyGone, "decide again, their lines left the diff, so they are general now"},
	} {
		if ids := byWhy[why.key]; len(ids) > 0 {
			lines = append(lines, why.text+": "+strings.Join(ids, ", "))
		}
	}
	return lines
}

func commentsLine(c map[string]any) string {
	if c["read"] != true {
		return "not read; " + oneLine(fmt.Sprint(c["reason"]))
	}
	count := func(key, noun string) string { return fmt.Sprintf("%d %s", c[key], plural(c[key].(int), noun)) }
	return count("reviews", "review") + ", " + count("threads", "thread") + ", " + count("comments", "comment")
}

var shellSafe = regexp.MustCompile(`^[A-Za-z0-9@%+=:,./_-]+$`)

// shellQuote keeps printed cleanup commands pasteable when the clone path has spaces or shell metacharacters.
func shellQuote(s string) string {
	if shellSafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
