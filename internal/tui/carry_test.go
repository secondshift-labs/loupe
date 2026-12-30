package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/teatest/v2"

	"github.com/secondshift-labs/loupe/internal/diff"
	"github.com/secondshift-labs/loupe/internal/draft"
	"github.com/secondshift-labs/loupe/internal/github"
	"github.com/secondshift-labs/loupe/internal/refusal"
	"github.com/secondshift-labs/loupe/internal/run"
	"github.com/secondshift-labs/loupe/internal/style"
)

// rewrittenHead is the head a force-push left the pull request at; the captured 1111111 is no longer in its history.
const rewrittenHead = "9999999999999999999999999999999999999999"

// shiftedDiff is the multi-hunk diff with every hunk two lines lower on the new side, as a rebase onto a base that
// gained two lines above them leaves it.
func shiftedDiff(t *testing.T) []byte {
	t.Helper()
	s := string(multiHunkDiff(t))
	for _, r := range [][2]string{{"+1,6 @@", "+3,6 @@"}, {"+18,7 @@", "+20,7 @@"}, {"+34,7 @@", "+36,7 @@"}} {
		s = strings.Replace(s, r[0], r[1], 1)
	}
	return []byte(s)
}

// droppedDiff is the multi-hunk diff without its second hunk, as a rewrite that took the insertion out leaves it.
func droppedDiff(t *testing.T) []byte {
	t.Helper()
	s := string(multiHunkDiff(t))
	start := strings.Index(s, "@@ -18,6")
	end := strings.Index(s, "@@ -33,7")
	return []byte(s[:start] + strings.Replace(s[end:], "+34,7 @@", "+33,7 @@", 1))
}

// carryTo stands in for loupe capture --carry: it writes round 2 of the pull request at rewrittenHead over newDiff,
// with the draft draft.Carry makes of round 1's, and counts its calls.
func carryTo(t *testing.T, from string, newDiff []byte, calls *atomic.Int32) func(context.Context, string) (Carried, error) {
	t.Helper()
	return func(_ context.Context, head string) (Carried, error) {
		if head != rewrittenHead {
			return Carried{}, fmt.Errorf("carry to %s; the offer named %s", head, rewrittenHead)
		}
		calls.Add(1)
		target, err := run.LoadTarget(from)
		if err != nil {
			return Carried{}, err
		}
		oldDiff, err := run.LoadDiff(from, target)
		if err != nil {
			return Carried{}, err
		}
		d, err := draft.Load(from)
		if err != nil {
			return Carried{}, err
		}
		parsed, err := diff.Parse(newDiff)
		if err != nil {
			return Carried{}, err
		}
		carried := draft.Carry(d, oldDiff, parsed)
		target.Round, target.PreviousRound, target.HeadSHA, target.DiffSHA256 = 2, 1, rewrittenHead, run.DiffSHA256(newDiff)
		dir := filepath.Join(filepath.Dir(from), "2")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return Carried{}, err
		}
		for name, v := range map[string]any{"target.json": target, "draft.json": d} {
			if err := run.WriteJSONAtomic(filepath.Join(dir, name), v); err != nil {
				return Carried{}, err
			}
		}
		if err := run.WriteFileAtomic(filepath.Join(dir, "pr.diff"), newDiff); err != nil {
			return Carried{}, err
		}
		return Carried{Dir: dir, Carried: carried}, nil
	}
}

// reachOffer publishes and waits for the refusal's offer.
func reachOffer(t *testing.T, tm *teatest.TestModel) {
	t.Helper()
	waitFor(t, tm, "3/3 decided")
	tm.Type("p")
	waitFor(t, tm, "> comment")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "> none")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "Head moved", "1111111", "9999999", "y carries")
}

func finalModel(t *testing.T, tm *teatest.TestModel) *Model {
	t.Helper()
	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	m, ok := tm.FinalModel(t).(*Model)
	if !ok {
		t.Fatal("final model is not *Model")
	}
	return m
}

func TestCarryOfferKeepsTheRoundOnNo(t *testing.T) {
	for _, key := range []tea.KeyPressMsg{runes("n"), {Code: tea.KeyEscape}} {
		t.Run(key.String(), func(t *testing.T) {
			var calls atomic.Int32
			dir := readyFixture(t, "reviewer", "author")
			gh := newPublishFake(t)
			gh.SetHead("acme", "widgets", 42, rewrittenHead)
			tm := startPublishAppCfg(t, dir, gh, func(c *Config) { c.Carry = carryTo(t, dir, shiftedDiff(t), &calls) })
			reachOffer(t, tm)
			tm.Send(key)
			waitFor(t, tm, "carry canceled; nothing changed")
			m := finalModel(t, tm)
			if calls.Load() != 0 {
				t.Errorf("carry ran %d times", calls.Load())
			}
			if m.cfg.Dir != dir {
				t.Errorf("review moved to %s", m.cfg.Dir)
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "2")); !os.IsNotExist(err) {
				t.Errorf("round 2 exists: %v", err)
			}
		})
	}
}

