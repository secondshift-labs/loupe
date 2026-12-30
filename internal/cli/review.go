package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/secondshift-labs/loupe/internal/draft"
	"github.com/secondshift-labs/loupe/internal/refusal"
	"github.com/secondshift-labs/loupe/internal/render"
	"github.com/secondshift-labs/loupe/internal/run"
	"github.com/secondshift-labs/loupe/internal/style"
	"github.com/secondshift-labs/loupe/internal/tui"
	"github.com/secondshift-labs/loupe/internal/updatecheck"
)

const reviewHelp = `Open the review interface for a run: the human decides each finding with its diff in view.

This command is human-only. An agent MUST NOT operate it, pipe confirmation into it, drive it
through a pseudo-terminal, or start loupe publish. An agent MAY run loupe handoff to start it in
a new terminal pane the human sees, and MUST NOT then send to, read, resize, close or reuse that
pane. It refuses without an interactive terminal on stdin and stdout, and on stderr under --json.

The list shows the summary, readiness counts and every finding. Opening a finding shows its
body above the diff hunk it points at; J and K scroll a hunk taller than its region, and f
shows the whole file's diff. In a finding, a accepts, x excludes, s sends it back with a
note, u restores an excluded finding to pending or reinstates a withdrawn one, accepting
it, and r or d resolves or dismisses its open note. ? lists the keys for the current view.
Every decision is saved immediately and is refused if the finding changed since it was
shown. After a review is sent, review shows its link: o opens it in the browser and any
other key quits. With no key, it quits on its own after LOUPE_CLOSE_SECONDS (default 15;
0 or off waits for a key). The link is printed again once the interface closes.

On a pull request run, review reads the pull request from GitHub as it opens and 60 seconds after each check. The
header tags a pull request that merged, closed or gained commits since capture (PR merged,
PR closed, head moved), and the first time each shows, one notice says so. A failed check
tags it state unknown and changes nothing else, so review works offline and without
credentials. A run captured with --allow-closed is not tagged for being closed.

When publish refuses because a rewrite took the captured commit out of the pull request's
history, review offers to carry the draft to the new head as loupe capture --carry does. y
carries it and shows the new round, where nothing is sent until p again; n keeps the round.

A local run (local#7, from loupe capture) opens in apply mode: each finding leads with what the
agent will do, and nothing reaches GitHub. a accepts, A accepts with a note, x rejects, X rejects
with a reason, and s sends it back with a question.
Once every finding is decided, p returns the decisions to the agent that waits on loupe wait,
and the run then takes no more changes.

The interface draws full screen, so TERM=dumb or a terminal that cannot enter raw mode refuses
with tty. A window smaller than 60x12 shows its size and the size it needs until it grows; q
and ctrl+c quit there, or decline at the confirmation. For its first half second review drops
every key but ctrl+c, so keys typed for another pane as it opens do nothing.

The run is <ref> (owner/repo#123, owner/repo#123@2 or local#7), else LOUPE_RUN, else the pull
request of the current branch in the working directory at its newest round. A local run opens
only when <ref> or LOUPE_RUN names it.

Result (--json), alone on stdout while the interface draws on stderr:
  {"loupe": 1, "ok": true, "command": "review", "run": "owner/repo#123@1",
   "dir": "/path/to/run"}`

func newReviewCmd(deps Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "review [<ref>]",
		Short:   "Decide each finding in the review interface (human-only)",
		Long:    reviewHelp,
		Example: "  loupe review owner/repo#123\n  loupe review owner/repo#123@2\n  loupe review local#7",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runReview(cmd, deps, args)
		},
	}
	return cmd
}

