// Command loupe-demo runs loupe against seeded review runs and an in-memory GitHub, so the review interface and the
// whole publish flow can be tried by hand without a pull request, credentials or network. It is not released.
//
// Usage: loupe-demo [loupe arguments]. With none it runs `loupe review acme/widgets#42`. The runs are:
//
//   - acme/widgets#42: mid-review, with every disposition and an open note with a reply
//   - acme/widgets#43: ready to publish; approve is unavailable because a blocking finding is included
//   - acme/widgets#44: ready to publish, and the pull request head moved three commits since capture
//   - acme/widgets:local#1: a local run in apply mode, a plan and a code file captured with --files, every finding
//     pending and one a question with no proposal
//
// Every run starts from a fresh temporary LOUPE_HOME, deleted when the command returns; a demo killed by a signal
// leaves its loupe-demo-* directory in the system temp directory.
//
// LOUPE_DEMO_HOME=<dir> keeps the data root instead: the first command seeds it and later ones reuse it with whatever
// was decided.
//
// LOUPE_DEMO_PR_STATE=merged or closed makes every pull request report that state, so review's header tag and the
// confirmation show it.
//
// loupe-demo body prints the review body #43 publishes with the walkthrough tape's message, the input
// scripts/review-screenshot.sh posts to render the README's picture of a published review. loupe-demo body --sticky
// prints the body an unattended sticky review holds after its third round, for the CI page's picture.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"golang.org/x/term"

	"github.com/secondshift-labs/loupe/internal/cli"
	"github.com/secondshift-labs/loupe/internal/diff"
	"github.com/secondshift-labs/loupe/internal/draft"
	"github.com/secondshift-labs/loupe/internal/pane"
	"github.com/secondshift-labs/loupe/internal/publish"
	"github.com/secondshift-labs/loupe/internal/render"
	"github.com/secondshift-labs/loupe/internal/testutil/fakegh"
)

func main() {
	os.Exit(demo(os.Args[1:]))
}

// demoMarker marks a data root the demo seeded. A non-empty root without it is never written, so LOUPE_DEMO_HOME
// cannot seed into real runs and a real LOUPE_HOME is never mistaken for a demo one.
const demoMarker = ".loupe-demo"

func demo(args []string) int {
	if len(args) > 0 && args[0] == "body" {
		compose := demoBody
		switch {
		case len(args) == 2 && args[1] == "--sticky":
			compose = demoStickyBody
		case len(args) != 1:
			return fail(fmt.Errorf("usage: loupe-demo body [--sticky]"))
		}
		body, err := compose(time.Now())
		if err != nil {
			return fail(err)
		}
		_, _ = fmt.Fprint(os.Stdout, body)
		return 0
	}
	home, keep, err := demoHome(os.Getenv)
	if err != nil {
		return fail(err)
	}
	if !keep {
		defer func() { _ = os.RemoveAll(home) }()
	}
	// go-gh reads the gh config directory even with a token; the developer's own MUST NOT be touched.
	if err := os.Setenv("GH_CONFIG_DIR", filepath.Join(home, "gh")); err != nil {
		return fail(err)
	}
	gh, stop := fakegh.Start()
	defer stop()
	if err := prepare(home, gh, time.Now(), keep, os.Getenv("LOUPE_DEMO_PR_STATE")); err != nil {
		return fail(err)
	}
	if len(args) == 0 {
		args = []string{"review", "acme/widgets#42"}
	}
	wd, err := os.Getwd()
	if err != nil {
		return fail(err)
	}
	deps := cli.Deps{
		Stdin:  os.Stdin,
		Stdout: os.Stdout,
		Stderr: os.Stderr,
		Getenv: func(key string) string {
			if key == "LOUPE_HOME" {
				return home
			}
			return os.Getenv(key)
		},
		Now:              time.Now,
		WorkDir:          wd,
		GitHub:           gh.NewClient,
		IsTerminal:       func() bool { return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd())) },
		StderrIsTerminal: func() bool { return term.IsTerminal(int(os.Stderr.Fd())) },
		TTYWidth:         pane.TTYWidth,
		GOOS:             runtime.GOOS,
		OpenURL:          cli.OpenURL(runtime.GOOS),
		TermWidth: func() int {
			w, _, err := term.GetSize(int(os.Stdout.Fd()))
			if err != nil {
				return 80
			}
			return w
		},
	}
	code := cli.Execute(deps, args)
	_, _ = fmt.Fprintf(os.Stderr, "loupe-demo: the fake GitHub received %d review %s; nothing left this machine\n",
		gh.CreateCount(), plural(gh.CreateCount(), "request"))
	return code
}

// demoHome picks the data root: LOUPE_DEMO_HOME when set, a LOUPE_HOME the demo seeded, else a temporary one. keep
// reports whether it outlives the command.
func demoHome(getenv func(string) string) (home string, keep bool, err error) {
	if dir := getenv("LOUPE_DEMO_HOME"); dir != "" {
		if home, err = filepath.Abs(dir); err != nil {
			return "", false, err
		}
		entries, err := os.ReadDir(home)
		if err != nil && !os.IsNotExist(err) {
			return "", false, err
		}
		if len(entries) > 0 && !isDemoHome(home) {
			return "", false, fmt.Errorf("LOUPE_DEMO_HOME %s is not empty and has no loupe-demo marker, which a seed that failed partway also leaves; remove it or point it at a new directory", home)
		}
		return home, true, os.MkdirAll(home, 0o700)
	}
	// loupe handoff passes the root to its pane as LOUPE_HOME, so a loupe-demo started there reuses it and review and
	// publish in the pane still talk to the fake GitHub.
	if dir := getenv("LOUPE_HOME"); dir != "" && isDemoHome(dir) {
		return dir, true, nil
	}
	home, err = os.MkdirTemp("", "loupe-demo-")
	return home, false, err
}

