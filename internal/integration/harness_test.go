// Package integration runs loupe's commands end to end against a local Git remote and a fake GitHub.
package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/secondshift-labs/loupe/internal/cli"
	"github.com/secondshift-labs/loupe/internal/github"
	"github.com/secondshift-labs/loupe/internal/selfupdate"
	"github.com/secondshift-labs/loupe/internal/testutil/fakegh"
	"github.com/secondshift-labs/loupe/internal/testutil/gitrepo"
	"github.com/secondshift-labs/loupe/internal/testutil/screen"
	"github.com/secondshift-labs/loupe/internal/tui"
	"github.com/secondshift-labs/loupe/internal/updatecheck"
)

const (
	owner  = "acme"
	repo   = "widgets"
	number = 42
)

// TestMain sets the environment the helpers would otherwise set per test with t.Setenv, which panics under t.Parallel.
// It also writes the stand-in Herdr before any test runs, since a script written while parallel tests fork can fail
// to run with ETXTBSY.
func TestMain(m *testing.M) {
	ghConfig, err := os.MkdirTemp("", "loupe-integration-gh-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := gitrepo.SetProcessEnv(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := fakegh.IsolateConfig(ghConfig); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if herdrStub, err = writeHerdrStub(ghConfig); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := m.Run()
	_ = os.RemoveAll(ghConfig)
	os.Exit(code)
}

type harness struct {
	t    *testing.T
	Repo *gitrepo.Repo
	GH   *fakegh.Server
	Home string
	// WorkDir is where commands run; the clone unless a test points it elsewhere.
	WorkDir string
	// Stdin is fed to the next Run.
	Stdin      string
	IsTerminal bool
	// StderrNotTerminal makes stderr a redirect while IsTerminal still holds for stdin and stdout.
	StderrNotTerminal bool
	Env               map[string]string
	// GitHubErr, when set, is what building the GitHub client fails with.
	GitHubErr error
	LockBusy  func()
	// Version is the release the commands act as. Empty leaves them a dev build.
	Version string
	// Screen is the terminal Start's commands draw on.
	Screen *tui.Screen
	// Executable, when set, is the binary that the background update starts. Unset, the test binary stands in, which
	// update refuses since it is not named loupe, so no command starts an update.
	Executable string
	// Mise, when set, answers the calls of mise that an update makes.
	Mise func(args []string) selfupdate.Ran
	// Context, when set, is what the commands run under, so a test can end the lookup that follows a command.
	Context context.Context
	client  github.Client
	// starts is shared by a copy of the harness, as the fake GitHub is.
	starts *startLog
}

// startLog records the background updates the commands started.
type startLog struct {
	mu      sync.Mutex
	started [][]string
	dirs    []string
}

// releases is where the commands look for loupe's latest release: the fake, at the path github.com serves it from.
func (h *harness) releases() string {
	return h.GH.URL + "/" + updatecheck.Owner + "/" + updatecheck.Repo + "/releases"
}

// detach records a background update in place of starting it.
func (h *harness) detach(path string, args []string, dir, _ string) error {
	h.starts.mu.Lock()
	defer h.starts.mu.Unlock()
	h.starts.started = append(h.starts.started, append([]string{path}, args...))
	h.starts.dirs = append(h.starts.dirs, dir)
	return nil
}

// StartedIn returns the data root that each background update was started in.
func (h *harness) StartedIn() []string {
	h.starts.mu.Lock()
	defer h.starts.mu.Unlock()
	return slices.Clone(h.starts.dirs)
}

// Started returns the background updates the commands started, each as its binary and arguments.
func (h *harness) Started() [][]string {
	h.starts.mu.Lock()
	defer h.starts.mu.Unlock()
	return slices.Clone(h.starts.started)
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	return newHarnessWithBase(t, nil)
}

// newHarnessWithBase is newHarness with base also committed in the pull request's base.
func newHarnessWithBase(t *testing.T, base map[string]string) *harness {
	t.Helper()
	takeRunSlot(t)
	r := gitrepo.NewWithBase(t, owner, repo, number, base)
	gh := fakegh.New(t)
	gh.SetPR(owner, repo, github.PullRequest{
		Number:  number,
		URL:     prURL(),
		Title:   "Add widgets",
		State:   "open",
		Author:  "author",
		BaseRef: "main",
		BaseSHA: r.BaseSHA(),
		HeadSHA: r.HeadSHA(),
	})
	gh.SetViewer("reviewer")
	h := &harness{
		t:       t,
		Repo:    r,
		GH:      gh,
		Home:    filepath.Join(t.TempDir(), "loupe-home"),
		WorkDir: r.Dir,
		Env:     map[string]string{},
		client:  gh.Client(t),
		Screen:  &tui.Screen{Width: 120, Height: 60},
		starts:  &startLog{},
	}
	return h
}

func prURL() string {
	return fmt.Sprintf("https://github.com/%s/%s/pull/%d", owner, repo, number)
}

func (h *harness) getenv(key string) string {
	if key == "LOUPE_HOME" {
		return h.Home
	}
	return h.Env[key]
}

func (h *harness) Run(args ...string) (stdout, stderr string, exit int) {
	h.t.Helper()
	stdin := h.Stdin
	h.Stdin = ""
	return h.runWith(stdin, fixedNow, args...)
}

func fixedNow() time.Time { return time.Date(2026, 9, 13, 12, 0, 0, 0, time.UTC) }

// runWith leaves the harness unchanged, so concurrent commands can share it.
func (h *harness) runWith(stdin string, now func() time.Time, args ...string) (stdout, stderr string, exit int) {
	return h.runReading(strings.NewReader(stdin), now, args...)
}

// runReading is runWith for input that arrives while the command runs.
func (h *harness) runReading(stdin io.Reader, now func() time.Time, args ...string) (stdout, stderr string, exit int) {
	var out, errOut bytes.Buffer
	exit = h.execute(stdin, &out, &errOut, now, h.IsTerminal, !h.StderrNotTerminal, args)
	return out.String(), errOut.String(), exit
}

// execute takes the terminal flags as values, so a command running on its own goroutine never reads them while a test
// changes them.
func (h *harness) execute(stdin io.Reader, stdout, stderr io.Writer, now func() time.Time, terminal, stderrTerminal bool, args []string) int {
	stderrTerminal = terminal && stderrTerminal
	deps := cli.Deps{
		Stdin:   stdin,
		Stdout:  stdout,
		Stderr:  stderr,
		Getenv:  h.getenv,
		Now:     now,
		WorkDir: h.WorkDir,
		GitHub: func() (github.Client, error) {
			if h.GitHubErr != nil {
				return nil, h.GitHubErr
			}
			return h.client, nil
		},
		IsTerminal:       func() bool { return terminal },
		StderrIsTerminal: func() bool { return stderrTerminal },
		TermWidth:        func() int { return 100 },
		LockBusy:         h.LockBusy,
		Version:          h.Version,
		Screen:           h.Screen,
		Context:          h.Context,
		Releases:         h.releases(),
		Detach:           h.detach,
		// No integration test installs a release, and none may run gh or codesign. The binary in place answers
		// --version, as a background update asks it before it starts.
		UpdateRun: func(_ context.Context, name string, args ...string) selfupdate.Ran {
			if resolved, err := filepath.EvalSymlinks(h.Executable); err == nil && name == resolved && slices.Equal(args, []string{"--version"}) {
				return selfupdate.Ran{Stdout: []byte("loupe version " + h.Version + "\n")}
			}
			if filepath.Base(name) == "mise" && h.Mise != nil {
				return h.Mise(args)
			}
			return selfupdate.Ran{Err: errors.New("an integration test runs no program for update")}
		},
	}
	if h.Executable != "" {
		deps.Executable = func() (string, error) { return h.Executable, nil }
	}
	return cli.Execute(deps, args)
}

// Start runs a human-only command on a terminal the test types into, as the human at it would, whatever IsTerminal
// says; a test that wants no terminal runs the command with Run instead.
func (h *harness) Start(args ...string) *screen.Screen {
	h.t.Helper()
	stderrTerminal := !h.StderrNotTerminal
	return screen.Start(h.t, h.Screen.Width, h.Screen.Height, func(stdin io.Reader, stdout, stderr io.Writer) int {
		return h.execute(stdin, stdout, stderr, fixedNow, true, stderrTerminal, args)
	})
}

// RunJSON appends --json and decodes the one result object stdout must hold.
func (h *harness) RunJSON(args ...string) (map[string]any, int) {
	h.t.Helper()
	stdout, stderr, exit := h.Run(append(args, "--json")...)
	return h.decodeResult(args, stdout, stderr), exit
}

func (h *harness) decodeResult(args []string, stdout, stderr string) map[string]any {
	h.t.Helper()
	dec := json.NewDecoder(strings.NewReader(stdout))
	dec.UseNumber()
	var env map[string]any
	if err := dec.Decode(&env); err != nil {
		h.t.Fatalf("loupe %v: stdout is not one JSON object: %v\nstdout %q\nstderr %q", args, err, stdout, stderr)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		h.t.Fatalf("loupe %v: stdout has more than one JSON value: %q", args, stdout)
	}
	if env["loupe"] != json.Number("1") {
		h.t.Fatalf("loupe %v: envelope version %v", args, env["loupe"])
	}
	return env
}

// review runs loupe review at a terminal, hands the open list to steps, then quits with q and returns what the
// session printed on stdout. An empty ref reviews the run loupe resolves without one.
func (h *harness) review(ref string, steps func(s *screen.Screen)) string {
	h.t.Helper()
	args := []string{"review"}
	if ref != "" {
		args = append(args, ref)
	}
	s := h.Start(args...)
	s.WaitFor("q quit")
	steps(s)
	s.Press("q")
	stdout, stderr, exit := s.Wait()
	if exit != 0 {
		h.t.Fatalf("review %s exit %d stderr %q", ref, exit, stderr)
	}
	return stdout
}

var decidedCount = regexp.MustCompile(`(\d+)/(\d+) decided`)

// verbs are the decisions decide checks for, by the key that records them.
var verbs = map[string]string{"a": "accepted", "x": "excluded"}

// decide reviews ref at a terminal: it opens the finding under the list's cursor, then presses each step's key, such as
// "a f-001", and waits for the header's decided count to move. A decision opens the next finding, so the steps name the
// findings in the order the review shows them, and the draft must hold each step's decision once review ends.
func (h *harness) decide(ref string, steps ...string) {
	h.t.Helper()
	args := []string{"review"}
	if ref != "" {
		args = append(args, ref)
	}
	s := h.Start(args...)
	count := decidedCount.FindStringSubmatch(s.WaitFor("q quit", " decided"))
	if count == nil {
		h.t.Fatalf("review %s shows no decided count", ref)
	}
	decided, _ := strconv.Atoi(count[1])
	s.Press("enter")
	for i := range steps {
		s.Press(strings.Fields(steps[i])[0])
		// The pull request watch's notice can replace the decision's notice before any frame shows it.
		s.WaitFor(fmt.Sprintf("%d/%s decided", decided+i+1, count[2]))
	}
	s.Press("q")
	if _, stderr, exit := s.Wait(); exit != 0 {
		h.t.Fatalf("review %s exit %d stderr %q", ref, exit, stderr)
	}
	show := []string{"show"}
	if ref != "" {
		show = append(show, "--run", ref)
	}
	decisions, _ := h.mustOK(show...)["decisions"].(map[string]any)
	for _, step := range steps {
		key, id, _ := strings.Cut(step, " ")
		if d, _ := decisions[id].(map[string]any); d["decision"] != verbs[key] {
			h.t.Fatalf("review %s left %s as %v, want %s", ref, id, d["decision"], verbs[key])
		}
	}
}

// confirm answers loupe publish's confirmation, once the screen shows it, as the human at it would: message typed as
// the review's opening, then tab to leave the message and answer, which is y to publish and n to cancel.
func confirm(s *screen.Screen, message, answer string) {
	if message != "" {
		s.Type(message)
	}
	s.Press("tab")
	s.WaitFor("n cancel")
	s.Press(answer)
}

// Publish runs loupe publish at a terminal and answers its confirmation with message and answer.
func (h *harness) Publish(message, answer string, args ...string) (stdout, stderr string, exit int) {
	h.t.Helper()
	s := h.Start(append([]string{"publish"}, args...)...)
	s.WaitFor("new line")
	confirm(s, message, answer)
	return s.Wait()
}

// PublishJSON is Publish under --json, decoded as RunJSON decodes.
func (h *harness) PublishJSON(message, answer string, args ...string) (map[string]any, int) {
	h.t.Helper()
	stdout, stderr, exit := h.Publish(message, answer, append(args, "--json")...)
	return h.decodeResult(args, stdout, stderr), exit
}

func (h *harness) WriteFile(name, content string) string {
	h.t.Helper()
	path := filepath.Join(h.t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		h.t.Fatal(err)
	}
	return path
}

func (h *harness) mustOK(args ...string) map[string]any {
	h.t.Helper()
	env, exit := h.RunJSON(args...)
	if exit != 0 || env["ok"] != true {
		h.t.Fatalf("exit %d envelope %v", exit, env)
	}
	return env
}

func (h *harness) mustRefuse(code string, args ...string) map[string]any {
	h.t.Helper()
	env, exit := h.RunJSON(args...)
	errObj, _ := env["error"].(map[string]any)
	if exit != 1 || env["ok"] != false || errObj["code"] != code {
		h.t.Fatalf("exit %d envelope %v, want refusal %s", exit, env, code)
	}
	return errObj
}

// UseInstallationToken points the harness at a client holding a ghs_-prefixed token, as CI would present, and makes
// the fake's /user answer 403 as GitHub does for one.
func (h *harness) UseInstallationToken() {
	h.t.Helper()
	h.GH.DenyUser()
	h.UseToken("ghs_installation-token")
}

// UseToken points the harness at a client built with token, still pointed at the fake, so a token-kind test does not
// need its own transport. An empty token reproduces the no-token refusal NewREST gives a real caller.
func (h *harness) UseToken(token string) {
	h.t.Helper()
	// A real caller's token comes from the environment, which is where loupe tells an installation token apart.
	h.Env["GH_TOKEN"] = token
	target, err := url.Parse(h.GH.URL)
	if err != nil {
		h.t.Fatal(err)
	}
	c, err := github.NewRESTWithToken(tokenRewrite{target: target}, token)
	if err != nil {
		h.client, h.GitHubErr = nil, err
		return
	}
	h.client, h.GitHubErr = c, nil
}

type tokenRewrite struct{ target *url.URL }

func (rt tokenRewrite) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.URL.Scheme = rt.target.Scheme
	req.URL.Host = rt.target.Host
	return http.DefaultTransport.RoundTrip(req)
}

