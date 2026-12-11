// Package selfupdate installs and removes loupe's own releases. It reads which release is the latest, downloads a
// release's files and checks them against the release's checksums, runs the release's install script, and finds the
// running binary that an update would replace.
package selfupdate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/secondshift-labs/loupe/internal/refusal"
)

const (
	// DefaultReleases is where loupe's releases download from.
	DefaultReleases = "https://github.com/secondshift-labs/loupe/releases"
	// Issues is where a release that fails is reported.
	Issues = "https://github.com/secondshift-labs/loupe/issues"
	// CurlInstall installs the latest release by hand.
	CurlInstall = "curl -fsSL https://secondshift-labs.github.io/loupe/install.sh | sh"
	// MiseTool is mise's name for loupe. OldMiseTool is the name of an install made before the repository moved to
	// secondshift-labs.
	MiseTool    = "github:secondshift-labs/loupe"
	OldMiseTool = "github:eriksaulnier/loupe"

	checksumsAsset = "checksums.txt"
	scriptAsset    = "install.sh"
	downloadLimit  = 60 * time.Second
)

// Latest reads the version from the archive name in the latest release's checksums, as install.sh does, so it needs no
// token and no API call.
func Latest(ctx context.Context, releases string) (string, error) {
	sums, err := download(ctx, releases+"/latest/download/"+checksumsAsset, releases)
	if err != nil {
		return "", err
	}
	prefix, suffix := "loupe_", "_"+runtime.GOOS+"_"+runtime.GOARCH+".tar.gz"
	for _, line := range strings.Split(string(sums), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && strings.HasPrefix(fields[1], prefix) && strings.HasSuffix(fields[1], suffix) {
			return strings.TrimSuffix(strings.TrimPrefix(fields[1], prefix), suffix), nil
		}
	}
	return "", refusal.New(refusal.Download, fmt.Sprintf("the latest release's %s names no archive for %s_%s", checksumsAsset, runtime.GOOS, runtime.GOARCH), "check the release's files at "+releases)
}

// Script downloads a release's install.sh and checks it against the release's checksums. retry is the command to run
// again after a refusal.
func Script(ctx context.Context, releases, version, retry string) ([]byte, error) {
	base := releases + "/download/v" + version + "/"
	sums, err := download(ctx, base+checksumsAsset, releases)
	if err != nil {
		return nil, err
	}
	want := ""
	for _, line := range strings.Split(string(sums), "\n") {
		if fields := strings.Fields(line); len(fields) == 2 && fields[1] == scriptAsset {
			want = fields[0]
		}
	}
	if want == "" {
		return nil, refusal.New(refusal.Download, fmt.Sprintf("the %s of loupe %s does not cover %s", checksumsAsset, version, scriptAsset), "check the release's files at "+releases+"/tag/v"+version)
	}
	script, err := download(ctx, base+scriptAsset, releases)
	if err != nil {
		return nil, err
	}
	got := sha256.Sum256(script)
	if hex.EncodeToString(got[:]) != want {
		return nil, refusal.New(refusal.Download, fmt.Sprintf("%s of loupe %s does not match its %s", scriptAsset, version, checksumsAsset), "run "+retry+" again. If it fails again, report it at "+Issues)
	}
	return script, nil
}

func download(ctx context.Context, url, releases string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, downloadLimit)
	defer cancel()
	fix := "check network access to github.com, and that the release exists at " + releases
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("build the request for %s: %w", url, err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, refusal.New(refusal.Download, fmt.Sprintf("could not download %s: %v", url, err), fix)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, refusal.New(refusal.Download, fmt.Sprintf("could not download %s: HTTP %d", url, resp.StatusCode), fix)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, refusal.New(refusal.Download, fmt.Sprintf("could not download %s: %v", url, err), fix)
	}
	return body, nil
}

