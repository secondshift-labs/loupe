package selfupdate

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/secondshift-labs/loupe/internal/refusal"
	"github.com/secondshift-labs/loupe/internal/run"
	"github.com/secondshift-labs/loupe/internal/updatecheck"
)

// checkLimit bounds the new binary's `update --check`, which downloads the latest release's checksums.
const checkLimit = 3 * time.Minute

// binaryLimit bounds the binary extracted from an archive. A variable, so that a test can lower it.
var binaryLimit int64 = 512 << 20

// scriptLimit bounds the install.sh read from an archive. A variable, so that a test can lower it.
var scriptLimit int64 = 1 << 20

// Env is what an update needs from the process. A test supplies its own.
type Env struct {
	// Root is the data root, which holds update.json, the locks and update.log.
	Root string
	// Version is the running binary's version.
	Version string
	// Releases is where releases download from.
	Releases string
	// GOOS names the platform. Only "darwin" checks the signer.
	GOOS string
	// Executable finds the running binary. Nil means os.Executable.
	Executable func() (string, error)
	// Run runs codesign, gh and the new binary. Nil means Exec.
	Run Runner
	// Getenv reads the environment. Nil reads nothing.
	Getenv func(string) string
	// Out takes the lines that say what an update does. Nil discards them.
	Out io.Writer
	// Now is the present time. Nil means time.Now.
	Now func() time.Time
	// Dir is the working directory of the command, whose mise config counts.
	Dir string
}

// Runner runs a command and says how it ended.
type Runner func(ctx context.Context, name string, args ...string) Ran

// Ran is how a command ended. Err says that it did not start or was stopped; Status is its exit status otherwise.
type Ran struct {
	Stdout, Stderr []byte
	Status         int
	Err            error
}

// waitDelay is how long a run waits, once its context has ended and the program is killed, for children the program
// left behind to close its output. Without it, a child that hangs holds the run, and the install lock, past any
// deadline.
const waitDelay = 2 * time.Second

// bound makes a run under a deadline lead its own process group, which the deadline kills whole, so no child it
// started outlives the install lock. A run with no deadline, a person's update, stays in the terminal's group, where
// Ctrl-C reaches every process it started.
func bound(ctx context.Context, c *exec.Cmd) {
	c.WaitDelay = waitDelay
	if _, ok := ctx.Deadline(); !ok {
		return
	}
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
}

// Exec runs a command in this process's environment.
func Exec(ctx context.Context, name string, args ...string) Ran {
	if name == "mise" {
		// mise runs as the user: only a mise that nobody else can change runs, by the resolved path that was
		// checked, and none runs where there is no such mise.
		resolved, err := trustedMise()
		if err != nil {
			return Ran{Err: err}
		}
		name = resolved
	}
	var stdout, stderr bytes.Buffer
	c := exec.CommandContext(ctx, name, args...)
	c.Stdout, c.Stderr = &stdout, &stderr
	if env := EnvOf(ctx); len(env) > 0 {
		c.Env = append(os.Environ(), env...)
	}
	bound(ctx, c)
	err := c.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.Exited() {
		return Ran{Stdout: stdout.Bytes(), Stderr: stderr.Bytes(), Status: exit.ExitCode()}
	}
	return Ran{Stdout: stdout.Bytes(), Stderr: stderr.Bytes(), Err: err}
}

// envKey is the key of the NAME=value entries that WithEnv puts in a context.
type envKey struct{}

// WithEnv returns ctx with NAME=value entries that Exec adds to the environment of the program that it runs under
// ctx, after the ones that ctx holds already.
func WithEnv(ctx context.Context, env ...string) context.Context {
	return context.WithValue(ctx, envKey{}, slices.Concat(EnvOf(ctx), env))
}

// EnvOf returns the NAME=value entries that WithEnv put in ctx.
func EnvOf(ctx context.Context) []string {
	env, _ := ctx.Value(envKey{}).([]string)
	return env
}

func (e Env) run(ctx context.Context, name string, args ...string) Ran {
	if e.Run == nil {
		return Exec(ctx, name, args...)
	}
	return e.Run(ctx, name, args...)
}

func (e Env) say(format string, args ...any) {
	if e.Out != nil {
		_, _ = fmt.Fprintf(e.Out, format+"\n", args...)
	}
}

func (e Env) getenv(name string) string {
	if e.Getenv == nil {
		return ""
	}
	return e.Getenv(name)
}

func (e Env) now() time.Time {
	if e.Now == nil {
		return time.Now()
	}
	return e.Now()
}

// Done says what Install did.
type Done struct {
	// To is the version in place afterwards.
	To string
	// Swapped says that this install put a new binary in place.
	Swapped bool
	// Replaced says that another update put To in place while this one waited for the install lock.
	Replaced bool
	// Release is the archive that a swap installed from, which passed every check. Nil without a swap.
	Release *Release
}

