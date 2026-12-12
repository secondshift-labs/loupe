// Package gitx runs the few git commands loupe needs against the user's clone.
package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/secondshift-labs/loupe/internal/gitenv"
	"github.com/secondshift-labs/loupe/internal/refusal"
)

// GIT_DIFF_OPTS outranks -U on the command line, and GIT_NAMESPACE hides refs/pull from an upload-pack that inherits it.
func cleanEnv() []string {
	return append(gitenv.WithoutRepo(os.Environ(), "GIT_DIFF_OPTS", "GIT_NAMESPACE", "GIT_TERMINAL_PROMPT"), "GIT_TERMINAL_PROMPT=0")
}

func git(clone string, args ...string) ([]byte, error) {
	return run(clone, cleanEnv(), nil, args...)
}

// gitContext is git that ends with ctx. In a partial clone even a diff or a blob read can fetch from the remote.
func gitContext(ctx context.Context, clone string, args ...string) ([]byte, error) {
	return runContext(ctx, clone, cleanEnv(), nil, args...)
}

func run(clone string, env []string, stdin []byte, args ...string) ([]byte, error) {
	return runContext(context.Background(), clone, env, stdin, args...)
}

// fetchWaitDelay bounds how long a canceled git waits for transport children, such as ssh, that hold its pipes open.
const fetchWaitDelay = 2 * time.Second