func runReview(cmd *cobra.Command, deps Deps, args []string) error {
	jsonMode := wantJSON(cmd)
	if !interactive(deps, jsonMode) {
		return refusal.New(refusal.TTY, "loupe review needs an interactive terminal on stdin and stdout, and on stderr under --json",
			"run loupe review in an interactive terminal")
	}
	if err := drawable(deps, "review"); err != nil {
		return err
	}
	closeIn, err := closeAfter(deps.Getenv)
	if err != nil {
		return err
	}
	positional := ""
	if len(args) == 1 {
		positional = args[0]
	}
	root, dir, ref, err := resolveRunRoot(cmd, deps, positional)
	if err != nil {
		return err
	}
	// Held for the whole session so loupe handoff can tell the agent the human is still here; released before
	// reviewDone, which only records what the session left behind.
	session, err := run.HoldSession(dir)
	if err != nil {
		return err
	}
	held := &heldRound{dir: dir, ref: ref, session: session}
	// The check reads the round review is on when it publishes, which a carry moves.
	check := func(d *draft.Draft) error { return publishCheck(root, held.ref)(d) }
	published, replayed, returned, err := reviewSession(deps, dir, check, jsonMode, closeIn, held.carry(deps))
	// Every result, an error included, names the round review ended on.
	if held.dir != dir {
		err = errors.Join(err, recordRun(cmd, held.ref, held.dir))
	}
	if err != nil {
		_ = held.release()
		return err
	}
	if err := held.release(); err != nil {
		return err
	}
	return reviewDone(cmd, deps, held.dir, jsonMode, interactiveOutput(deps, jsonMode), published, replayed, returned)
}

// heldRound is the round a review is on and its session there. A carry from the window moves both to the new round.
type heldRound struct {
	dir     string
	ref     run.Ref
	session *run.Session
	// probeErr is why a probe failed, after which the session may be lost and review ends.
	probeErr error
}

func (h *heldRound) release() error {
	if h.session == nil {
		return nil
	}
	err := h.session.Release()
	h.session = nil
	return err
}

// carry runs loupe capture --carry for the window (specs/067-review-carry-prompt). It first records the hand-back, as
// quitting review does. The new round's session is taken before the old one is released, so a handoff finds one of
// them held whenever it probes.
func (h *heldRound) carry(deps Deps) func(context.Context, string) (tui.Carried, error) {
	return func(ctx context.Context, head string) (tui.Carried, error) {
		target, err := run.LoadTarget(h.dir)
		if err != nil {
			return tui.Carried{}, err
		}
		if _, err := draft.RecordHandBack(h.dir, deps.Getenv); err != nil {
			return tui.Carried{}, err
		}
		url := fmt.Sprintf("https://github.com/%s/%s/pull/%d", target.Owner, target.Repo, target.Number)
		var session *run.Session
		hold := func(dir string) (err error) {
			if session, err = run.HoldSession(dir); err != nil {
				return fmt.Errorf("hold the review session on %s after the carry: %w", dir, err)
			}
			return nil
		}
		// A closed pull request still takes a review from the window, as spec 039 allows, so it takes the carry too.
		c, err := capturePR(ctx, deps, captureRequest{url: url, carry: true, allowClosed: true, repo: target.ClonePath, from: target.Round, head: head,
			sessionOpen: h.probe, staged: hold})
		if err != nil {
			if session != nil {
				_ = session.Release()
			}
			switch {
			case h.probeErr != nil:
				// Not a refusal and not a cancel, so review ends rather than going on without the session handoff sees.
				return tui.Carried{}, fmt.Errorf("the review session on %s may be lost: %w", h.dir, h.probeErr)
			// A read of GitHub that the cancel cut short comes back as a github or previous-unreadable refusal. Any
			// other refusal, such as review-open, did not come from the cancel and keeps its fix.
			case errors.Is(err, context.Canceled) || ctx.Err() != nil && cutShort(err):
				// Only a failure the cancel caused reads as one, so a write that failed on its own keeps its error. A
				// cancel that came after the round was renamed into place, as its directory synced, changed things.
				root, rootErr := run.DataRoot(deps.Getenv)
				if rootErr != nil {
					return tui.Carried{}, errors.Join(err, rootErr)
				}
				next := run.RunDir(root, target.Owner, target.Repo, target.Number, target.Round+1)
				if _, statErr := os.Lstat(next); !errors.Is(statErr, fs.ErrNotExist) {
					// Not a clean cancel: a refusal that names the round the human is not on, and wraps no cancel.
					nextRef := run.Ref{Owner: target.Owner, Repo: target.Repo, Number: target.Number, Round: target.Round + 1}
					return tui.Carried{}, refusal.New(refusal.Changed,
						fmt.Sprintf("the carry was canceled, but %s now exists, so this window is no longer on the newest round (%v)", nextRef, errors.Join(err, statErr)),
						"quit, then run loupe review "+nextRef.String())
				}
				return tui.Carried{}, fmt.Errorf("carry canceled: %w", ctx.Err())
			}
			return tui.Carried{}, windowFix(err, target.ClonePath)
		}
		// Held longer, the old session would send a handoff of its round to wait on a round that is never published.
		if err := h.release(); err != nil {
			_ = session.Release()
			return tui.Carried{}, err
		}
		h.dir, h.ref, h.session = c.dir, c.ref, session
		return tui.Carried{Dir: c.dir, Carried: c.carry}, nil
	}
}