// RunScript runs a release's install script with its output on out and env added to this process's environment. retry
// is the command to run again after a refusal.
func RunScript(ctx context.Context, script []byte, version, retry string, out io.Writer, env ...string) error {
	// sh reads the script from stdin, as under curl | sh. The script calls main on its last line, so sh has read all
	// of it before any command that could read stdin starts.
	c := exec.CommandContext(ctx, "sh", "-s")
	c.Env = append(os.Environ(), env...)
	c.Stdin = bytes.NewReader(script)
	c.Stdout, c.Stderr = out, out
	c.WaitDelay = waitDelay
	if err := c.Run(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return fmt.Errorf("run the install script: %w", err)
		}
		r := refusal.New(refusal.InstallFailed, fmt.Sprintf("the install script for loupe %s exited %d", version, exit.ExitCode()), "read the script's output above, then run "+retry+" again")
		r.Details = map[string]any{"exitStatus": exit.ExitCode()}
		return r
	}
	return nil
}

// SetUpPlugins runs the install.sh that the checked archive carries, for the plugins alone, with vars added to its
// environment. LOUPE_ARCHIVE names a copy of the archive, so the script downloads nothing and copies Antigravity's
// skills from bytes that passed the same checks as the binary. retry is the command to run again after a refusal.
func (r *Release) SetUpPlugins(ctx context.Context, retry string, out io.Writer, vars ...string) error {
	dir, err := os.MkdirTemp("", "loupe-archive-")
	path := filepath.Join(dir, "loupe.tar.gz")
	if err == nil {
		defer func() { _ = os.RemoveAll(dir) }()
		err = os.WriteFile(path, r.archive, 0o600)
	}
	if err != nil {
		return fmt.Errorf("copy the checked archive for the install script: %w", err)
	}
	return RunScript(ctx, r.script, r.version, retry, out, append(vars, "LOUPE_ARCHIVE="+path)...)
}

// Unsupported is a running binary that an update cannot replace, and that uninstall cannot remove.
type Unsupported struct {
	// Reason is the refusal's details.reason: mise, renamed or not-writable.
	Reason string
	// Path is the running binary, resolved, and Dir the directory that holds it.
	Path, Dir string
	// Tool is mise's name for the install, for the reason mise.
	Tool string
	msg  string
}

func (u *Unsupported) Error() string { return u.msg }

// Locate returns the path of the binary that runs, through any symlink, so that an update replaces that file. It
// refuses one that the install script would not replace with an *Unsupported. A nil executable means os.Executable.
func Locate(executable func() (string, error)) (string, error) {
	if executable == nil {
		executable = os.Executable
	}
	path, err := executable()
	if err != nil {
		return "", fmt.Errorf("find the running loupe: %w", err)
	}
	if path, err = filepath.EvalSymlinks(path); err != nil {
		return "", fmt.Errorf("resolve the running loupe: %w", err)
	}
	// mise keeps each version in its own directory and links the active one, so the script would act on a copy mise
	// does not manage. MISE_DATA_DIR moves the root, so the tool's own directory name is checked too.
	oldTool := strings.Contains(path, "-eriksaulnier-loupe/")
	if strings.Contains(path, "/mise/installs/") || strings.Contains(path, "-secondshift-labs-loupe/") || oldTool {
		tool := MiseTool
		if oldTool {
			tool = OldMiseTool
		}
		return "", &Unsupported{Reason: "mise", Path: path, Dir: filepath.Dir(path), Tool: tool, msg: fmt.Sprintf("loupe at %s was installed by mise", path)}
	}
	// The script replaces and removes <dir>/loupe, so a binary under any other name would stay as it is.
	if filepath.Base(path) != "loupe" {
		return "", &Unsupported{Reason: "renamed", Path: path, Dir: filepath.Dir(path), msg: fmt.Sprintf("the running binary %s is not named loupe, so the install script would not touch it", path)}
	}
	// The script refuses an unwritable directory with a fix that names LOUPE_INSTALL_DIR, which update and uninstall
	// set themselves, so the check runs here first.
	if err := unix.Access(filepath.Dir(path), unix.W_OK); err != nil {
		return "", &Unsupported{Reason: "not-writable", Path: path, Dir: filepath.Dir(path), msg: fmt.Sprintf("loupe cannot write %s, which holds the running binary: %v", filepath.Dir(path), err)}
	}
	return path, nil
}