// Restore copies the data root elsewhere and points WorkDir at a directory with no Git repository, so a later
// command sees only the data root, as FR-003 requires.
func (h *harness) Restore(t *testing.T) {
	t.Helper()
	restored := filepath.Join(t.TempDir(), "restored-home")
	if err := os.CopyFS(restored, os.DirFS(h.Home)); err != nil {
		t.Fatal(err)
	}
	h.Home = restored
	h.WorkDir = t.TempDir()
}

func (h *harness) RunDir(round int) string {
	return filepath.Join(h.Home, "runs", owner, repo, fmt.Sprint(number), fmt.Sprint(round))
}

// lastPost is the body of the last review request the fake GitHub received, create or edit, or nil.
func (h *harness) lastPost() map[string]any {
	var post map[string]any
	for _, r := range h.GH.Requests() {
		if !r.Read() {
			post, _ = r.Body.(map[string]any)
		}
	}
	return post
}

// lastPostBody is the body of the last review loupe posted.
func (h *harness) lastPostBody() string {
	body, _ := h.lastPost()["body"].(string)
	return body
}

// lastPostComments is the inline comments of the last review request the fake GitHub received.
func (h *harness) lastPostComments() []any {
	comments, _ := h.lastPost()["comments"].([]any)
	return comments
}

