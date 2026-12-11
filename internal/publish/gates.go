package publish

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/secondshift-labs/loupe/internal/draft"
	"github.com/secondshift-labs/loupe/internal/github"
	"github.com/secondshift-labs/loupe/internal/refusal"
	"github.com/secondshift-labs/loupe/internal/run"
)

type GateInput struct {
	IsTerminal bool
	GitHub     github.Client
	Target     run.Target
	Action     string
	Draft      *draft.Draft
	// Unattended skips the gates a pipeline has no human or terminal for: tty, own-pr, the confirmation and readiness.
	Unattended bool
}

// Gated is what the gates learned that the confirmation shows: a head that only moved forward, and the live state when
// the pull request is no longer open.
type Gated struct {
	HeadMoved *HeadMoved
	// Closed is ClosedSince for the pull request the gates read.
	Closed string
}

// Gates refuses in a fixed order so the human always fixes the most fundamental problem first. The token gate comes
// before any GitHub call, since it needs none. A head that only moved forward is not refused; what it gained is
// returned for the confirmation to show, with the live state, which never refuses (specs/050-pr-state-awareness).
func Gates(ctx context.Context, in GateInput) (Gated, error) {
	if err := tokenRefusal(in.GitHub.TokenKind(), in.Unattended); err != nil {
		return Gated{}, err
	}
	if err := tokenKindMismatch(in.Target.Viewer, in.GitHub.TokenKind()); err != nil {
		return Gated{}, err
	}
	if !in.Unattended && !in.IsTerminal {
		return Gated{}, ttyRefusal()
	}
	pr, err := in.GitHub.PullRequest(ctx, in.Target.Owner, in.Target.Repo, in.Target.Number)
	if err != nil {
		return Gated{}, readRefusal(in.Target, "the pull request", err)
	}
	moved, err := checkHead(ctx, in.GitHub, in.Target, pr, in.Draft, in.Unattended)
	if err != nil {
		return Gated{}, readRefusal(in.Target, "the commits since capture", err)
	}
	if !in.Unattended {
		viewer, err := in.GitHub.Viewer(ctx)
		if err != nil {
			return Gated{}, readRefusal(in.Target, "the signed-in GitHub account", err)
		}
		if err := ActionRefusal(in.Action, viewer, pr.Author, in.Draft); err != nil {
			return Gated{}, err
		}
	}
	if strings.TrimSpace(in.Draft.Summary) == "" && len(draft.PublishableSet(in.Draft)) == 0 {
		return Gated{}, refusal.New(refusal.Empty, "the draft has no summary and no publishable findings; there is nothing to publish",
			"file findings with loupe add or write a summary with loupe summary")
	}
	gated := Gated{HeadMoved: moved, Closed: ClosedSince(in.Target, pr)}
	if in.Unattended {
		return gated, nil
	}
	if err := ReadinessRefusal(in.Draft); err != nil {
		return Gated{}, err
	}
	return gated, nil
}

// ClosedSince is how the live pull request differs from an open one at capture: "merged", "closed" or "". The review
// header and the confirmation both ask it, so they cannot disagree. A run captured closed, which only --allow-closed
// allows, never warns about the state the human chose to review in; a schema 1 target has no prState, which counts as
// unknown, not open.
func ClosedSince(target run.Target, pr github.PullRequest) string {
	if target.PRState == "closed" {
		return ""
	}
	switch {
	case pr.Merged:
		return "merged"
	case pr.State == "closed":
		return "closed"
	}
	return ""
}

// tokenRefusal is FR-009 and FR-010: --unattended needs an App installation token, and an installation token can only
// publish unattended, since it posts as the App rather than a person.
func tokenRefusal(kind github.TokenKind, unattended bool) error {
	if unattended && kind != github.Installation {
		return refusal.New(refusal.Token, "loupe publish --unattended needs a GitHub App installation token",
			"set GITHUB_TOKEN to an installation token with permissions: pull-requests: write, and contents: read for a pull request of 250 or more commits")
	}
	if !unattended && kind == github.Installation {
		return refusal.New(refusal.Token, "an installation token can only publish with --unattended, since it posts as the App",
			"add --unattended")
	}
	return nil
}

