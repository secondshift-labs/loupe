package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/secondshift-labs/loupe/internal/diff"
	"github.com/secondshift-labs/loupe/internal/refusal"
	"github.com/secondshift-labs/loupe/internal/testutil/gitfail"
	"github.com/secondshift-labs/loupe/internal/testutil/gitrepo"
	"github.com/secondshift-labs/loupe/internal/testutil/refusaltest"
)

func setConfig(t *testing.T, clone string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", clone, "config"}, args...)...)
	cmd.Env = cleanEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git config %v: %v\n%s", args, err, out)
	}
}

func TestParseGitHubURL(t *testing.T) {
	cases := []struct {
		in          string
		owner, repo string
		ok          bool
	}{
		{"https://github.com/o/r", "o", "r", true},
		{"https://github.com/o/r.git", "o", "r", true},
		{"https://github.com/o/r/", "o", "r", true},
		{"git@github.com:o/r.git", "o", "r", true},
		{"ssh://git@github.com/o/r", "o", "r", true},
		{"ssh://git@github.com/o/r.git", "o", "r", true},
		{"https://gitlab.com/o/r", "", "", false},
		{"git@gitlab.com:o/r.git", "", "", false},
		{"gh:o/r", "", "", false},
		{"git://github.com/o/r", "", "", false},
		{"/tmp/remote.git", "", "", false},
		{"https://github.com/o", "", "", false},
		{"https://github.com/o/r/extra", "", "", false},
	}
	for _, c := range cases {
		owner, repo, ok := ParseGitHubURL(c.in)
		if owner != c.owner || repo != c.repo || ok != c.ok {
			t.Errorf("ParseGitHubURL(%q) = %q, %q, %v", c.in, owner, repo, ok)
		}
	}
}

func TestOriginMatchesAccepts(t *testing.T) {
	cases := []struct {
		name   string
		config [][]string
		owner  string
		repo   string
	}{
		{"raw URL rewritten to a mirror", nil, "o", "r"},
		{"insteadOf shorthand", [][]string{{"remote.origin.url", "gh:o/r"}, {"url.https://github.com/.insteadOf", "gh:"}}, "o", "r"},
		{"scp-style ssh", [][]string{{"remote.origin.url", "git@github.com:o/r.git"}}, "o", "r"},
		{"ssh URL", [][]string{{"remote.origin.url", "ssh://git@github.com/o/r"}}, "o", "r"},
		{"case-insensitive", nil, "O", "R"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			repo := gitrepo.New(t, "o", "r", 1)
			for _, kv := range c.config {
				setConfig(t, repo.Dir, kv...)
			}
			if err := OriginMatches(repo.Dir, c.owner, c.repo); err != nil {
				t.Fatalf("OriginMatches refused: %v", err)
			}
		})
	}
}

func TestOriginMatchesRefusesOtherRepository(t *testing.T) {
	repo := gitrepo.New(t, "o", "r", 1)
	err := OriginMatches(repo.Dir, "other", "repo")
	r, ok := refusal.As(err)
	if !ok || r.Code != refusal.Origin {
		t.Fatalf("got %v, want an origin refusal", err)
	}
	if r.Fix != "loupe capture <url> --repo <path>" {
		t.Fatalf("fix %q", r.Fix)
	}
}