func TestCarryMovesTheDecisionsAndReturnsToTheDraft(t *testing.T) {
	var calls atomic.Int32
	dir := readyFixture(t, "reviewer", "author")
	gh := newPublishFake(t)
	gh.SetHead("acme", "widgets", 42, rewrittenHead)
	tm := startPublishAppCfg(t, dir, gh, func(c *Config) { c.Carry = carryTo(t, dir, shiftedDiff(t), &calls) })
	reachOffer(t, tm)
	tm.Type("y")
	waitFor(t, tm, "carried to acme/widgets#42@2 at 9999999", "2 moved", "3/3 decided")
	m := finalModel(t, tm)
	if calls.Load() != 1 {
		t.Errorf("carry ran %d times; want once", calls.Load())
	}
	if want := filepath.Join(filepath.Dir(dir), "2"); m.cfg.Dir != want || m.target.Round != 2 || m.target.HeadSHA != rewrittenHead {
		t.Errorf("review is on %s round %d at %s; want %s round 2 at %s", m.cfg.Dir, m.target.Round, m.target.HeadSHA, want, rewrittenHead)
	}
	if m.view != viewList {
		t.Errorf("view %v; want the list, since nothing is sent until the human publishes again", m.view)
	}
	if got := m.draft.Findings[0].Location.Line; got != 5 {
		t.Errorf("f-001 at line %d; want 5, moved with its hunk", got)
	}
}

func TestCarryBringsADroppedFindingBackToDecide(t *testing.T) {
	var calls atomic.Int32
	dir := readyFixture(t, "reviewer", "author")
	gh := newPublishFake(t)
	gh.SetHead("acme", "widgets", 42, rewrittenHead)
	tm := startPublishAppCfg(t, dir, gh, func(c *Config) { c.Carry = carryTo(t, dir, droppedDiff(t), &calls) })
	reachOffer(t, tm)
	tm.Type("y")
	// The general f-003 loses its acceptance too, since the pull request's changes are no longer the ones reviewed.
	waitFor(t, tm, "carried to acme/widgets#42@2 at 9999999", "2 to decide again", "verdict and risk cleared", "1/3 decided")
	// The finding the carry could not place is pending, so publish refuses before anything is composed.
	tm.Type("p")
	waitFor(t, tm, "the draft is not ready: pending findings f-002, f-003")
	m := finalModel(t, tm)
	if f := m.draft.Findings[1]; !f.General || f.Rev != 2 {
		t.Errorf("f-002 general %v at rev %d; want a general finding at rev 2", f.General, f.Rev)
	}
	if _, decided := m.draft.Decisions["f-002"]; decided {
		t.Error("f-002 kept its decision although its lines left the diff")
	}
}

func TestCarryRefusedStaysOnTheRound(t *testing.T) {
	dir := readyFixture(t, "reviewer", "author")
	gh := newPublishFake(t)
	gh.SetHead("acme", "widgets", 42, rewrittenHead)
	refuse := func(context.Context, string) (Carried, error) {
		return Carried{}, refusal.New(refusal.ReviewOpen, "loupe review is open for acme/widgets#42@1, so decisions made there could be left behind",
			"finish or quit loupe review of acme/widgets#42@1, then run loupe capture https://github.com/acme/widgets/pull/42 --carry again")
	}
	tm := startPublishAppCfg(t, dir, gh, func(c *Config) { c.Carry = refuse })
	reachOffer(t, tm)
	tm.Type("y")
	waitFor(t, tm, "loupe review is open for acme/widgets#42@1")
	m := finalModel(t, tm)
	if m.cfg.Dir != dir || m.target.Round != 1 || m.view != viewList {
		t.Errorf("review on %s round %d view %v; want round 1's list", m.cfg.Dir, m.target.Round, m.view)
	}
}

func TestNoCarryOfferWithoutACarry(t *testing.T) {
	dir := readyFixture(t, "reviewer", "author")
	gh := newPublishFake(t)
	gh.SetHead("acme", "widgets", 42, rewrittenHead)
	tm := startPublishAppCfg(t, dir, gh, func(*Config) {})
	waitFor(t, tm, "3/3 decided")
	tm.Type("p")
	waitFor(t, tm, "> comment")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "> none")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "no longer in the pull request's history", "--carry")
	if view := viewOf(t, tm); strings.Contains(view, "Head moved") {
		t.Errorf("offer shown without a carry:\n%s", view)
	}
}