// tokenKindMismatch is FR-020: capture recorded an empty viewer for an installation token and a login for a user
// token, so publish compares that record against the token it resolved rather than trust a caller's flag alone.
func tokenKindMismatch(viewer string, kind github.TokenKind) error {
	if (viewer == "") == (kind == github.Installation) {
		return nil
	}
	return refusal.New(refusal.Viewer,
		"this run was captured with a different kind of token than the one publish resolved now",
		"capture and publish with the same token kind")
}

// HeadMoved is what the pull request gained since capture, for the confirmation to show before a review is sent at
// the captured head.
type HeadMoved struct {
	Captured string
	Live     string
	AheadBy  int
	// Commits is the last maxMovedCommits GitHub listed, oldest first, each with a short sha and its subject line. The
	// newest are kept because a merge from the base branch can fill the list with the base branch's older commits.
	Commits []MovedCommit
	// Touched is the ids of publishable located findings on a file the commits changed.
	Touched []string
	// FilesTruncated means GitHub stopped listing changed files at its cap, so Touched can miss findings and the sizes
	// below can be low.
	FilesTruncated bool
	// Files, Additions and Deletions are the push's size, summed over the files GitHub listed, so a human can tell a
	// one-line fix from a rewrite before approving it.
	Files, Additions, Deletions int
}

type MovedCommit struct {
	SHA     string
	Subject string
}

func ttyRefusal() error {
	return refusal.New(refusal.TTY, "loupe publish needs an interactive terminal on stdin and stdout, and on stderr under --json",
		"run loupe publish in an interactive terminal")
}

const (
	maxMovedCommits = 20
	// compareFileCap is the most changed files GitHub lists for a comparison.
	compareFileCap = 300
	// prCommitCap is the most commits GitHub lists for a pull request.
	prCommitCap = 250
)

// checkHead lets a review go out at the captured head when the pull request only gained commits on top of it, because
// the review's commit_id pins its comments there. A captured commit that left the history has nothing to pin to. An
// approval goes out too, since the confirmation says it also covers the new commits (specs/056-approve-moved-head).
func checkHead(ctx context.Context, client github.Client, target run.Target, pr github.PullRequest, d *draft.Draft, unattended bool) (*HeadMoved, error) {
	if pr.HeadSHA == target.HeadSHA {
		return nil, nil
	}
	// The commit list needs pull-requests: read and compare needs contents: read, so compare runs only when the list
	// cannot answer or for the files an attended confirmation shows.
	commits, err := client.PullRequestCommits(ctx, target.Owner, target.Repo, target.Number)
	if err != nil {
		return nil, err
	}
	at := slices.IndexFunc(commits, func(c github.Commit) bool { return c.SHA == target.HeadSHA })
	var cmp *github.Comparison
	switch {
	// A list at the cap may have stopped before the captured commit, or between it and the head.
	case len(commits) >= prCommitCap:
		cmp, err = compareHeads(ctx, client, target, pr, contentsRefusal(target, pr, "the pull request lists 250 or more commits"))
	// The list leaves out commits the base branch already holds, so a captured commit that a stacked pull request's
	// base took in is missing although the head only gained commits. Only compare can tell that from a rewrite.
	case at < 0:
		cmp, err = compareHeads(ctx, client, target, pr, func(httpErr *github.HTTPError) error {
			return refusal.New(refusal.HeadMoved,
				fmt.Sprintf("the pull request head moved from %s to %s and the captured commit is not among the pull request's commits; GitHub refused to compare them (HTTP 403: %s), so loupe cannot tell a rewritten history from a base branch that took the commit in",
					target.HeadSHA, pr.HeadSHA, httpErr.Message),
				carryCommand(target)+", or grant the token contents: read so loupe can compare")
		})
	}
	if err != nil {
		return nil, err
	}
	if (at < 0 || len(commits) >= prCommitCap) && (cmp == nil || cmp.Status != "ahead") {
		return nil, leftHistory(target, pr)
	}
	aheadBy := len(commits) - at - 1
	if cmp != nil {
		aheadBy = cmp.AheadBy
	}
	if cmp == nil && unattended {
		// No one confirms an unattended round, so the files the head changed are not read.
		return headMoved(target.HeadSHA, pr.HeadSHA, github.Comparison{AheadBy: aheadBy, Commits: commits[at+1:]}, d), nil
	}
	if cmp == nil {
		if cmp, err = compareHeads(ctx, client, target, pr, contentsRefusal(target, pr, "the confirmation shows the files the new commits changed")); err != nil {
			return nil, err
		}
		if cmp == nil || cmp.Status != "ahead" {
			return nil, leftHistory(target, pr)
		}
	}
	return headMoved(target.HeadSHA, pr.HeadSHA, *cmp, d), nil
}