// Release is a release archive that passed every check that its binary did, and the install.sh it carries.
type Release struct {
	version string
	archive []byte
	script  []byte
}

// Install installs the latest release over the binary at target when it is newer than the running one. The caller
// holds the install lock. The steps: ask the binary in place for its version, which another update may have changed
// during the wait; download beside the binary; make the three checks; run the new binary; keep the present one as
// loupe.previous; rename the new one into place; and run it there. A release whose binary fails in its place is
// taken out again and put on the skip list. With background set, a version on the skip list is not installed.
func Install(ctx context.Context, e Env, target string, background bool) (Done, error) {
	done := Done{To: e.Version}
	if in := e.versionAt(ctx, target); in != "" && in != e.Version {
		return Done{To: in, Replaced: true}, nil
	}
	latest, err := Latest(ctx, e.Releases)
	if err != nil {
		return done, err
	}
	if updatecheck.Available(e.Version, latest) == "" {
		e.say("loupe %s is the latest release", e.Version)
		return done, nil
	}
	st := readState(e.Root)
	if background && st.skips(latest) {
		e.say("loupe %s failed where it was installed before, so the background update skips it; run loupe update to try it again", latest)
		return done, nil
	}
	tmp, err := os.MkdirTemp(filepath.Dir(target), ".loupe-update-")
	if err != nil {
		return done, fmt.Errorf("make a directory beside %s: %w", target, err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	archive, digest, fresh, checked, err := e.fetch(ctx, tmp, latest)
	if err != nil {
		return done, err
	}
	if err := e.sameSigner(ctx, fresh, target); err != nil {
		return done, err
	}
	r := readRatchet(target)
	passed, err := e.attestation(ctx, r, latest, archive, digest)
	if err != nil {
		return done, err
	}
	// A damaged record has no version, so a passing release writes it again.
	if passed && r.from == "" {
		if err := run.WriteFileAtomic(r.path, []byte(latest+"\n")); err != nil {
			return done, fmt.Errorf("record that the attestation of loupe %s passed: %w", latest, err)
		}
	}
	if err := e.tryNew(ctx, fresh, latest); err != nil {
		return done, err
	}

	previous := filepath.Join(filepath.Dir(target), "loupe.previous")
	if err := copyFile(target, previous); err != nil {
		return done, fmt.Errorf("keep the running binary as %s: %w", previous, err)
	}
	if err := os.Rename(fresh, target); err != nil {
		return done, fmt.Errorf("put the new binary at %s: %w", target, err)
	}
	if err := e.reports(ctx, target, latest); err != nil {
		return done, e.rollBack(latest, target, previous, err)
	}
	if err := e.change(func(s *State) {
		s.Skip = slices.DeleteFunc(s.Skip, func(v string) bool { return v == latest })
	}); err != nil {
		return Done{To: latest, Swapped: true}, err
	}
	e.say("Installed loupe %s at %s; the previous binary is %s", latest, target, previous)
	return Done{To: latest, Swapped: true, Release: checked}, nil
}

// rollBack puts the previous binary back after the new one failed in its place, and skips its version from then on.
func (e Env) rollBack(version, target, previous string, failure error) error {
	if err := e.change(func(s *State) {
		if !s.skips(version) {
			s.Skip = append(s.Skip, version)
		}
	}); err != nil {
		e.say("could not put loupe %s on the skip list: %v", version, err)
	}
	if err := os.Rename(previous, target); err != nil {
		return fmt.Errorf("loupe %s failed where it was installed (%v), and the previous binary could not be put back: %w; it is at %s", version, failure, err, previous)
	}
	r := refusal.New(refusal.InstallFailed,
		fmt.Sprintf("loupe %s failed where it was installed (%v); loupe %s is back in its place, and the background update skips %s from now on", version, failure, e.Version, version),
		"report it at "+Issues+", and run loupe update again to try it once more")
	r.Details = map[string]any{"rolledBack": true}
	return r
}

// fetch downloads a release's checksums and this platform's archive into dir, checks the archive against the
// checksums, and extracts the binary and install.sh. It returns the archive's path and SHA-256, the binary's path,
// and the archive with its script, which the caller vouches for only once the rest of its checks pass.
func (e Env) fetch(ctx context.Context, dir, version string) (archive, digest, fresh string, checked *Release, err error) {
	name := fmt.Sprintf("loupe_%s_%s_%s.tar.gz", version, runtime.GOOS, runtime.GOARCH)
	base := e.Releases + "/download/v" + version + "/"
	sums, err := download(ctx, base+checksumsAsset, e.Releases)
	if err != nil {
		return "", "", "", nil, err
	}
	want := ""
	for _, line := range strings.Split(string(sums), "\n") {
		if fields := strings.Fields(line); len(fields) == 2 && fields[1] == name {
			want = fields[0]
		}
	}
	if want == "" {
		return "", "", "", nil, refusal.New(refusal.Download, fmt.Sprintf("the %s of loupe %s does not cover %s", checksumsAsset, version, name), "check the release's files at "+e.Releases+"/tag/v"+version)
	}
	data, err := download(ctx, base+name, e.Releases)
	if err != nil {
		return "", "", "", nil, err
	}
	sum := sha256.Sum256(data)
	if digest = hex.EncodeToString(sum[:]); digest != want {
		return "", "", "", nil, refusal.New(refusal.Download, fmt.Sprintf("%s does not match the %s of loupe %s", name, checksumsAsset, version), "run loupe update again. If it fails again, report it at "+Issues)
	}
	e.say("downloaded %s, which matches the release's %s", name, checksumsAsset)
	archive, fresh = filepath.Join(dir, name), filepath.Join(dir, "loupe")
	if err := os.WriteFile(archive, data, 0o600); err != nil {
		return "", "", "", nil, fmt.Errorf("write %s: %w", archive, err)
	}
	script, err := extract(data, fresh)
	if err != nil {
		return "", "", "", nil, unverified(fmt.Sprintf("%s cannot be installed from: %v", name, err), reportIt)
	}
	return archive, digest, fresh, &Release{version: version, archive: data, script: script}, nil
}

// extract writes the archive's top-level loupe, a regular file, to path, and returns its top-level install.sh. The
// first entry of each name counts.
func extract(data []byte, path string) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(zr)
	wrote, read := false, false
	var script []byte
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		switch {
		case h.Name == "loupe" && !wrote:
			if h.Size > binaryLimit {
				return nil, fmt.Errorf("its loupe is %d bytes, over the limit of %d", h.Size, binaryLimit)
			}
			if err := writeBinary(tr, path); err != nil {
				return nil, err
			}
			wrote = true
		case h.Name == scriptAsset && !read:
			if h.Size > scriptLimit {
				return nil, fmt.Errorf("its %s is %d bytes, over the limit of %d", scriptAsset, h.Size, scriptLimit)
			}
			if script, err = io.ReadAll(tr); err != nil {
				return nil, err
			}
			read = true
		}
	}
	switch {
	case !wrote:
		return nil, errors.New("it has no file named loupe")
	case !read:
		return nil, errors.New("it has no file named " + scriptAsset + ", which sets up the plugins")
	}
	return script, nil
}