func runContext(ctx context.Context, clone string, env []string, stdin []byte, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", clone}, args...)...)
	// canceled is set when the cancel itself killed git, so a git that ended otherwise keeps its own failure.
	var canceled atomic.Bool
	if ctx.Done() != nil {
		// A cancel kills git's transport, such as ssh, with it: git runs in a session of its own, whose process group
		// the cancel kills whole. With no controlling terminal there, a passphrase or host-key prompt fails at once
		// rather than stopping in the background where the review window cannot show it. Only a cancelable context
		// does this, since the command line's ctrl+c would not reach a git in another session.
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		// SIGTERM first, so git removes its ref and shallow locks on the way out, which a retry into the same refs would
		// otherwise trip on. WaitDelay kills a git that outlives it, and the group's SIGKILL after Run ends a transport
		// that ignored SIGTERM, even one git left behind when it exited.
		cmd.Cancel = func() error {
			canceled.Store(true)
			return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		}
		cmd.WaitDelay = fetchWaitDelay
	}
	cmd.Env = env
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if canceled.Load() {
		// The group outlives its leader, so the kill reaches what is left of it; none left answers ESRCH.
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	if err != nil {
		// A git killed by its context exits with a signal, which alone would not say that a cancel caused it. A git
		// that ended otherwise keeps its own failure, even when a cancel came after.
		if canceled.Load() {
			err = errors.Join(ctx.Err(), err)
		}
		return nil, fmt.Errorf("git -C %s %s: %w: %s", clone, strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

// ParseGitHubURL accepts https://github.com/o/r, git@github.com:o/r and ssh://git@github.com/o/r, each with an
// optional .git suffix.
func ParseGitHubURL(s string) (owner, repo string, ok bool) {
	var path string
	if rest, found := strings.CutPrefix(s, "git@github.com:"); found {
		path = rest
	} else {
		u, err := url.Parse(s)
		if err != nil || !strings.EqualFold(u.Hostname(), "github.com") {
			return "", "", false
		}
		switch u.Scheme {
		case "https", "ssh":
		default:
			return "", "", false
		}
		path = strings.TrimPrefix(u.Path, "/")
	}
	path = strings.TrimSuffix(strings.TrimSuffix(path, "/"), ".git")
	parts := strings.Split(path, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// OriginMatches accepts the configured origin URL or its insteadOf expansion: a clone whose github.com URL is
// rewritten to a mirror is still that repository, and insteadOf is the user's own config, not pull request input.
func OriginMatches(clone, owner, repo string) error {
	raw, err := git(clone, "config", "--get", "remote.origin.url")
	if err != nil {
		return refusal.New(refusal.Origin,
			fmt.Sprintf("%s has no origin remote: %v", clone, err),
			"loupe capture <url> --repo <path>")
	}
	expanded, err := git(clone, "ls-remote", "--get-url", "origin")
	if err != nil {
		return err
	}
	urls := []string{strings.TrimSpace(string(raw)), strings.TrimSpace(string(expanded))}
	for _, u := range urls {
		if o, r, ok := ParseGitHubURL(u); ok && strings.EqualFold(o, owner) && strings.EqualFold(r, repo) {
			return nil
		}
	}
	return refusal.New(refusal.Origin,
		fmt.Sprintf("origin of %s is %s, not github.com/%s/%s", clone, urls[0], owner, repo),
		"loupe capture <url> --repo <path>")
}

// FetchPR fetches from origin by name, never from a URL built from the pull request, and disables hooks,
// maintenance, submodules, tags, pruning and FETCH_HEAD so the pull request head cannot run anything or touch other
// refs.
// FetchPR stops when ctx ends, so a review window can cancel a carry stalled on the network.
func FetchPR(ctx context.Context, clone string, number int, baseSHA, baseRef, headRef string) error {
	_, err := runContext(ctx, clone, cleanEnv(), nil, fetchArgs(number, baseSHA, baseRef, headRef)...)
	return err
}

func fetchArgs(number int, baseSHA, baseRef, headRef string) []string {
	return []string{
		"-c", "core.hooksPath=/dev/null",
		"-c", "maintenance.auto=false",
		"-c", "gc.auto=0",
		"-c", "fetch.recurseSubmodules=false",
		"-c", "submodule.recurse=false",
		"fetch", "--no-tags", "--no-recurse-submodules", "--no-prune", "--no-write-fetch-head", "--no-auto-maintenance",
		// Without an empty refmap git also applies remote.origin.fetch, updating refs such as refs/remotes/origin/pr/N.
		"--refmap=",
		"origin",
		fmt.Sprintf("+refs/pull/%d/head:%s", number, headRef),
		fmt.Sprintf("+%s:%s", baseSHA, baseRef),
	}
}

const noBranchFix = "loupe capture <url> or --run <ref>"

// CurrentBranch treats any fatal git failure, such as clone not being a repository, as no run being selectable rather
// than a defect, because the branch is only consulted when nothing else named a run.
func CurrentBranch(clone string) (string, error) {
	out, err := git(clone, "symbolic-ref", "--short", "-q", "HEAD")
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		switch exitErr.ExitCode() {
		case 1:
			return "", refusal.New(refusal.NoRun,
				fmt.Sprintf("no run selected, and %s has a detached HEAD, so there is no branch to look up", clone), noBranchFix)
		case 128:
			return "", refusal.New(refusal.NoRun,
				fmt.Sprintf("no run selected, and the current branch of %s cannot be read: %v", clone, err), noBranchFix)
		}
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// OriginURLs returns the configured origin URL and its insteadOf expansion, or nothing when there is no origin.
func OriginURLs(clone string) ([]string, error) {
	return RemoteURLs(clone, "origin")
}

// RemoteURLs returns the configured URL of remote and its insteadOf expansion, or nothing when it has no URL.
func RemoteURLs(clone, remote string) ([]string, error) {
	raw, found, err := configValue(clone, "remote."+remote+".url")
	if err != nil || !found {
		return nil, err
	}
	expanded, err := git(clone, "ls-remote", "--get-url", remote)
	if err != nil {
		return nil, err
	}
	return []string{raw, strings.TrimSpace(string(expanded))}, nil
}

// BranchUpstream returns branch.<branch>.remote and branch.<branch>.merge, each empty when unset.
func BranchUpstream(clone, branch string) (remote, merge string, err error) {
	if remote, _, err = configValue(clone, "branch."+branch+".remote"); err != nil {
		return "", "", err
	}
	if merge, _, err = configValue(clone, "branch."+branch+".merge"); err != nil {
		return "", "", err
	}
	return remote, merge, nil
}

// ConfigBool reads key as Git reads a bool, so yes, on and 1 are true. An unset key is false.
func ConfigBool(clone, key string) (bool, error) {
	v, found, err := configLookup(clone, "--type=bool", "--get", key)
	if err != nil || !found {
		return false, err
	}
	return v == "true", nil
}

func configValue(clone, key string) (string, bool, error) {
	return configLookup(clone, "--get", key)
}

func configLookup(clone string, args ...string) (string, bool, error) {
	out, err := git(clone, append([]string{"config"}, args...)...)
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return strings.TrimSpace(string(out)), true, nil
}

func RevParse(clone, ref string) (string, error) {
	return RevParseContext(context.Background(), clone, ref)
}

func RevParseContext(ctx context.Context, clone, ref string) (string, error) {
	out, err := gitContext(ctx, clone, "rev-parse", "--verify", ref+"^{commit}")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// Toplevel returns the root of the working tree that holds dir.
func Toplevel(dir string) (string, error) {
	out, err := git(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// CommonDir returns the repository directory that every worktree of dir shares. Git prints it relative to dir, and
// --path-format=absolute needs Git 2.31.
func CommonDir(dir string) (string, error) {
	// In the C locale, so a caller can read git's "not a git repository" whatever language the user's git speaks.
	out, err := run(dir, append(cleanEnv(), "LC_ALL=C"), nil, "rev-parse", "--git-common-dir")
	if err != nil {
		return "", err
	}
	common := strings.TrimSpace(string(out))
	if !filepath.IsAbs(common) {
		common = filepath.Join(dir, common)
	}
	return filepath.Abs(common)
}

// MergeBase returns the commit Diff compares the head against.
func MergeBase(clone, baseRef, headRef string) (string, error) {
	return MergeBaseContext(context.Background(), clone, baseRef, headRef)
}

func MergeBaseContext(ctx context.Context, clone, baseRef, headRef string) (string, error) {
	out, err := gitContext(ctx, clone, "merge-base", baseRef, headRef)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// Diff compares the head against its merge base with the base, as GitHub's pull request diff does, so lines the base
// gained after the branch point are not offered for comments.
func Diff(clone, baseRef, headRef string) ([]byte, error) {
	return DiffContext(context.Background(), clone, baseRef, headRef)
}

func DiffContext(ctx context.Context, clone, baseRef, headRef string) ([]byte, error) {
	return gitContext(ctx, clone, diffArgs(baseRef, headRef)...)
}

func diffArgs(baseRef, headRef string) []string {
	return append(slices.Clone(diffFlags), "--find-renames", baseRef+"..."+headRef)
}

// diffFlags keep the user's diff config (context, hunk merging, algorithm, indent heuristic, file order, drivers,
// textconv, color, prefixes, blank context lines, submodules, blob id length) from changing the stored bytes.
// diff.submodule=log or diff.ignoreSubmodules would hide a gitlink change, and core.abbrev would print one blob at
// two lengths, so a carry could not tell a changed entry from an unchanged one. Each caller adds its own rename flag.
var diffFlags = []string{
	"-c", "diff.interHunkContext=0", "-c", "diff.indentHeuristic=true", "-c", "diff.suppressBlankEmpty=false", "diff", "-U3",
	"--diff-algorithm=myers", "--no-relative", "-O" + os.DevNull, "--no-ext-diff", "--no-color", "--no-textconv",
	"--src-prefix=a/", "--dst-prefix=b/", "--submodule=short", "--ignore-submodules=none", "--full-index",
}

// Blob returns path's bytes at ref. cat-file applies no textconv or filter, as Diff applies none.
func Blob(clone, ref, path string) ([]byte, error) {
	return BlobContext(context.Background(), clone, ref, path)
}

func BlobContext(ctx context.Context, clone, ref, path string) ([]byte, error) {
	return gitContext(ctx, clone, "cat-file", "blob", ref+":"+path)
}