// compareHeads compares the captured head with the live one, and is nil when GitHub has no such comparison. forbidden
// builds the refusal for a token without contents: read.
func compareHeads(ctx context.Context, client github.Client, target run.Target, pr github.PullRequest, forbidden func(*github.HTTPError) error) (*github.Comparison, error) {
	// GitHub answers bare shas that exist only in a fork with 404, so both refs name the repository the head lives in.
	headOwner, headRepo := pr.HeadOwner, pr.HeadRepo
	if headOwner == "" {
		headOwner, headRepo = target.Owner, target.Repo
	}
	qualifier := headOwner + ":" + headRepo + ":"
	cmp, err := client.Compare(ctx, target.Owner, target.Repo, qualifier+target.HeadSHA, qualifier+pr.HeadSHA)
	var httpErr *github.HTTPError
	switch {
	case err == nil:
		return &cmp, nil
	case errors.As(err, &httpErr) && httpErr.Status == http.StatusNotFound:
		return nil, nil
	case errors.As(err, &httpErr) && httpErr.Status == http.StatusForbidden:
		return nil, forbidden(httpErr)
	}
	return nil, err
}

// readRefusal reports a failed GitHub read as a github refusal, since an outage is not a defect in loupe. It keeps a
// refusal that is already one, such as auth or a moved head.
func readRefusal(target run.Target, what string, err error) error {
	if _, ok := refusal.As(err); ok {
		return err
	}
	return refusal.New(refusal.GitHub, fmt.Sprintf("could not read %s from GitHub; nothing was sent: %v", what, err),
		"retry loupe publish; check network access to api.github.com; the pull request is "+target.URL)
}

// contentsRefusal is the refusal for a comparison loupe needs, where why says what it needs it for.
func contentsRefusal(target run.Target, pr github.PullRequest, why string) func(*github.HTTPError) error {
	return func(httpErr *github.HTTPError) error {
		return refusal.New(refusal.GitHub,
			fmt.Sprintf("GitHub refused to compare the captured head %s with the pull request head %s (HTTP 403: %s); loupe compares them because %s, and comparing commits needs the token's contents: read permission",
				target.HeadSHA, pr.HeadSHA, httpErr.Message, why),
			"grant the token contents: read, or run loupe capture "+target.URL+" to review the new head")
	}
}

// leftHistory sends the human to a new round that carries this one's decisions, since a rewritten head often holds the
// same code (specs/065-carry-decisions).
func leftHistory(target run.Target, pr github.PullRequest) error {
	return withHeads(refusal.New(refusal.HeadMoved,
		fmt.Sprintf("the pull request head moved from %s to %s and the captured commit is no longer in the pull request's history", target.HeadSHA, pr.HeadSHA),
		carryCommand(target)), target, pr)
}

// withHeads names both heads in the refusal for a commit known to have left the history, so the review window can
// offer a carry without parsing the message (specs/067-review-carry-prompt). A refused comparison gets none, since the
// commit may still be there.
func withHeads(r *refusal.Error, target run.Target, pr github.PullRequest) *refusal.Error {
	r.Details = map[string]any{"captured": target.HeadSHA, "head": pr.HeadSHA}
	return r
}

// CarryHead is the head a carry of target's round would move to, when err is publish's refusal for a captured commit
// that left the history and the round holds a human's decisions to carry.
func CarryHead(target run.Target, err error) (string, bool) {
	r, ok := refusal.As(err)
	if !ok || r.Code != refusal.HeadMoved || target.Viewer == "" {
		return "", false
	}
	head, ok := r.Details["head"].(string)
	return head, ok && head != ""
}

// carryCommand starts the next round. --carry takes the source from the round it copies, which may not be this one, and
// is for a human's decisions, so a pipeline's run is captured afresh.
func carryCommand(target run.Target) string {
	if target.Viewer == "" {
		return RecaptureCommand(target)
	}
	return "loupe capture " + target.URL + " --carry"
}