// At the smallest window review draws, the offer still says what y does and that nothing is sent.
func TestCarryOfferFitsTheSmallestWindow(t *testing.T) {
	m := modelOf(t, readyFixture(t, "reviewer", "author"), testEnv, 60, 12)
	m.carryHead, m.view = rewrittenHead, viewCarry
	view := ansi.Strip(m.View().Content)
	for _, want := range []string{"Head moved", "1111111", "9999999", "y carries", "round", "Nothing", "the same", "left the diff", "y carry"} {
		if !strings.Contains(view, want) {
			t.Errorf("60x12 offer lacks %q:\n%s", want, view)
		}
	}
}

// A head that moved again while the offer was open may hold the captured commit again, so the carry's refusal is a
// notice and publish decides afresh, rather than a second offer.
func TestCarryRefusedForAHeadThatMovedAgainOffersNothing(t *testing.T) {
	dir := readyFixture(t, "reviewer", "author")
	gh := newPublishFake(t)
	gh.SetHead("acme", "widgets", 42, rewrittenHead)
	var heads []string
	moved := func(_ context.Context, head string) (Carried, error) {
		heads = append(heads, head)
		return Carried{}, refusal.New(refusal.HeadMoved, "the pull request head moved again, to 8888888888888888888888888888888888888888",
			"publish again, which checks the new head")
	}
	tm := startPublishAppCfg(t, dir, gh, func(c *Config) { c.Carry = moved })
	reachOffer(t, tm)
	tm.Type("y")
	waitFor(t, tm, "head moved again", "publish again")
	m := finalModel(t, tm)
	if m.view != viewList || m.cfg.Dir != dir || len(heads) != 1 || heads[0] != rewrittenHead {
		t.Errorf("view %v on %s after carries to %v; want round 1's list after one carry to %s", m.view, m.cfg.Dir, heads, rewrittenHead)
	}
}

// A check that started before a carry answers for the old round's pull request state, which would tag the new round.
func TestPRCheckFromThePreviousRoundIsDropped(t *testing.T) {
	m := newModel(t, newFixture(t))
	m.target.Round, m.target.HeadSHA = 2, rewrittenHead
	m.applyPR(prResultMsg{pr: github.PullRequest{HeadSHA: "1111111111111111111111111111111111111111", State: "open"}, round: 1})
	if m.live.checked || m.prTag() != "" {
		t.Errorf("live %+v tag %q; want the old round's answer dropped", m.live, m.prTag())
	}
}

// A signal can end review while a carry runs; the command waits for it, and a failed one is the command's error.
func TestWaitForSendReportsACarryThatFailed(t *testing.T) {
	m := newModel(t, newFixture(t))
	done := make(chan struct{})
	result := &carryDone{}
	m.carrying, m.carryEnded, m.carryResult = true, done, result
	waited := make(chan struct{})
	go func() {
		m.WaitForSend()
		close(waited)
	}()
	select {
	case <-waited:
		t.Fatal("WaitForSend returned while the carry ran")
	case <-time.After(50 * time.Millisecond):
	}
	result.err = errors.New("git fetch failed")
	close(done)
	<-waited
	if m.Err() == nil || m.Err().Error() != "git fetch failed" {
		t.Errorf("Err() = %v; want the carry's error", m.Err())
	}
}

// ctrl+c ends a carry that waits on the network, and nothing changes.
func TestCtrlCCancelsARunningCarry(t *testing.T) {
	dir := readyFixture(t, "reviewer", "author")
	gh := newPublishFake(t)
	gh.SetHead("acme", "widgets", 42, rewrittenHead)
	stalled := func(ctx context.Context, _ string) (Carried, error) {
		<-ctx.Done()
		return Carried{}, fmt.Errorf("carry canceled: %w", ctx.Err())
	}
	tm := startPublishAppCfg(t, dir, gh, func(c *Config) { c.Carry = stalled })
	reachOffer(t, tm)
	tm.Type("y")
	waitFor(t, tm, "ctrl+c cancel")
	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	waitFor(t, tm, "carry canceled; nothing changed")
	tm.Type("q")
	m, ok := tm.FinalModel(t).(*Model)
	if !ok {
		t.Fatal("final model is not *Model")
	}
	if m.Err() != nil || m.cfg.Dir != dir || m.target.Round != 1 {
		t.Errorf("err %v on %s round %d; want round 1 with no error", m.Err(), m.cfg.Dir, m.target.Round)
	}
}

