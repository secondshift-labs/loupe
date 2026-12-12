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
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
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
	bound(ctx, c)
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
	// Tool is mise's name for the install, for the reason mise, and Backend its backend, which `mise use` takes.
	Tool, Backend string
	msg           string
}

func (u *Unsupported) Error() string { return u.msg }

// miseMarkers are the files that mise writes into the directory of each tool it installs, with the key that holds
// the name mise's config gives the tool, an alias too, and the key that holds its backend: .mise.backend.toml in the
// tool's directory of the default layout, and .mise-install.toml in each install's directory of the identity layout.
// mise's guide for tools that update themselves names both.
var miseMarkers = []struct{ file, name, backend string }{
	{".mise.backend.toml", "short", "full"},
	{".mise-install.toml", "requested_as", "backend"},
}

// markerMax is the most of a marker that miseMarker reads. mise writes a few lines.
const markerMax = 64 << 10

// toolName is what a name from a marker must look like to go into a command that a person runs, so that a marker
// which somebody else wrote puts no shell syntax in it.
var toolName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9@:/._+-]*$`)

// The marker that miseMarker found above a binary.
const (
	noMarker = iota
	// loupeMarker: a marker of loupe's own install, of either repository.
	loupeMarker
	// otherMarker: a marker of another tool's install, in which somebody put loupe.
	otherMarker
)

// miseMarker looks for one of mise's markers in each directory above the binary at path, up to the root, as mise's
// guide says. The first marker found decides. It is loupe's when its backend names loupe's repository, the old one
// too, and no other. It returns mise's name for the install and its backend: OldMiseTool for an install of the old
// repository, which needs two commands to move, and otherwise the name and the backend that the marker records, or
// MiseTool where either is missing or holds more than a tool's name can.
func miseMarker(path string) (name, backend string, found int) {
	var owner uint32
	if info, err := os.Stat(path); err == nil {
		if st, ok := info.Sys().(*syscall.Stat_t); ok {
			owner = st.Uid
		}
	}
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		for _, m := range miseMarkers {
			data, ok := readMarker(filepath.Join(dir, m.file), owner)
			if !ok {
				continue
			}
			backend := markerValue(data, m.backend)
			switch namesLoupe(backend) {
			case "old":
				return OldMiseTool, OldMiseTool, loupeMarker
			case "none":
				// No backend to read: the marker says nothing, and a marker above it may.
				continue
			case "":
				return "", "", otherMarker
			}
			name, kept := MiseTool, MiseTool
			if n := markerValue(data, m.name); toolName.MatchString(n) {
				name = n
			}
			if toolName.MatchString(backend) {
				kept = backend
			}
			return name, kept, loupeMarker
		}
		if filepath.Dir(dir) == dir {
			return "", "", noMarker
		}
	}
}

// backendKinds are the kinds of backend that mise has, the part of a backend before its colon. A marker of any other
// kind identifies no tool.
var backendKinds = map[string]bool{
	"aqua": true, "asdf": true, "cargo": true, "conda": true, "core": true, "dotnet": true, "forgejo": true,
	"gem": true, "github": true, "gitlab": true, "go": true, "http": true, "npm": true, "pipx": true, "s3": true,
	"spm": true, "ubi": true, "vfox": true,
}

// repoBackends are mise's backends whose tool is a repository, and repoPath is what such a tool looks like:
// owner/name, or more parts, as for a GitLab subgroup or an aqua package.
var (
	repoBackends = map[string]bool{"github": true, "gitlab": true, "forgejo": true, "aqua": true, "ubi": true}
	repoPath     = regexp.MustCompile(`^[A-Za-z0-9_.-]+(/[A-Za-z0-9_.-]+)+$`)
)

// namesLoupe says which of loupe's repositories a backend of mise's, such as github:secondshift-labs/loupe, aqua:… or
// ubi:…[exe=loupe], names: "new", "old", "none" for a backend that identifies no tool, or no text for another tool.
// A backend identifies no tool where it has none, a kind that is none of mise's backends, or a repository backend
// with no owner/name. GitHub reads a repository's name in any case.
func namesLoupe(backend string) string {
	kind, repo, _ := strings.Cut(strings.TrimSpace(backend), ":")
	repo, _, _ = strings.Cut(repo, "[")
	repo, _, _ = strings.Cut(repo, "@")
	repo = strings.TrimSpace(repo)
	switch {
	case !backendKinds[kind], repoBackends[kind] && !repoPath.MatchString(repo), !toolName.MatchString(repo):
		return "none"
	case strings.EqualFold(repo, "secondshift-labs/loupe"):
		return "new"
	case strings.EqualFold(repo, "eriksaulnier/loupe"):
		return "old"
	}
	return ""
}

// readMarker reads a marker that is a regular file, up to markerMax. It opens the file without blocking, so that a
// pipe or a device in a marker's place cannot hold the command that looked, and without following a link, whose target's
// owner says nothing of who put the link there. Only a marker that owner, the binary's
// owner, or root owns is read: mise writes it as the user that installs the binary, and another user who can write
// a shared directory above the binary could otherwise stop loupe from updating it.
func readMarker(path string, owner uint32) ([]byte, bool) {
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW, 0) //nolint:gosec // G304: a fixed name in the binary's own directories.
	if err != nil {
		return nil, false
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, false
	}
	if st, ok := info.Sys().(*syscall.Stat_t); !ok || (st.Uid != owner && st.Uid != 0) || info.Mode().Perm()&0o022 != 0 {
		// A marker that a group or anybody else can write can be changed by somebody who could not write the binary.
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(f, markerMax))
	return data, err == nil
}

// markerValue reads one string of mise's marker, which mise writes as key = "value" lines.
func markerValue(data []byte, key string) string {
	for line := range strings.Lines(string(data)) {
		k, v, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(k) != key {
			continue
		}
		if s, err := strconv.Unquote(strings.TrimSpace(v)); err == nil {
			return s
		}
	}
	return ""
}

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
	// does not manage. mise's marker in the tool's directory says so wherever MISE_DATA_DIR or MISE_INSTALLS_DIR puts
	// it and in any layout, and names loupe as mise's config does, an alias too. Without a marker, the paths below
	// count: MISE_DATA_DIR moves the root, so the tool's own directory name is checked too.
	// Another tool's marker says that the install is not loupe's, and still not loupe's to write: a binary under mise's
	// installs stays refused by its path.
	name, backend, found := miseMarker(path)
	if found == loupeMarker {
		return "", &Unsupported{Reason: "mise", Path: path, Dir: filepath.Dir(path), Tool: name, Backend: backend, msg: fmt.Sprintf("loupe at %s was installed by mise", path)}
	}
	oldTool := strings.Contains(path, "-eriksaulnier-loupe/")
	if strings.Contains(path, "/mise/installs/") || strings.Contains(path, "-secondshift-labs-loupe/") || oldTool {
		tool := MiseTool
		if oldTool {
			tool = OldMiseTool
		}
		return "", &Unsupported{Reason: "mise", Path: path, Dir: filepath.Dir(path), Tool: tool, Backend: tool, msg: fmt.Sprintf("loupe at %s was installed by mise", path)}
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