// probe reports whether a review other than this one is open on the round, keeping this review's session held.
func (h *heldRound) probe(dir string) (bool, error) {
	// The two can differ in letter case on a case-insensitive volume and still be one directory.
	if same, err := sameDir(dir, h.dir); err != nil || !same {
		return false, errors.Join(fmt.Errorf("the carry probed %s, not the round review is on, %s", dir, h.dir), err)
	}
	alone, err := h.session.Alone()
	h.probeErr = err
	return !alone, err
}

func sameDir(a, b string) (bool, error) {
	ai, err := os.Stat(a)
	if err != nil {
		return false, err
	}
	bi, err := os.Stat(b)
	if err != nil {
		return false, err
	}
	return os.SameFile(ai, bi), nil
}

func cutShort(err error) bool {
	r, ok := refusal.As(err)
	return ok && (r.Code == refusal.GitHub || r.Code == refusal.PreviousUnreadable)
}

// windowFix makes a fix that runs capture work from the shell: the human quits review first, since a carry refuses
// review-open, and runs it in the clone, since the shell may be elsewhere. A fix that names its own --repo keeps it.
func windowFix(err error, clone string) error {
	// The refs a failed fetch left are not named for cleanup: a retry updates them in place, and a removal after that
	// retry would delete the new round's refs.
	var ce *cleanupError
	if errors.As(err, &ce) {
		err = ce.err
	}
	r, ok := refusal.As(err)
	if ok && r.Code == refusal.ReviewOpen {
		// Another window holds the round beside this one, so a capture from the shell would refuse the same way.
		out := *r
		out.Fix = "close the other loupe review of the round, then press p here again"
		return &out
	}
	if !ok || !strings.Contains(r.Fix, "loupe capture") {
		return err
	}
	out := *r
	if !strings.Contains(r.Fix, "quit loupe review") {
		out.Fix = "quit loupe review, then " + r.Fix
	}
	if !strings.Contains(r.Fix, "--repo") {
		out.Fix += ", in the clone at " + shellQuote(clone)
	}
	return &out
}

const (
	closeSecondsEnv     = "LOUPE_CLOSE_SECONDS"
	defaultCloseSeconds = 15
	maxCloseSeconds     = 3600
)