// runSlots keeps the tests that run at once to GOMAXPROCS. go test sets -parallel from GOMAXPROCS before -cpu changes
// it, so under -cpu 1 or 2 a dozen tests would share one or two Ps and starve each other's terminal waits.
var runSlots = struct {
	mu     sync.Mutex
	freed  *sync.Cond
	active int
	held   map[*testing.T]bool
}{held: map[*testing.T]bool{}}

func init() { runSlots.freed = sync.NewCond(&runSlots.mu) }

// takeRunSlot blocks until fewer than GOMAXPROCS tests hold a slot, and keeps the slot until t and its cleanups end.
// A test that builds a second harness keeps the slot it has.
func takeRunSlot(t *testing.T) {
	t.Helper()
	runSlots.mu.Lock()
	defer runSlots.mu.Unlock()
	if runSlots.held[t] {
		return
	}
	for runSlots.active >= max(1, runtime.GOMAXPROCS(0)) {
		runSlots.freed.Wait()
	}
	runSlots.active++
	runSlots.held[t] = true
	// Registered before any other cleanup of t, so it runs after them.
	t.Cleanup(func() {
		runSlots.mu.Lock()
		defer runSlots.mu.Unlock()
		runSlots.active--
		delete(runSlots.held, t)
		runSlots.freed.Signal()
	})
}