func writeBinary(r io.Reader, path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o755)
	if err != nil {
		return err
	}
	// OpenFile's mode passes through the umask, and install.sh makes the binary 755 whatever the umask is.
	cerr := f.Chmod(0o755)
	if cerr == nil {
		_, cerr = io.Copy(f, r)
	}
	if err := f.Close(); cerr == nil {
		cerr = err
	}
	return cerr
}

// tryNew runs the new binary twice before it replaces anything: --version, and its own update --check.
func (e Env) tryNew(ctx context.Context, fresh, version string) error {
	if err := e.reports(ctx, fresh, version); err != nil {
		return unverified(fmt.Sprintf("loupe %s was not installed: %v", version, err), reportIt)
	}
	ctx, cancel := context.WithTimeout(ctx, checkLimit)
	defer cancel()
	if ran := e.run(ctx, fresh, "update", "--check"); ran.Err != nil || ran.Status != 0 {
		return unverified(fmt.Sprintf("loupe %s was not installed: its `update --check` failed (%s)", version, describe(ran)), reportIt)
	}
	e.say("the new binary ran --version and update --check")
	return nil
}

// reports runs a binary with --version and requires the line that a release of version prints.
func (e Env) reports(ctx context.Context, binary, version string) error {
	ran := e.run(ctx, binary, "--version")
	if ran.Err != nil || ran.Status != 0 {
		return fmt.Errorf("`loupe --version` failed (%s)", describe(ran))
	}
	if got, want := strings.TrimSpace(string(ran.Stdout)), "loupe version "+version; got != want {
		return fmt.Errorf("`loupe --version` printed %q, want %q", got, want)
	}
	return nil
}

// versionAt is the version that the binary at path reports, or nothing when it does not run.
func (e Env) versionAt(ctx context.Context, path string) string {
	ran := e.run(ctx, path, "--version")
	if ran.Err != nil || ran.Status != 0 {
		return ""
	}
	return strings.TrimPrefix(strings.TrimSpace(string(ran.Stdout)), "loupe version ")
}

// copyFile copies a file with its mode through a temporary file, so the copy is whole or not there.
func copyFile(from, to string) error {
	info, err := os.Stat(from)
	if err != nil {
		return err
	}
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.CreateTemp(filepath.Dir(to), ".loupe-previous-")
	if err != nil {
		return err
	}
	_, cerr := io.Copy(out, in)
	if err := out.Chmod(info.Mode().Perm()); cerr == nil {
		cerr = err
	}
	if err := out.Close(); cerr == nil {
		cerr = err
	}
	if cerr == nil {
		cerr = os.Rename(out.Name(), to)
	}
	if cerr != nil {
		_ = os.Remove(out.Name())
	}
	return cerr
}