func TestFetchPRWritesOnlyLoupeRefs(t *testing.T) {
	repo := gitrepo.New(t, "o", "r", 7)
	before := repo.Snapshot()
	baseRef, headRef := "refs/loupe/o/r/7/1/base", "refs/loupe/o/r/7/1/head"
	if err := FetchPR(t.Context(), repo.Dir, 7, repo.BaseSHA(), baseRef, headRef); err != nil {
		t.Fatal(err)
	}
	after := repo.Snapshot()
	if d := before.DiffIgnoringLoupeRefs(after); len(d) != 0 {
		t.Fatalf("clone changed: %v", d)
	}
	if len(after.Refs) != len(before.Refs)+2 || after.Refs[baseRef] != repo.BaseSHA() || after.Refs[headRef] != repo.HeadSHA() {
		t.Fatalf("refs before %v after %v", before.Refs, after.Refs)
	}
	if _, err := os.Stat(filepath.Join(repo.Dir, ".git", "FETCH_HEAD")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("FETCH_HEAD exists or cannot be checked: %v", err)
	}

	base, err := RevParse(repo.Dir, baseRef)
	if err != nil || base != repo.BaseSHA() {
		t.Fatalf("RevParse base = %q, %v", base, err)
	}
	head, err := RevParse(repo.Dir, headRef)
	if err != nil || head != repo.HeadSHA() {
		t.Fatalf("RevParse head = %q, %v", head, err)
	}

	out, err := Diff(repo.Dir, baseRef, headRef)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := diff.Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.File("src/app.go") == nil || parsed.File("src/added.go") == nil || parsed.File("remove-me.txt") == nil || parsed.File("docs/new-name.md") == nil {
		t.Fatalf("diff files: %s", out)
	}
}

func TestFetchArgsCarryEveryGuard(t *testing.T) {
	want := []string{
		"-c", "core.hooksPath=/dev/null", "-c", "maintenance.auto=false", "-c", "gc.auto=0",
		"-c", "fetch.recurseSubmodules=false", "-c", "submodule.recurse=false",
		"fetch", "--no-tags", "--no-recurse-submodules", "--no-prune", "--no-write-fetch-head", "--no-auto-maintenance", "--refmap=",
		"origin", "+refs/pull/7/head:refs/loupe/o/r/7/1/head", "+abc:refs/loupe/o/r/7/1/base",
	}
	if got := fetchArgs(7, "abc", "refs/loupe/o/r/7/1/base", "refs/loupe/o/r/7/1/head"); !slices.Equal(got, want) {
		t.Fatalf("fetch argv\n got %q\nwant %q", got, want)
	}
}

func TestDiffArgsAreUnchanged(t *testing.T) {
	want := []string{
		"-c", "diff.interHunkContext=0", "-c", "diff.indentHeuristic=true", "-c", "diff.suppressBlankEmpty=false", "diff", "-U3",
		"--diff-algorithm=myers", "--no-relative", "-O" + os.DevNull, "--no-ext-diff", "--no-color", "--no-textconv",
		"--src-prefix=a/", "--dst-prefix=b/", "--submodule=short", "--ignore-submodules=none", "--full-index", "--find-renames", "base...head",
	}
	if got := diffArgs("base", "head"); !slices.Equal(got, want) {
		t.Fatalf("diff argv\n got %q\nwant %q", got, want)
	}
}

// The clone's own config asks for hooks, every tag and pruning; the fetch must honor none of them. With --refmap= there
// is nothing for pruning to remove, so only the argv test notices a missing --no-prune.
func TestFetchPRIgnoresHooksTagsAndPruneConfig(t *testing.T) {
	repo := gitrepo.New(t, "o", "r", 7)
	hooks := t.TempDir()
	marker := filepath.Join(t.TempDir(), "hook-ran")
	hook := "#!/bin/sh\ntouch " + marker + "\n"
	if err := os.WriteFile(filepath.Join(hooks, "reference-transaction"), []byte(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	repo.Git("update-ref", "refs/remotes/origin/gone", "HEAD")
	setConfig(t, repo.Dir, "core.hooksPath", hooks)
	setConfig(t, repo.Dir, "remote.origin.tagOpt", "--tags")
	setConfig(t, repo.Dir, "fetch.prune", "true")
	cmd := exec.Command("git", "-C", repo.RemoteDir, "tag", "v-remote", repo.HeadSHA())
	cmd.Env = cleanEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("tag remote: %v\n%s", err, out)
	}

	before := repo.Snapshot()
	if err := FetchPR(t.Context(), repo.Dir, 7, repo.BaseSHA(), "refs/loupe/o/r/7/1/base", "refs/loupe/o/r/7/1/head"); err != nil {
		t.Fatal(err)
	}
	if d := before.DiffIgnoringLoupeRefs(repo.Snapshot()); len(d) != 0 {
		t.Fatalf("clone changed: %v", d)
	}
	if _, err := os.Stat(marker); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a hook ran or its marker cannot be checked: %v", err)
	}
}