// closeAfter is how long the published screen waits for a key before review quits on its own.
func closeAfter(getenv func(string) string) (time.Duration, error) {
	v := getenv(closeSecondsEnv)
	switch {
	case v == "":
		return defaultCloseSeconds * time.Second, nil
	case strings.EqualFold(v, "off"):
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 || n > maxCloseSeconds {
		return 0, refusal.New(refusal.Usage,
			fmt.Sprintf("%s must be off or an integer from 0 to %d, got %q", closeSecondsEnv, maxCloseSeconds, v),
			fmt.Sprintf("set %s to off or to an integer from 0 to %d, or unset it for %d", closeSecondsEnv, maxCloseSeconds, defaultCloseSeconds))
	}
	return time.Duration(n) * time.Second, nil
}

// updateNotice reads only the cache that the lookup after a command fills, so that opening review never needs the
// network.
func updateNotice(deps Deps) string {
	current := deps.loupeVersion()
	if !updatecheck.Enabled(current, deps.Getenv) {
		return ""
	}
	root, err := run.DataRoot(deps.Getenv)
	if err != nil {
		return ""
	}
	available := updatecheck.Available(current, updatecheck.Cached(updatecheck.CachePath(root)))
	if available == "" {
		return ""
	}
	run, ok := cachedAdvice(deps, root)
	if !ok {
		return ""
	}
	return available + ": run " + run
}

// reviewSession runs the review interface and returns when the human leaves it, with the URL of the review they sent
// or the return they made, if any.
func reviewSession(deps Deps, dir string, check func(*draft.Draft) error, jsonMode bool, closeIn time.Duration, carry func(context.Context, string) (tui.Carried, error)) (string, bool, *tui.Returned, error) {
	ui := interactiveOutput(deps, jsonMode)
	var program *tea.Program
	m, err := tui.New(tui.Config{Dir: dir, UpdateNotice: updateNotice(deps), Getenv: deps.Getenv, Now: deps.Now, Output: ui, GitHub: deps.GitHub,
		WatchPR: true, CheckDraft: check, OpenURL: deps.OpenURL, CloseAfter: closeIn, Screen: deps.Screen,
		Carry: func(ctx context.Context, head string) (tui.Carried, error) {
			defer onHangup(func() { program.Kill() })()
			return carry(ctx, head)
		}})
	if err != nil {
		return "", false, nil, err
	}
	opts := []tea.ProgramOption{tea.WithInput(deps.Stdin), tea.WithOutput(ui)}
	if deps.Screen != nil {
		opts = append(opts, tea.WithWindowSize(deps.Screen.Width, deps.Screen.Height), tea.WithColorProfile(colorprofile.ASCII), tea.WithEnvironment([]string{"TERM=xterm-256color"}))
	}
	program = tea.NewProgram(m, opts...)
	final, err := program.Run()
	m.StopWatching()
	// A signal ends the program even while a confirmed review is being sent; the send still finishes and is recorded.
	m.WaitForSend()
	if err != nil {
		// A signal during a send or a carry ends the program first, and the refusal it left names the way on.
		return "", false, nil, errors.Join(fmt.Errorf("review interface: %w", err), m.Err())
	}
	finalModel, ok := final.(*tui.Model)
	if !ok {
		return "", false, nil, fmt.Errorf("review interface ended with an unexpected model %T", final)
	}
	var returned *tui.Returned
	if r, ok := finalModel.Returned(); ok {
		returned = &r
	}
	return finalModel.PublishedURL(), finalModel.Replayed(), returned, finalModel.Err()
}

// onHangup calls end if the terminal closes before the returned stop runs. The carry needs it because its git runs in a
// session of its own, where a hangup that kills loupe would leave it running.
func onHangup(end func()) (stop func()) {
	hangup, stopped := make(chan os.Signal, 1), make(chan struct{})
	signal.Notify(hangup, syscall.SIGHUP)
	go func() {
		select {
		case <-hangup:
			end()
		case <-stopped:
		}
	}()
	return func() {
		signal.Stop(hangup)
		close(stopped)
	}
}

// reviewDone records the notes the human left open and unanswered so a blocked loupe wait picks them up. Only a
// clean exit gets here; a crash mid-session records nothing until the next clean exit. A review sent in the session
// is named once the full-screen view has closed, so its link stays in the terminal's scrollback, and so is a return.
func reviewDone(cmd *cobra.Command, deps Deps, dir string, jsonMode bool, ui io.Writer, published string, replayed bool, returned *tui.Returned) error {
	handed, err := draft.RecordHandBack(dir, deps.Getenv)
	if err != nil {
		return err
	}
	s := deps.outStyle()
	if jsonMode {
		s = deps.errStyle()
	}
	if published != "" {
		line := publishedLine(s, published)
		if replayed {
			line = s.Emphasis(s.Good).Render(s.Glyphs.Accepted) + " Already published " + s.Link(published, render.ForDisplay(published)) + "; nothing was sent"
		}
		if _, err := fmt.Fprintln(ui, line); err != nil {
			return err
		}
	}
	if returned != nil {
		line := fmt.Sprintf(" Returned to %s: %d accepted, %d rejected.", returned.Applier, returned.Accepted, returned.Rejected)
		if _, err := fmt.Fprintln(ui, s.Emphasis(s.Good).Render(s.Glyphs.Accepted)+line); err != nil {
			return err
		}
	}
	if handed > 0 {
		sentence := fmt.Sprintf("%d %s sent back; a waiting agent picks them up with", handed, plural(handed, "note"))
		if _, err := fmt.Fprintf(ui, "%s %s\n", s.Note.Render(s.Glyphs.Note), next(s, deps.width(), sentence, "loupe feedback")); err != nil {
			return err
		}
	}
	if !jsonMode {
		return nil
	}
	return writeSuccess(deps.Stdout, commandName(cmd), *invocationOf(cmd), nil, map[string]any{})
}

func publishedLine(s style.Style, url string) string {
	return s.Emphasis(s.Good).Render(s.Glyphs.Accepted) + " Published " + s.Link(url, render.ForDisplay(url))
}

var errUnsafeURL = errors.New("the review link is not a plain https URL")

// OpenURL opens a URL with the handler of the platform goos names. Its output goes nowhere, so a browser it starts
// cannot hold a pipe open and keep the wait from returning.
func OpenURL(goos string) func(url string) error {
	return func(url string) error {
		if !style.LinkableURL(url) {
			return errUnsafeURL
		}
		name, err := urlOpener(goos)
		if err != nil {
			return err
		}
		if err := exec.Command(name, url).Run(); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		return nil
	}
}

// urlOpener falls back to wslview because WSL often ships it without xdg-utils.
func urlOpener(goos string) (string, error) {
	if goos == "darwin" {
		return "open", nil
	}
	for _, name := range []string{"xdg-open", "wslview"} {
		if _, err := exec.LookPath(name); err == nil {
			return name, nil
		}
	}
	return "", errors.New("found neither xdg-open nor wslview on PATH")
}

// interactive requires stdin and stdout to be terminals, and stderr too under --json, where interactiveOutput draws.
func interactive(deps Deps, jsonMode bool) bool {
	return deps.IsTerminal() && (!jsonMode || deps.StderrIsTerminal())
}

// interactiveOutput is where a human-only command draws. Under --json stdout carries only the result object, so the
// interface goes to stderr; the terminal check still requires stdout to be a terminal.
func interactiveOutput(deps Deps, jsonMode bool) io.Writer {
	if jsonMode {
		return deps.Stderr
	}
	return deps.Stdout
}

// drawable refuses a terminal the full-screen interface cannot draw on. A test's Screen stands in for raw mode, which
// the pipe it types into cannot enter.
func drawable(deps Deps, command string) error {
	reason := ""
	if deps.Getenv("TERM") == "dumb" {
		reason = "TERM=dumb"
	} else if deps.Screen == nil {
		if err := rawProbe(deps); err != nil {
			reason = fmt.Sprintf("the terminal cannot enter raw mode: %v", err)
		}
	}
	if reason == "" {
		return nil
	}
	return refusal.New(refusal.TTY, fmt.Sprintf("loupe %s draws full screen, and %s", command, reason),
		fmt.Sprintf("run loupe %s in a terminal that can draw full screen", command))
}

func rawProbe(deps Deps) error {
	f, ok := deps.Stdin.(*os.File)
	if !ok {
		return errors.New("stdin is not a terminal file")
	}
	state, err := term.MakeRaw(int(f.Fd()))
	if err != nil {
		return err
	}
	return term.Restore(int(f.Fd()), state)
}
