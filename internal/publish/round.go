package publish

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/secondshift-labs/loupe/internal/github"
	"github.com/secondshift-labs/loupe/internal/refusal"
	"github.com/secondshift-labs/loupe/internal/render"
	"github.com/secondshift-labs/loupe/internal/run"
)

// publishedRound is the review's position among the pull request's publications, so a round abandoned unpublished
// leaves no gap in the numbers readers see. An attempt counts because its review may already be on GitHub, and other
// rounds count rather than earlier ones so an older round published after a newer one still numbers last.
func publishedRound(root string, target run.Target) (int, error) {
	rounds, err := run.Rounds(root, target.Owner, target.Repo, target.Number)
	if err != nil {
		return 0, err
	}
	position := 1
	for _, round := range rounds {
		if round == target.Round {
			continue
		}
		dir := run.RunDir(root, target.Owner, target.Repo, target.Number, round)
		receipt, err := run.HasReceipt(dir)
		if err != nil {
			return 0, err
		}
		attempt, err := hasAttempt(dir)
		if err != nil {
			return 0, err
		}
		if receipt || attempt {
			position++
		}
	}
	return position, nil
}

// unattendedRound counts a pull request's own bot loupe reviews, since a fresh data root has no local round state to
// number a pipeline's reviews from. It counts any App posting loupe reviews, not only the one publishing now, and a
// sticky review counts every round published into it.
func unattendedRound(reviews []github.Review) int {
	count := 1
	for _, r := range reviews {
		if r.State != "PENDING" && strings.HasSuffix(r.User, "[bot]") && strings.Contains(r.Body, render.MetaPrefix) {
			rounds, _ := render.StickyRounds(r.Body)
			count += max(rounds, 1)
		}
	}
	return count
}

// listReviews refuses rather than guessing when the list cannot be read; purpose finishes "could not list the reviews
// on <pr> to …".
func listReviews(ctx context.Context, client github.Client, target run.Target, purpose string) ([]github.Review, error) {
	reviews, err := client.ListReviews(ctx, target.Owner, target.Repo, target.Number)
	if err != nil {
		if _, ok := refusal.As(err); ok {
			return nil, err
		}
		prURL := fmt.Sprintf("https://github.com/%s/%s/pull/%d", target.Owner, target.Repo, target.Number)
		return nil, refusal.New(refusal.GitHub,
			fmt.Sprintf("could not list the reviews on %s to %s; nothing was sent: %v", prURL, purpose, err),
			fmt.Sprintf("retry loupe publish; check network access to api.github.com; the pull request is %s", prURL))
	}
	return reviews, nil
}

// hasAttempt only stats, so a corrupt attempt in another round cannot refuse this publish.
func hasAttempt(dir string) (bool, error) {
	path := filepath.Join(dir, attemptFile)
	_, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, run.RecordRefusal(path, err)
	}
	return true, nil
}