func TestDiffIgnoresUserDiffConfigAndEnvironment(t *testing.T) {
	repo := gitrepo.NewWithBase(t, "o", "r", 7, map[string]string{"notes.txt": "one\ntwo\n\nthree\nfour\n"})
	// A block inserted after a line it repeats is a slider whose hunk position diff.indentHeuristic decides.
	app := make([]string, 0, 43)
	for i := 1; i <= 40; i++ {
		app = append(app, fmt.Sprintf("app line %d", i))
		if i == 20 {
			app = append(app, "\tbody", "", "app line 20")
		}
	}
	app[2], app[37] = "app line 3 changed", "app line 35 changed"
	// The blank line in notes.txt is context, which diff.suppressBlankEmpty would write without its leading space.
	repo.PushHead(map[string]string{"src/app.go": strings.Join(app, "\n") + "\n", "notes.txt": "one\ntwo\n\nthree\nfour, changed\n"})
	baseRef, headRef := "refs/loupe/o/r/7/1/base", "refs/loupe/o/r/7/1/head"
	if err := FetchPR(t.Context(), repo.Dir, 7, repo.BaseSHA(), baseRef, headRef); err != nil {
		t.Fatal(err)
	}
	want, err := Diff(repo.Dir, baseRef, headRef)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(want, []byte("@@ -1,6 +1,6 @@")) {
		t.Fatalf("default diff lacks the three-line context hunk:\n%s", want)
	}

	dir := t.TempDir()
	order := filepath.Join(dir, "order")
	if err := os.WriteFile(order, []byte("src/*\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	global := filepath.Join(dir, "gitconfig")
	config := "[diff]\n\tcontext = 10\n\tinterHunkContext = 30\n\talgorithm = histogram\n\trelative = true\n" +
		"\tnoprefix = true\n\tmnemonicPrefix = true\n\tsuppressBlankEmpty = true\n\trenames = false\n" +
		"\tindentHeuristic = false\n\torderFile = " + order + "\n"
	if err := os.WriteFile(global, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	t.Setenv("GIT_DIFF_OPTS", "-u8")
	got, err := Diff(repo.Dir, baseRef, headRef)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("user config changed the diff:\n%s\nwant:\n%s", got, want)
	}
}

// A user's submodule config changes how git shows a gitlink, or drops it from the diff.
func TestDiffIgnoresUserSubmoduleConfig(t *testing.T) {
	repo := gitrepo.New(t, "o", "r", 7)
	baseRef, headRef := "refs/loupe/o/r/7/1/base", "refs/loupe/o/r/7/1/head"
	if err := FetchPR(t.Context(), repo.Dir, 7, repo.BaseSHA(), baseRef, headRef); err != nil {
		t.Fatal(err)
	}
	env := append(cleanEnv(), "GIT_INDEX_FILE="+filepath.Join(t.TempDir(), "index"))
	git := func(args ...string) string {
		t.Helper()
		out, err := run(repo.Dir, env, nil, args...)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	git("read-tree", headRef)
	git("update-index", "--add", "--cacheinfo", "160000,"+strings.Repeat("ab", 20)+",vendor/lib")
	withGitlink := "refs/loupe/o/r/7/1/gitlink"
	git("update-ref", withGitlink, git("commit-tree", git("write-tree"), "-p", headRef, "-m", "add a submodule"))
	want, err := Diff(repo.Dir, baseRef, withGitlink)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(want, []byte("+Subproject commit "+strings.Repeat("ab", 20))) {
		t.Fatalf("default diff lacks the gitlink:\n%s", want)
	}
	for _, config := range []string{"[diff]\n\tsubmodule = log\n", "[diff]\n\tignoreSubmodules = all\n"} {
		global := filepath.Join(t.TempDir(), "gitconfig")
		if err := os.WriteFile(global, []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("GIT_CONFIG_GLOBAL", global)
		got, err := Diff(repo.Dir, baseRef, withGitlink)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%q changed the diff:\n%s\nwant:\n%s", config, got, want)
		}
	}
}

func TestFetchPRIgnoresGitNamespace(t *testing.T) {
	repo := gitrepo.New(t, "o", "r", 7)
	t.Setenv("GIT_NAMESPACE", "elsewhere")
	baseRef, headRef := "refs/loupe/o/r/7/1/base", "refs/loupe/o/r/7/1/head"
	if err := FetchPR(t.Context(), repo.Dir, 7, repo.BaseSHA(), baseRef, headRef); err != nil {
		t.Fatal(err)
	}
	if after := repo.Snapshot(); after.Refs[baseRef] != repo.BaseSHA() || after.Refs[headRef] != repo.HeadSHA() {
		t.Fatalf("refs after fetch %v", after.Refs)
	}
}

func TestDiffIsAgainstTheMergeBase(t *testing.T) {
	repo := gitrepo.New(t, "o", "r", 7)
	mergeBase := repo.BaseSHA()
	base := repo.PushBase(map[string]string{"README.md": "# widgets, moved on\n"})
	baseRef, headRef := "refs/loupe/o/r/7/1/base", "refs/loupe/o/r/7/1/head"
	if err := FetchPR(t.Context(), repo.Dir, 7, base, baseRef, headRef); err != nil {
		t.Fatal(err)
	}
	got, err := MergeBase(repo.Dir, baseRef, headRef)
	if err != nil || got != mergeBase {
		t.Fatalf("MergeBase = %q, %v; want %s", got, err, mergeBase)
	}
	out, err := Diff(repo.Dir, baseRef, headRef)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := diff.Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.File("README.md") != nil || parsed.File("src/app.go") == nil {
		t.Fatalf("diff is not against the merge base:\n%s", out)
	}
}

func TestFetchPRIgnoresConfiguredFetchRefspecs(t *testing.T) {
	repo := gitrepo.New(t, "o", "r", 7)
	setConfig(t, repo.Dir, "--add", "remote.origin.fetch", "+refs/pull/*/head:refs/remotes/origin/pr/*")
	before := repo.Snapshot()
	if err := FetchPR(t.Context(), repo.Dir, 7, repo.BaseSHA(), "refs/loupe/o/r/7/1/base", "refs/loupe/o/r/7/1/head"); err != nil {
		t.Fatal(err)
	}
	if d := before.DiffIgnoringLoupeRefs(repo.Snapshot()); len(d) != 0 {
		t.Fatalf("clone changed: %v", d)
	}
}

func TestRevParseMissingRef(t *testing.T) {
	repo := gitrepo.New(t, "o", "r", 1)
	if _, err := RevParse(repo.Dir, "refs/loupe/missing"); err == nil {
		t.Fatal("RevParse accepted a missing ref")
	}
}

func TestBlobReadsAFileAtARefAndChangesNothing(t *testing.T) {
	repo := gitrepo.New(t, "o", "r", 7)
	baseRef, headRef := "refs/loupe/o/r/7/1/base", "refs/loupe/o/r/7/1/head"
	if err := FetchPR(t.Context(), repo.Dir, 7, repo.BaseSHA(), baseRef, headRef); err != nil {
		t.Fatal(err)
	}
	before := repo.Snapshot()
	got, err := Blob(repo.Dir, headRef, "src/added.go")
	if err != nil || string(got) != "package src\n\nconst Added = true\n" {
		t.Fatalf("Blob = %q, %v", got, err)
	}
	if _, err := Blob(repo.Dir, headRef, "remove-me.txt"); err == nil {
		t.Fatal("Blob of a path the head deleted returned no error")
	}
	if d := before.DiffIgnoringLoupeRefs(repo.Snapshot()); len(d) != 0 {
		t.Fatalf("clone changed: %v", d)
	}
}

func TestOriginMatchesRefusesACloneWithoutOrigin(t *testing.T) {
	repo := gitrepo.New(t, "o", "r", 1)
	repo.Git("remote", "remove", "origin")
	r := refusaltest.Want(t, OriginMatches(repo.Dir, "o", "r"), refusal.Origin)
	if !strings.HasPrefix(r.Message, repo.Dir+" has no origin remote: ") || r.Fix != "loupe capture <url> --repo <path>" {
		t.Fatalf("refusal %+v", r)
	}
}

// The insteadOf expansion and the upstream lookups return git's failure instead of a guess.
func TestRemoteLookupsReturnTheGitFailure(t *testing.T) {
	for name, call := range map[string]func(dir string) error{
		"OriginMatches expansion": func(dir string) error { return OriginMatches(dir, "o", "r") },
		"RemoteURLs expansion":    func(dir string) error { _, err := RemoteURLs(dir, "origin"); return err },
		"BranchUpstream merge":    func(dir string) error { _, _, err := BranchUpstream(dir, "main"); return err },
	} {
		t.Run(name, func(t *testing.T) {
			repo := gitrepo.New(t, "o", "r", 1)
			pattern := "ls-remote"
			if name == "BranchUpstream merge" {
				pattern = "branch.main.merge"
			}
			gitfail.WhenContains(t, pattern)
			if err := call(repo.Dir); err == nil || !strings.Contains(err.Error(), "injected failure") {
				t.Fatalf("got %v, want the git failure", err)
			}
		})
	}
}

// A review window cancels a carry whose fetch stalls, so the fetch ends with its context (specs/067-review-carry-prompt).
func TestFetchPRStopsWhenItsContextEnds(t *testing.T) {
	repo := gitrepo.New(t, "o", "r", 7)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := FetchPR(ctx, repo.Dir, 7, repo.BaseSHA(), "refs/loupe/o/r/7/1/base", "refs/loupe/o/r/7/1/head"); err == nil {
		t.Fatal("FetchPR with an ended context succeeded")
	}
}

// A git the context killed says so, so a canceled carry is told from a failed one (specs/067-review-carry-prompt).
func TestFetchPRCanceledWrapsTheCancel(t *testing.T) {
	repo := gitrepo.New(t, "o", "r", 7)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := FetchPR(ctx, repo.Dir, 7, repo.BaseSHA(), "refs/loupe/o/r/7/1/base", "refs/loupe/o/r/7/1/head")
	if !errors.Is(err, context.Canceled) {
		t.Errorf("FetchPR after a cancel: %v; want it to wrap context.Canceled", err)
	}
	if err := FetchPR(t.Context(), t.TempDir(), 7, repo.BaseSHA(), "refs/loupe/o/r/7/1/base", "refs/loupe/o/r/7/1/head"); errors.Is(err, context.Canceled) {
		t.Errorf("FetchPR that failed on its own: %v; want no cancel in it", err)
	}
}

// A git the cancel kills while it runs, here through an alias that sleeps, ends at once and says the cancel caused it.
func TestRunContextCanceledWhileGitRuns(t *testing.T) {
	repo := gitrepo.New(t, "o", "r", 7)
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(300*time.Millisecond, cancel)
	start := time.Now()
	_, err := runContext(ctx, repo.Dir, cleanEnv(), nil, "-c", "alias.slow=!sleep 30", "slow")
	if !errors.Is(err, context.Canceled) {
		t.Errorf("git killed by its cancel: %v; want it to wrap context.Canceled", err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("canceled git took %s to end; want its process group killed at once", took)
	}
}

// A transport that ignores SIGTERM, as an ssh command may, outlives git's graceful stop, so a cancel ends with SIGKILL
// to the whole group, even when git exits first (specs/067-review-carry-prompt).
func TestRunContextCancelKillsAChildThatIgnoresTerm(t *testing.T) {
	repo := gitrepo.New(t, "o", "r", 7)
	pidFile := filepath.Join(t.TempDir(), "pid")
	alias := "alias.stubborn=!sh -c \"trap '' TERM; echo \\$\\$ > " + pidFile + "; exec sleep 30\""
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		for {
			if _, err := os.Stat(pidFile); err == nil {
				cancel()
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	if _, err := runContext(ctx, repo.Dir, cleanEnv(), nil, "-c", alias, "stubborn"); !errors.Is(err, context.Canceled) {
		t.Fatalf("runContext: %v; want it canceled", err)
	}
	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("child %d that ignores SIGTERM still runs after the cancel returned", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