func isDemoHome(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, demoMarker))
	return err == nil
}

// prepare configures the fake GitHub, which lives only as long as this process, and writes the runs unless a kept
// root already holds them.
func prepare(home string, gh *fakegh.Server, now time.Time, keep bool, prState string) error {
	writeRuns := !keep || !isDemoHome(home)
	if err := seed(home, gh, now, writeRuns, prState); err != nil {
		return err
	}
	if keep && writeRuns {
		return os.WriteFile(filepath.Join(home, demoMarker), nil, 0o600)
	}
	return nil
}

// demoMessage is the opening docs/tapes/walkthrough.tape types, so the terminal and GitHub pictures show one review.
const demoMessage = "The cache bug blocks this one; the rest can land."

// demoBody composes #43 as publish would send it by default, under a fixed publication id so the body is the same
// on every run.
func demoBody(now time.Time) (string, error) {
	parsed, err := diff.Parse([]byte(demoDiff))
	if err != nil {
		return "", fmt.Errorf("parse the demo diff: %w", err)
	}
	target, d, err := demoRun(parsed, 43, "", readyToPublish(now), now)
	if err != nil {
		return "", err
	}
	env, err := publish.Build(publish.BuildInput{Target: target, Round: 1, Draft: d, Viewer: viewer, Action: "comment",
		Inline: "none", PublicationID: "00000000-0000-4000-8000-000000000000", Message: demoMessage})
	if err != nil {
		return "", err
	}
	return env.Body, nil
}

// stickyNote is the hint a pipeline passes with --note, shown under the newest round only.
const stickyNote = "Add the `ai-review` label to ask for another round."

// stickyRounds are the rounds demoStickyBody publishes, each at a new head that fixed some of what the round before
// found, so the collapsed rounds show the counts falling. The numbers index findings.
var stickyRounds = []struct {
	head     string
	findings []int
	summary  string
	risk     *draft.Risk
}{
	{headSHA, []int{0, 1, 2, 3, 4}, summary, demoRisk},
	{movedSHA, []int{0, 2, 3}, "The expiry fix resolves the blocking finding, and the size limit is now documented. " +
		"The lock held across the network call, the metrics reset and the untested 304 path remain.",
		&draft.Risk{Tier: draft.RiskNotHigh, Reasons: []string{"The remaining changes touch metrics and docs only"}}},
	{"5f5f5f5f5f5f5f5f5f5f5f5f5f5f5f5f5f5f5f5f", []int{0, 2}, "The 304 path now has a test. Two findings remain, and " +
		"neither blocks: the lock held across the network call, and the metrics reset on every scrape.",
		&draft.Risk{Tier: draft.RiskNotHigh}},
}

// demoStickyBody composes #43 as an unattended sticky pipeline would after three rounds. Each round reads the body
// before it back the way publish does, so the collapsed rounds are the ones a real edit would carry.
func demoStickyBody(now time.Time) (string, error) {
	parsed, err := diff.Parse([]byte(demoDiff))
	if err != nil {
		return "", fmt.Errorf("parse the demo diff: %w", err)
	}
	body := ""
	for i, r := range stickyRounds {
		round := i + 1
		sticky := &publish.StickyBuild{Rounds: 1}
		if body != "" {
			earlier, rounds, err := render.ReadSticky(body)
			if err != nil {
				return "", fmt.Errorf("read round %d back: %w", round-1, err)
			}
			sticky = &publish.StickyBuild{Rounds: rounds + 1, Earlier: earlier}
		}
		d := draft.NewEmpty()
		in := make([]draft.FindingInput, 0, len(r.findings))
		for _, n := range r.findings {
			in = append(in, findings[n])
		}
		if _, err := draft.Add(d, in, parsed, draft.Rules{}, draft.ByAgent, now); err != nil {
			return "", fmt.Errorf("add round %d's findings: %w", round, err)
		}
		d.Summary, d.Lenses, d.Risk = r.summary, demoLenses, r.risk
		note := ""
		if round == len(stickyRounds) {
			note = stickyNote
		}
		env, err := publish.Build(publish.BuildInput{Target: demoTarget(43, r.head, round, now), Round: round, Draft: d,
			Viewer: viewer, Action: "comment", Inline: "none", Unattended: true,
			PublicationID: fmt.Sprintf("00000000-0000-4000-8000-%012d", round), Sticky: sticky, Note: note})
		if err != nil {
			return "", fmt.Errorf("compose round %d: %w", round, err)
		}
		body = env.Body
	}
	return body, nil
}

func fail(err error) int {
	_, _ = fmt.Fprintf(os.Stderr, "loupe-demo: %v\n", err)
	return 1
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}