// Below 60x12 a small window turns q into ctrl+c, so a carry reads the key first: only ctrl+c cancels it.
func TestSmallWindowQDoesNotCancelACarry(t *testing.T) {
	m := modelOf(t, newFixture(t), testEnv, 40, 8)
	canceled := false
	m.carrying, m.view, m.carryCancel = true, viewPublishing, func() { canceled = true }
	update(t, m, keyOf("q"))
	if canceled || m.carryCanceled {
		t.Fatal("q canceled the carry in a small window")
	}
	update(t, m, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if !canceled {
		t.Error("ctrl+c did not cancel the carry")
	}
}

func TestCarryOfferNeedsACarryRefusal(t *testing.T) {
	m := newModel(t, readyFixture(t, "reviewer", "author"))
	m.cfg.Carry = func(context.Context, string) (Carried, error) { return Carried{}, nil }
	if m.offerCarry(refusal.New(refusal.Changed, "the draft changed", "loupe review")) || m.view == viewCarry {
		t.Error("offered a carry for a refusal that is not a rewritten history")
	}
}

func TestCarryFinishedEndsReviewOnAFailureThatIsNoRefusal(t *testing.T) {
	m := newModel(t, newFixture(t))
	m.carrying = true
	m.carryFinished(carryDone{err: errors.New("disk full")})
	if m.Err() == nil || m.Err().Error() != "disk full" {
		t.Errorf("Err() = %v; want the carry's failure", m.Err())
	}
	m = newModel(t, newFixture(t))
	m.carryFinished(carryDone{carried: Carried{Dir: t.TempDir()}})
	if m.Err() == nil {
		t.Error("a carried round that cannot be read did not end review")
	}
}

// An agent can write to the round while its carry runs, so the notice of a carry that stopped names that change too.
func TestCarryThatStoppedNamesWhatChangedMeanwhile(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"canceled": {fmt.Errorf("carry canceled: %w", context.Canceled), "carry canceled; nothing changed"},
		"refused":  {refusal.New(refusal.Changed, "round 2 is newer", "quit"), "round 2 is newer"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := newFixture(t)
			m := newModel(t, dir)
			if _, err := draft.Mutate(dir, "summary", nil, func(string) string { return "" }, func(d *draft.Draft) error {
				d.Summary = "Rewritten by the agent."
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			m.carryFinished(carryDone{err: tc.err})
			if m.Err() != nil || !strings.Contains(m.notice, tc.want) || !strings.Contains(m.notice, "; ") || m.draft.Summary != "Rewritten by the agent." {
				t.Errorf("notice %q, summary %q, err %v; want %q and the draft change", m.notice, m.draft.Summary, m.Err(), tc.want)
			}
		})
	}
}

// A round captured closed never warns that the pull request closed, so the carry that records the close says it.
func TestCarrySaysThatThePullRequestClosedSinceTheOldRound(t *testing.T) {
	for _, tc := range []struct {
		was, now string
		want     bool
	}{{"open", "closed", true}, {"", "closed", true}, {"closed", "closed", false}, {"open", "open", false}} {
		t.Run(tc.was+" to "+tc.now, func(t *testing.T) {
			dir := newFixture(t)
			m := newModel(t, dir)
			target, err := run.LoadTarget(dir)
			if err != nil {
				t.Fatal(err)
			}
			target.PRState = tc.now
			if err := run.WriteJSONAtomic(filepath.Join(dir, "target.json"), target); err != nil {
				t.Fatal(err)
			}
			m.target.PRState = tc.was
			m.carryFinished(carryDone{carried: Carried{Dir: dir, Carried: draft.Carried{Same: true}}})
			if m.Err() != nil {
				t.Fatal(m.Err())
			}
			if got := strings.Contains(m.notice, "the pull request is closed"); got != tc.want {
				t.Errorf("notice %q; want the close named: %v", m.notice, tc.want)
			}
		})
	}
}

func TestCarriedNoticeCountsTheAssessmentsToRecheck(t *testing.T) {
	kind, text := carriedNotice("acme/widgets#42@2", rewrittenHead, draft.Carried{Same: true, Recheck: []string{"r1", "r2"}})
	if kind != style.Warn || text != "carried to acme/widgets#42@2 at 9999999: 2 assessments to recheck: loupe assess" {
		t.Errorf("notice %v %q", kind, text)
	}
	if kind, _ := carriedNotice("acme/widgets#42@2", rewrittenHead, draft.Carried{Same: true}); kind != style.Good {
		t.Errorf("a carry with nothing to look at again warns: %v", kind)
	}
}

func TestCarryOfferShortensForAShortPane(t *testing.T) {
	m := modelOf(t, readyFixture(t, "reviewer", "author"), testEnv, 60, 12)
	m.carryHead, m.view = rewrittenHead, viewCarry
	if footer := ansi.Strip(strings.Join(m.viewFooter(), " ")); !strings.Contains(footer, "y carry") {
		t.Errorf("footer %q; want the carry's keys", footer)
	}
	for _, height := range []int{9, 7} {
		m.height = height
		if view := ansi.Strip(m.carryView()); !strings.Contains(view, "Head moved") {
			t.Errorf("height %d: offer lacks its title:\n%s", height, view)
		}
	}
}