func headMoved(captured, live string, cmp github.Comparison, d *draft.Draft) *HeadMoved {
	moved := &HeadMoved{Captured: captured, Live: live, AheadBy: cmp.AheadBy, FilesTruncated: len(cmp.Files) >= compareFileCap, Touched: []string{}}
	for _, c := range cmp.Commits[max(0, len(cmp.Commits)-maxMovedCommits):] {
		subject, _, _ := strings.Cut(c.Message, "\n")
		moved.Commits = append(moved.Commits, MovedCommit{SHA: c.SHA[:min(len(c.SHA), 7)], Subject: subject})
	}
	changed := map[string]bool{}
	moved.Files = len(cmp.Files)
	for _, f := range cmp.Files {
		moved.Additions += f.Additions
		moved.Deletions += f.Deletions
		changed[f.Filename] = true
		if f.PreviousFilename != "" {
			changed[f.PreviousFilename] = true
		}
	}
	for _, f := range draft.PublishableSet(d) {
		if f.Location != nil && changed[f.Location.Path] {
			moved.Touched = append(moved.Touched, f.ID)
		}
	}
	return moved
}

// ActionRefusal is the part of the gates that depends on the chosen action, so a picker can disable an action with
// the same reason publish would give.
func ActionRefusal(action, viewer, author string, d *draft.Draft) error {
	if viewer == author && (action == "approve" || action == "request-changes") {
		verb := "approve it"
		if action == "request-changes" {
			verb = "request changes on it"
		}
		return refusal.New(refusal.OwnPR, fmt.Sprintf("%s is the author of this pull request and cannot %s", viewer, verb),
			"use --action comment")
	}
	if action != "approve" {
		return nil
	}
	blocking := blockingIDs(d)
	if len(blocking) == 0 {
		return nil
	}
	return refusal.New(refusal.Blocking,
		fmt.Sprintf("cannot approve while publishable findings are blocking: %s", strings.Join(blocking, ", ")),
		"use --action comment or --action request-changes, or exclude or unblock the finding in loupe review")
}

// blockingIDs are the publishable findings marked blocking: what refuses approve, and what overrides a verdict.
func blockingIDs(d *draft.Draft) []string {
	var ids []string
	for _, f := range draft.PublishableSet(d) {
		if f.Blocking {
			ids = append(ids, f.ID)
		}
	}
	return ids
}

// StartAction is where the publish step's cursor starts: the agent's verdict, unless the human's decisions contradict
// it or the action is refused. why says in a few words what moved the start off the verdict, and is empty when
// nothing did.
func StartAction(verdict, viewer, author string, d *draft.Draft) (action, why string) {
	if !slices.Contains(Actions, verdict) {
		return "comment", ""
	}
	// Owning the pull request outranks the decisions: no decision makes the verdict available again.
	if refused := Unavailable(verdict, viewer, author, d); refused == ownPullRequest {
		return "comment", refused
	}
	switch blocking := blockingIDs(d); {
	case verdict == "approve" && len(blocking) > 0:
		return "request-changes", blockingPhrase(blocking)
	case verdict == "request-changes" && len(blocking) == 0:
		return "comment", "no published finding is blocking"
	}
	return verdict, ""
}

const ownPullRequest = "your own pull request"

// Unavailable says in a few words why the publish step refuses action, or "" when it does not. ActionRefusal holds
// the whole refusal and its fix, which the step shows when the human picks the action anyway. It refuses only an
// own pull request and an approve over blocking findings.
func Unavailable(action, viewer, author string, d *draft.Draft) string {
	r, ok := refusal.As(ActionRefusal(action, viewer, author, d))
	switch {
	case !ok:
		return ""
	case r.Code == refusal.OwnPR:
		return ownPullRequest
	}
	return blockingPhrase(blockingIDs(d))
}

// blockingPhrase names at most three ids, so a step row stays one line however many findings block.
func blockingPhrase(ids []string) string {
	if len(ids) == 1 {
		return ids[0] + " is blocking"
	}
	if len(ids) > 3 {
		return fmt.Sprintf("%s and %d more are blocking", strings.Join(ids[:2], ", "), len(ids)-2)
	}
	return strings.Join(ids, ", ") + " are blocking"
}

func ReadinessRefusal(d *draft.Draft) error { return draft.ReadinessRefusal(d) }
