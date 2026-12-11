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
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/secondshift-labs/loupe/internal/refusal"
)

// releases serves release files by their path under /releases/, as github.com does.
type releases struct {
	mu       sync.Mutex
	files    map[string][]byte
	url      string
	requests int
}

// lookups counts the requests for the latest release's checksums.
func (r *releases) lookups() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.requests
}

func newReleases(t *testing.T) *releases {
	t.Helper()
	r := &releases{files: map[string][]byte{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		path := strings.TrimPrefix(req.URL.Path, "/releases/")
		r.mu.Lock()
		if path == "latest/download/checksums.txt" {
			r.requests++
		}
		body, ok := r.files[path]
		r.mu.Unlock()
		if !ok {
			http.NotFound(w, req)
			return
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	r.url = srv.URL + "/releases"
	return r
}

type entry struct {
	name, body string
	typ        byte
}

// tarGz is an archive that holds entries, each a regular file unless it names another type.
func tarGz(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for _, e := range entries {
		typ := e.typ
		if typ == 0 {
			typ = tar.TypeReg
		}
		h := &tar.Header{Name: e.name, Mode: 0o755, Typeflag: typ}
		if typ == tar.TypeReg {
			h.Size = int64(len(e.body))
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if typ == tar.TypeReg {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// script is the install.sh that the archive of version carries.
func script(version string) string {
	return "#!/bin/sh\necho 'install.sh of " + version + "'\n"
}

// standIn prints the line that a release of version prints, whatever it is asked, and exits status.
func standIn(version string, status int) string {
	return fmt.Sprintf("#!/bin/sh\necho 'loupe version %s'\nexit %d\n", version, status)
}

func archiveName(version string) string {
	return fmt.Sprintf("loupe_%s_%s_%s.tar.gz", version, runtime.GOOS, runtime.GOARCH)
}

func hexSum(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// publishArchive makes version the latest release, with data as this platform's archive and a checksums.txt that
// covers it and install.sh.
func (r *releases) publishArchive(version string, data []byte) {
	script := []byte("#!/bin/sh\nexit 0\n")
	sums := fmt.Sprintf("%s  install.sh\n%s  %s\n", hexSum(script), hexSum(data), archiveName(version))
	base := "download/v" + version + "/"
	r.files[base+"install.sh"] = script
	r.files[base+archiveName(version)] = data
	r.files[base+"checksums.txt"] = []byte(sums)
	r.files["latest/download/checksums.txt"] = []byte(sums)
}

func (r *releases) publish(t *testing.T, version, binary string) {
	t.Helper()
	r.publishArchive(version, tarGz(t, entry{name: "README.md", body: "readme"}, entry{name: "loupe", body: binary}, entry{name: "install.sh", body: script(version)}))
}

type fixture struct {
	env    Env
	dir    string
	target string
	out    *bytes.Buffer
	rel    *releases
	vars   map[string]string
	gh     func(args []string) Ran
	sign   func(args []string) Ran
	binary func(path string, args []string) (Ran, bool)
	// executed lists each program that ran other than gh and codesign.
	executed []string
}

// newFixture runs as version from a stand-in binary in a directory of its own, with gh answering that no
// archive has an attestation and codesign never reached.
func newFixture(t *testing.T, version string) *fixture {
	t.Helper()
	f := &fixture{dir: t.TempDir(), out: &bytes.Buffer{}, rel: newReleases(t), vars: map[string]string{}}
	f.target = filepath.Join(f.dir, "loupe")
	writeFile(t, f.target, standIn(version, 0), 0o755)
	f.gh = func([]string) Ran { return Ran{Status: 1, Stderr: []byte("gh: Not Found (HTTP 404)")} }
	f.sign = func(args []string) Ran {
		t.Errorf("codesign ran off macOS: %v", args)
		return Ran{Status: 1}
	}
	f.env = Env{
		Root:       t.TempDir(),
		Version:    version,
		Releases:   f.rel.url,
		Executable: func() (string, error) { return f.target, nil },
		Run:        f.run,
		Getenv:     func(name string) string { return f.vars[name] },
		Out:        f.out,
		Now:        func() time.Time { return time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC) },
	}
	return f
}

func (f *fixture) run(ctx context.Context, name string, args ...string) Ran {
	switch name {
	case "gh":
		return f.gh(args)
	case "codesign":
		return f.sign(args)
	}
	f.executed = append(f.executed, name)
	if f.binary != nil {
		if ran, ok := f.binary(name, args); ok {
			return ran
		}
	}
	return Exec(ctx, name, args...)
}

func (f *fixture) install(t *testing.T, background bool) (Done, error) {
	t.Helper()
	return Install(context.Background(), f.env, f.target, background)
}

func writeFile(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// unchanged asserts that the install left the running binary as it was, kept no previous one, and left no
// directory of its own beside the binary.
func (f *fixture) unchanged(t *testing.T, version string) {
	t.Helper()
	if got := readFile(t, f.target); got != standIn(version, 0) {
		t.Errorf("the binary changed to %q", got)
	}
	f.noLeftovers(t, false)
}

func (f *fixture) noLeftovers(t *testing.T, previous bool) {
	t.Helper()
	entries, err := os.ReadDir(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		switch {
		case e.Name() == "loupe":
		case e.Name() == "loupe.previous" && previous:
		case e.Name() == attestedFile:
		default:
			t.Errorf("the install left %s beside the binary", e.Name())
		}
	}
}

func wantRefusal(t *testing.T, err error, code refusal.Code, message string) {
	t.Helper()
	_ = refused(t, err, code, message)
}

// refused is wantRefusal for a test that reads the refusal.
func refused(t *testing.T, err error, code refusal.Code, message string) *refusal.Error {
	t.Helper()
	r, ok := refusal.As(err)
	if !ok {
		t.Fatalf("err = %v, want a %s refusal", err, code)
	}
	if r.Code != code || !strings.Contains(r.Message, message) {
		t.Fatalf("refusal = %s %q, want %s saying %q", r.Code, r.Message, code, message)
	}
	if r.Fix == "" {
		t.Error("the refusal names no fix")
	}
	return r
}

func TestInstallPutsTheNewBinaryInPlace(t *testing.T) {
	f := newFixture(t, "0.21.0")
	f.rel.publish(t, "0.22.0", standIn("0.22.0", 0))
	done, err := f.install(t, false)
	if err != nil {
		t.Fatalf("install: %v\n%s", err, f.out)
	}
	if done.To != "0.22.0" || !done.Swapped || done.Replaced || done.Release == nil {
		t.Fatalf("done = %+v", done)
	}
	if got := string(done.Release.script); got != script("0.22.0") {
		t.Errorf("the release's script is %q", got)
	}
	if !bytes.Equal(done.Release.archive, f.rel.files["download/v0.22.0/"+archiveName("0.22.0")]) {
		t.Error("the release's archive is not the one downloaded")
	}
	if got := readFile(t, f.target); got != standIn("0.22.0", 0) {
		t.Errorf("the binary is %q", got)
	}
	if got := readFile(t, filepath.Join(f.dir, "loupe.previous")); got != standIn("0.21.0", 0) {
		t.Errorf("loupe.previous is %q", got)
	}
	f.noLeftovers(t, true)
	for _, want := range []string{"matches the release's checksums.txt", "loupe 0.22.0 has no attestation", "ran --version and update --check", "Installed loupe 0.22.0 at " + f.target} {
		if !strings.Contains(f.out.String(), want) {
			t.Errorf("output does not say %q:\n%s", want, f.out)
		}
	}
}

func TestInstallLeavesTheLatestAlone(t *testing.T) {
	f := newFixture(t, "0.22.0")
	f.rel.publish(t, "0.22.0", standIn("0.22.0", 0))
	done, err := f.install(t, false)
	if err != nil || done != (Done{To: "0.22.0"}) {
		t.Fatalf("done = %+v, err = %v", done, err)
	}
	if !strings.Contains(f.out.String(), "loupe 0.22.0 is the latest release") {
		t.Errorf("output = %q", f.out)
	}
	f.unchanged(t, "0.22.0")
}

// Another update replaced the binary while this one waited for the lock, so this one installs nothing.
func TestInstallSeesAnotherUpdate(t *testing.T) {
	f := newFixture(t, "0.21.0")
	writeFile(t, f.target, standIn("0.22.0", 0), 0o755)
	done, err := f.install(t, false)
	if err != nil || done != (Done{To: "0.22.0", Replaced: true}) {
		t.Fatalf("done = %+v, err = %v", done, err)
	}
	f.unchanged(t, "0.22.0")
}

// A binary in place that does not run is replaced, not taken for another update's.
func TestInstallReplacesABinaryThatDoesNotRun(t *testing.T) {
	f := newFixture(t, "0.21.0")
	writeFile(t, f.target, standIn("0.21.0", 1), 0o755)
	f.rel.publish(t, "0.22.0", standIn("0.22.0", 0))
	if done, err := f.install(t, false); err != nil || !done.Swapped {
		t.Fatalf("done = %+v, err = %v", done, err)
	}
}

func TestInstallRefusesABadArchive(t *testing.T) {
	cases := []struct {
		name    string
		publish func(t *testing.T, r *releases)
		code    refusal.Code
		message string
	}{
		{"a digest that differs", func(t *testing.T, r *releases) {
			r.publish(t, "0.22.0", standIn("0.22.0", 0))
			r.files["download/v0.22.0/"+archiveName("0.22.0")] = tarGz(t, entry{name: "loupe", body: "tampered"})
		}, refusal.Download, "does not match the checksums.txt of loupe 0.22.0"},
		{"checksums that do not cover the archive", func(t *testing.T, r *releases) {
			r.publish(t, "0.22.0", standIn("0.22.0", 0))
			r.files["download/v0.22.0/checksums.txt"] = []byte(strings.Repeat("0", 64) + "  install.sh\n")
		}, refusal.Download, "does not cover " + archiveName("0.22.0")},
		{"no checksums for the version", func(t *testing.T, r *releases) {
			r.publish(t, "0.22.0", standIn("0.22.0", 0))
			delete(r.files, "download/v0.22.0/checksums.txt")
		}, refusal.Download, "HTTP 404"},
		{"no archive", func(t *testing.T, r *releases) {
			r.publish(t, "0.22.0", standIn("0.22.0", 0))
			delete(r.files, "download/v0.22.0/"+archiveName("0.22.0"))
		}, refusal.Download, "HTTP 404"},
		{"no loupe in it", func(t *testing.T, r *releases) {
			r.publishArchive("0.22.0", tarGz(t, entry{name: "README.md", body: "readme"}))
		}, refusal.ReleaseUnverified, "it has no file named loupe"},
		{"no install.sh in it", func(t *testing.T, r *releases) {
			r.publishArchive("0.22.0", tarGz(t, entry{name: "loupe", body: standIn("0.22.0", 0)}, entry{name: "install.sh", typ: tar.TypeDir}))
		}, refusal.ReleaseUnverified, "it has no file named install.sh"},
		{"loupe as a directory", func(t *testing.T, r *releases) {
			r.publishArchive("0.22.0", tarGz(t, entry{name: "loupe", typ: tar.TypeDir}))
		}, refusal.ReleaseUnverified, "it has no file named loupe"},
		{"not gzip", func(t *testing.T, r *releases) {
			r.publishArchive("0.22.0", []byte("not an archive"))
		}, refusal.ReleaseUnverified, "cannot be installed from"},
		{"gzip of no tar", func(t *testing.T, r *releases) {
			var buf bytes.Buffer
			zw := gzip.NewWriter(&buf)
			_, _ = zw.Write([]byte("not a tar header, and too short for one"))
			_ = zw.Close()
			r.publishArchive("0.22.0", buf.Bytes())
		}, refusal.ReleaseUnverified, "cannot be installed from"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t, "0.21.0")
			c.publish(t, f.rel)
			_, err := f.install(t, false)
			wantRefusal(t, err, c.code, c.message)
			f.unchanged(t, "0.21.0")
		})
	}
}

func TestInstallRefusesAScriptOverTheLimit(t *testing.T) {
	limit := scriptLimit
	scriptLimit = 8
	t.Cleanup(func() { scriptLimit = limit })
	f := newFixture(t, "0.21.0")
	f.rel.publish(t, "0.22.0", standIn("0.22.0", 0))
	_, err := f.install(t, false)
	wantRefusal(t, err, refusal.ReleaseUnverified, fmt.Sprintf("its install.sh is %d bytes, over the limit of 8", len(script("0.22.0"))))
	f.unchanged(t, "0.21.0")
}

// An archive cut short inside install.sh is refused before anything is installed.
func TestExtractRefusesAScriptCutShort(t *testing.T) {
	zr, err := gzip.NewReader(bytes.NewReader(tarGz(t, entry{name: "loupe", body: "binary"}, entry{name: "install.sh", body: strings.Repeat("x", 4096)})))
	if err != nil {
		t.Fatal(err)
	}
	whole, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	// Two 512-byte records for loupe, one header for install.sh and part of its body.
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write(whole[:3*512+100])
	_ = zw.Close()
	if _, err := extract(buf.Bytes(), filepath.Join(t.TempDir(), "loupe")); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("err = %v, want io.ErrUnexpectedEOF", err)
	}
}

// The first entry of each name counts, and a later one changes nothing.
func TestExtractTakesTheFirstOfEachName(t *testing.T) {
	path := filepath.Join(t.TempDir(), "loupe")
	got, err := extract(tarGz(t,
		entry{name: "loupe", body: "first binary"}, entry{name: "install.sh", body: "first script"},
		entry{name: "loupe", body: "second binary"}, entry{name: "install.sh", body: "second script"}), path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "first script" || readFile(t, path) != "first binary" {
		t.Errorf("extract kept %q and %q", readFile(t, path), got)
	}
}

func TestReleaseSetUpPlugins(t *testing.T) {
	r := &Release{version: "0.22.0", archive: []byte("archive bytes"), script: []byte("#!/bin/sh\ncat \"$LOUPE_ARCHIVE\"; printf ' %s %s' \"$LOUPE_VERSION\" \"$EXTRA\"\n")}
	var out bytes.Buffer
	if err := r.SetUpPlugins(context.Background(), "loupe update", &out, "LOUPE_VERSION=0.22.0", "EXTRA=1"); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "archive bytes 0.22.0 1" {
		t.Errorf("the script printed %q", got)
	}
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))
	if err := r.SetUpPlugins(context.Background(), "loupe update", &out); err == nil || !strings.Contains(err.Error(), "copy the checked archive") {
		t.Errorf("err = %v, want the copy to fail", err)
	}
}

func TestInstallRefusesABinaryOverTheLimit(t *testing.T) {
	limit := binaryLimit
	binaryLimit = 8
	t.Cleanup(func() { binaryLimit = limit })
	f := newFixture(t, "0.21.0")
	f.rel.publish(t, "0.22.0", standIn("0.22.0", 0))
	_, err := f.install(t, false)
	wantRefusal(t, err, refusal.ReleaseUnverified, "over the limit of 8")
	f.unchanged(t, "0.21.0")
}

// The new binary gets the mode that install.sh gives it, whatever the umask, and never writes over a file.
func TestExtractSetsTheMode(t *testing.T) {
	umask := syscall.Umask(0o077)
	t.Cleanup(func() { syscall.Umask(umask) })
	path := filepath.Join(t.TempDir(), "loupe")
	archive := tarGz(t, entry{name: "loupe", body: "binary"}, entry{name: "install.sh", body: "script"})
	if _, err := extract(archive, path); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o755 {
		t.Errorf("mode = %v, want 0755", got)
	}
	if _, err := extract(archive, path); !errors.Is(err, os.ErrExist) {
		t.Errorf("extract over a file = %v, want os.ErrExist", err)
	}
}

const team = "ABCDE12345"

// signedOnMac checks the signer on macOS, with the running binary signed by team and the new one by fresh.
func (f *fixture) signedOnMac(t *testing.T, running Ran, fresh bool) {
	t.Helper()
	f.env.GOOS = "darwin"
	f.sign = func(args []string) Ran {
		path := args[len(args)-1]
		switch args[0] {
		case "-dv":
			if want := []string{"-dv", "--verbose=4", f.target}; !slices.Equal(args, want) {
				t.Errorf("codesign %q, want %q", args, want)
			}
			return running
		case "--verify":
			// Written out, not built with requirement, so that a change to the requirement fails here.
			want := []string{"--verify", "--strict", `-R=anchor apple generic and certificate 1[field.1.2.840.113635.100.6.2.6] exists and certificate leaf[field.1.2.840.113635.100.6.1.13] exists and certificate leaf[subject.OU] = "ABCDE12345"`, path}
			if !slices.Equal(args, want) {
				t.Errorf("codesign %q, want %q", args, want)
			}
			if path == f.target {
				return Ran{}
			}
			if fresh {
				return Ran{}
			}
			return Ran{Status: 3, Stderr: []byte("test-requirement: code failed to satisfy specified code requirement(s)")}
		}
		t.Errorf("unexpected codesign %v", args)
		return Ran{Status: 1}
	}
}

func signedBy(team string) Ran {
	return Ran{Stderr: []byte("Executable=/x/loupe\nAuthority=Developer ID Application: Someone (" + team + ")\nTeamIdentifier=" + team + "\n")}
}

func TestInstallChecksTheSigner(t *testing.T) {
	t.Run("the same team", func(t *testing.T) {
		f := newFixture(t, "0.21.0")
		f.rel.publish(t, "0.22.0", standIn("0.22.0", 0))
		f.signedOnMac(t, signedBy(team), true)
		if done, err := f.install(t, false); err != nil || !done.Swapped {
			t.Fatalf("done = %+v, err = %v", done, err)
		}
		if !strings.Contains(f.out.String(), "signed by the Developer ID team "+team) {
			t.Errorf("output = %q", f.out)
		}
	})
	t.Run("another team or none", func(t *testing.T) {
		f := newFixture(t, "0.21.0")
		f.rel.publish(t, "0.22.0", standIn("0.22.0", 0))
		f.signedOnMac(t, signedBy(team), false)
		_, err := f.install(t, false)
		wantRefusal(t, err, refusal.ReleaseUnverified, "no valid signature of the Developer ID team "+team)
		f.unchanged(t, "0.21.0")
	})
	for _, c := range []struct {
		name    string
		running Ran
		verify  Ran
	}{
		{"an unsigned binary", Ran{Status: 1, Stderr: []byte("/x/loupe: code object is not signed at all")}, Ran{}},
		{"a claim the signature does not meet", signedBy(team), Ran{Status: 3}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t, "0.21.0")
			f.rel.publish(t, "0.22.0", standIn("0.22.0", 0))
			f.env.GOOS = "darwin"
			f.sign = func(args []string) Ran {
				if args[0] == "-dv" {
					return c.running
				}
				return c.verify
			}
			if done, err := f.install(t, false); err != nil || !done.Swapped {
				t.Fatalf("done = %+v, err = %v", done, err)
			}
			if !strings.Contains(f.out.String(), "carries no Developer ID signature") {
				t.Errorf("output = %q", f.out)
			}
		})
	}
	for _, c := range []struct {
		name    string
		sign    func(args []string) Ran
		message string
	}{
		{"codesign that does not start", func([]string) Ran { return Ran{Err: errors.New("no codesign")} }, "run codesign: no codesign"},
		{"codesign that fails", func([]string) Ran { return Ran{Status: 2, Stderr: []byte("odd failure")} }, "exited 2: odd failure"},
		{"a verify that does not start", func(args []string) Ran {
			if args[0] == "-dv" {
				return signedBy(team)
			}
			return Ran{Err: errors.New("no codesign")}
		}, "run codesign: no codesign"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t, "0.21.0")
			f.rel.publish(t, "0.22.0", standIn("0.22.0", 0))
			f.env.GOOS = "darwin"
			f.sign = c.sign
			_, err := f.install(t, false)
			if err == nil || !strings.Contains(err.Error(), c.message) {
				t.Fatalf("err = %v, want one saying %q", err, c.message)
			}
			f.unchanged(t, "0.21.0")
		})
	}
	t.Run("a verify of the new binary that does not start", func(t *testing.T) {
		f := newFixture(t, "0.21.0")
		f.rel.publish(t, "0.22.0", standIn("0.22.0", 0))
		f.env.GOOS = "darwin"
		f.sign = func(args []string) Ran {
			switch {
			case args[0] == "-dv":
				return signedBy(team)
			case args[len(args)-1] == f.target:
				return Ran{}
			}
			return Ran{Err: errors.New("no codesign")}
		}
		if _, err := f.install(t, false); err == nil || !strings.Contains(err.Error(), "run codesign") {
			t.Fatalf("err = %v", err)
		}
		f.unchanged(t, "0.21.0")
	})
}

var attested = Ran{Stdout: []byte(`{"attestations":[{"bundle":{}}]}`)}

func TestInstallChecksTheAttestation(t *testing.T) {
	cases := []struct {
		name     string
		api      Ran
		verify   Ran
		from     string
		require  bool
		code     refusal.Code
		message  string
		fix      string
		line     string
		recorded string
	}{
		{name: "an attestation that passes", api: attested, line: "the attestation of loupe 0.22.0 passed", recorded: "0.22.0"},
		{name: "an attestation after an earlier one", api: attested, from: "0.21.0\n", line: "passed", recorded: "0.21.0"},
		{name: "an attestation after a damaged record", api: attested, from: "garbage", line: "passed", recorded: "0.22.0"},
		{name: "none after a damaged record", api: Ran{Status: 1, Stderr: []byte("HTTP 404")}, from: "garbage", code: refusal.ReleaseUnverified, message: "the record of an earlier one cannot be read", fix: "remove "},
		{name: "none after a record that is not a file", api: Ran{Status: 1, Stderr: []byte("HTTP 404")}, from: "/", code: refusal.ReleaseUnverified, message: "is a directory"},
		{name: "an attestation that fails", api: attested, verify: Ran{Status: 1, Stderr: []byte("verification failed")}, code: refusal.ReleaseUnverified, message: "did not pass: exit status 1: verification failed", fix: reportIt},
		{name: "a verify that does not start", api: attested, verify: Ran{Err: errors.New("no gh")}, code: refusal.ReleaseUnverified, message: "did not pass: no gh"},
		{name: "none on a machine that had one", api: Ran{Status: 1, Stderr: []byte("HTTP 404")}, from: "0.21.0", code: refusal.ReleaseUnverified, message: "has no attestation, and the attestation of an earlier release passed here (0.21.0)", fix: reportIt},
		{name: "none where one is required", api: Ran{Status: 1, Stderr: []byte("HTTP 404")}, require: true, code: refusal.ReleaseUnverified, message: "LOUPE_REQUIRE_ATTESTATION is set", fix: "unset LOUPE_REQUIRE_ATTESTATION to install a release without one"},
		{name: "none", api: Ran{Status: 1, Stderr: []byte("HTTP 404")}, line: "loupe 0.22.0 has no attestation"},
		{name: "an empty answer", api: Ran{Stdout: []byte(`{"attestations":[]}`)}, line: "loupe 0.22.0 has no attestation"},
		{name: "gh signed out", api: Ran{Status: 4, Stderr: []byte("gh auth login")}, line: "could not ask GitHub whether loupe 0.22.0 has an attestation, so it counts as having none"},
		{name: "gh missing", api: Ran{Err: errors.New("executable file not found")}, line: "run gh: executable file not found"},
		{name: "an answer that is not JSON", api: Ran{Stdout: []byte("<html>")}, line: "printed no JSON"},
		{name: "no answer on a machine that had one", api: Ran{Status: 4, Stderr: []byte("gh auth login")}, from: "0.21.0", code: refusal.ReleaseUnverified, message: "could not ask GitHub", fix: "check `gh auth status` and the network, then run loupe update again"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t, "0.21.0")
			f.rel.publish(t, "0.22.0", standIn("0.22.0", 0))
			record := filepath.Join(f.dir, attestedFile)
			switch c.from {
			case "":
			case "/":
				if err := os.Mkdir(record, 0o755); err != nil {
					t.Fatal(err)
				}
			default:
				writeFile(t, record, c.from, 0o644)
			}
			if c.require {
				f.vars[RequireAttestationEnv] = "1"
			}
			digest := hexSum(f.rel.files["download/v0.22.0/"+archiveName("0.22.0")])
			f.gh = func(args []string) Ran {
				if args[0] == "api" {
					if want := "repos/secondshift-labs/loupe/attestations/sha256:" + digest; !strings.Contains(strings.Join(args, " "), want) {
						t.Errorf("gh %v does not ask about %s", args, want)
					}
					return c.api
				}
				want := []string{"attestation", "verify", filepath.Join(filepath.Dir(args[2]), archiveName("0.22.0")), "--hostname", "github.com", "--repo", "secondshift-labs/loupe", "--predicate-type", provenance,
					// Split at the @, which check-tests.sh refuses in a URL: the identity is never fetched.
					"--cert-identity", "https://github.com/secondshift-labs/loupe/.github/workflows/release.yml" + "@refs/heads/main", "--source-ref", "refs/heads/main"}
				if !slices.Equal(args, want) {
					t.Errorf("gh %q, want %q", args, want)
				}
				return c.verify
			}
			done, err := f.install(t, false)
			if c.code != "" {
				r := refused(t, err, c.code, c.message)
				if c.fix != "" && !strings.HasPrefix(r.Fix, c.fix) {
					t.Errorf("fix = %q, want %q", r.Fix, c.fix)
				}
				f.unchanged(t, "0.21.0")
				return
			}
			if err != nil || !done.Swapped {
				t.Fatalf("done = %+v, err = %v\n%s", done, err, f.out)
			}
			if !strings.Contains(f.out.String(), c.line) {
				t.Errorf("output does not say %q:\n%s", c.line, f.out)
			}
			if got := readRatchet(f.target); got.from != c.recorded || got.err != nil {
				t.Errorf("%s holds %q (%v), want %q", attestedFile, got.from, got.err, c.recorded)
			}
		})
	}
}

// The new binary is code from the download, so nothing runs it until its signer and its attestation have passed.
func TestInstallRunsNoBinaryThatAFailedCheckRefused(t *testing.T) {
	for name, refuse := range map[string]func(t *testing.T, f *fixture){
		"another signer": func(t *testing.T, f *fixture) { f.signedOnMac(t, signedBy(team), false) },
		"a failed attestation": func(_ *testing.T, f *fixture) {
			f.gh = func(args []string) Ran {
				if args[0] == "api" {
					return attested
				}
				return Ran{Status: 1, Stderr: []byte("verification failed")}
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "0.21.0")
			f.rel.publish(t, "0.22.0", standIn("0.22.0", 0))
			refuse(t, f)
			_, err := f.install(t, false)
			wantRefusal(t, err, refusal.ReleaseUnverified, "")
			for _, ran := range f.executed {
				if strings.Contains(ran, ".loupe-update-") {
					t.Errorf("the downloaded binary ran: %s", ran)
				}
			}
		})
	}
}

// A record that cannot be written refuses the install, so a binary that passed is never left without one.
func TestInstallRefusesWhenTheRecordCannotBeWritten(t *testing.T) {
	f := newFixture(t, "0.21.0")
	f.rel.publish(t, "0.22.0", standIn("0.22.0", 0))
	if err := os.Mkdir(filepath.Join(f.dir, attestedFile), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(f.dir, attestedFile, "keep"), "", 0o644)
	f.gh = func(args []string) Ran {
		if args[0] == "api" {
			return attested
		}
		return Ran{}
	}
	if _, err := f.install(t, false); err == nil || !strings.Contains(err.Error(), "record that the attestation of loupe 0.22.0 passed") {
		t.Fatalf("err = %v, want the record to fail", err)
	}
	f.unchanged(t, "0.21.0")
}

func TestInstallRunsTheNewBinaryFirst(t *testing.T) {
	cases := []struct {
		name    string
		binary  string
		check   Ran
		message string
	}{
		{"a binary of another version", standIn("0.99.0", 0), Ran{}, `printed "loupe version 0.99.0", want "loupe version 0.22.0"`},
		{"a binary that fails", standIn("0.22.0", 7), Ran{}, "failed (exit status 7: loupe version 0.22.0)"},
		{"a binary whose update --check fails", standIn("0.22.0", 0), Ran{Status: 1, Stderr: []byte("panic: boom")}, "its `update --check` failed (exit status 1: panic: boom)"},
		{"a binary whose update --check does not end", standIn("0.22.0", 0), Ran{Err: context.DeadlineExceeded}, "its `update --check` failed (context deadline exceeded)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t, "0.21.0")
			f.rel.publish(t, "0.22.0", c.binary)
			f.binary = func(path string, args []string) (Ran, bool) {
				if path != f.target && len(args) == 2 && args[0] == "update" && args[1] == "--check" {
					return c.check, true
				}
				return Ran{}, false
			}
			_, err := f.install(t, false)
			wantRefusal(t, err, refusal.ReleaseUnverified, c.message)
			f.unchanged(t, "0.21.0")
		})
	}
}

// failsInPlace makes the binary at the target fail --version once the install has replaced it.
func (f *fixture) failsInPlace(also func()) {
	runs := 0
	f.binary = func(path string, args []string) (Ran, bool) {
		if path != f.target {
			return Ran{}, false
		}
		if runs++; runs == 1 {
			return Ran{Stdout: []byte("loupe version " + f.env.Version + "\n")}, true
		}
		if also != nil {
			also()
		}
		return Ran{Status: 139, Stderr: []byte("segmentation fault")}, true
	}
}

func TestInstallPutsTheOldBinaryBack(t *testing.T) {
	f := newFixture(t, "0.21.0")
	f.rel.publish(t, "0.22.0", standIn("0.22.0", 0))
	f.failsInPlace(nil)
	_, err := f.install(t, false)
	r := refused(t, err, refusal.InstallFailed, "loupe 0.22.0 failed where it was installed (`loupe --version` failed (exit status 139: segmentation fault)); loupe 0.21.0 is back in its place")
	if r.Details["rolledBack"] != true {
		t.Errorf("details = %v", r.Details)
	}
	f.unchanged(t, "0.21.0")
	if got := readState(f.env.Root).Skip; len(got) != 1 || got[0] != "0.22.0" {
		t.Errorf("skip = %v", got)
	}

	// The background update skips it from then on.
	f.binary = nil
	f.out.Reset()
	if done, err := f.install(t, true); err != nil || done.Swapped {
		t.Fatalf("background: done = %+v, err = %v", done, err)
	}
	if !strings.Contains(f.out.String(), "the background update skips it") {
		t.Errorf("output = %q", f.out)
	}
	f.unchanged(t, "0.21.0")

	// A person's update tries it again, and takes it off the list once it runs.
	if done, err := f.install(t, false); err != nil || !done.Swapped {
		t.Fatalf("again: done = %+v, err = %v", done, err)
	}
	if got := readState(f.env.Root).Skip; len(got) != 0 {
		t.Errorf("skip = %v after the release ran", got)
	}
}

// The skip list keeps one entry for a version that failed twice.
func TestInstallSkipsAVersionOnce(t *testing.T) {
	f := newFixture(t, "0.21.0")
	f.rel.publish(t, "0.22.0", standIn("0.22.0", 0))
	for range 2 {
		f.failsInPlace(nil)
		_, err := f.install(t, false)
		wantRefusal(t, err, refusal.InstallFailed, "back in its place")
	}
	if got := readState(f.env.Root).Skip; len(got) != 1 {
		t.Errorf("skip = %v", got)
	}
}

func TestInstallSaysWhenTheOldBinaryCannotGoBack(t *testing.T) {
	f := newFixture(t, "0.21.0")
	f.rel.publish(t, "0.22.0", standIn("0.22.0", 0))
	previous := filepath.Join(f.dir, "loupe.previous")
	f.failsInPlace(func() { _ = os.Remove(previous) })
	_, err := f.install(t, false)
	if err == nil || !strings.Contains(err.Error(), "the previous binary could not be put back") {
		t.Fatalf("err = %v", err)
	}
	if _, ok := refusal.As(err); ok {
		t.Error("a binary that could not go back is a fault, not a refusal")
	}
}

// A data root whose state cannot be written stops nothing that the binary needs.
func TestInstallWithAStateThatCannotBeWritten(t *testing.T) {
	t.Run("a release that runs", func(t *testing.T) {
		f := newFixture(t, "0.21.0")
		f.env.Root = filepath.Join(t.TempDir(), "missing", "root")
		f.rel.publish(t, "0.22.0", standIn("0.22.0", 0))
		done, err := f.install(t, false)
		if !done.Swapped || err == nil {
			t.Fatalf("done = %+v, err = %v; want the binary in place and the state's error", done, err)
		}
	})
	t.Run("a release that fails in its place", func(t *testing.T) {
		f := newFixture(t, "0.21.0")
		f.env.Root = filepath.Join(t.TempDir(), "missing", "root")
		f.rel.publish(t, "0.22.0", standIn("0.22.0", 0))
		f.failsInPlace(nil)
		_, err := f.install(t, false)
		wantRefusal(t, err, refusal.InstallFailed, "back in its place")
		if !strings.Contains(f.out.String(), "could not put loupe 0.22.0 on the skip list") {
			t.Errorf("output = %q", f.out)
		}
	})
}

func TestInstallFailures(t *testing.T) {
	t.Run("no release", func(t *testing.T) {
		f := newFixture(t, "0.21.0")
		_, err := f.install(t, false)
		wantRefusal(t, err, refusal.Download, "HTTP 404")
	})
	t.Run("a directory that cannot be written", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root writes into any directory")
		}
		f := newFixture(t, "0.21.0")
		f.rel.publish(t, "0.22.0", standIn("0.22.0", 0))
		if err := os.Chmod(f.dir, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(f.dir, 0o755) })
		if _, err := f.install(t, false); err == nil || !strings.Contains(err.Error(), "make a directory beside") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("a previous binary that is a directory", func(t *testing.T) {
		f := newFixture(t, "0.21.0")
		f.rel.publish(t, "0.22.0", standIn("0.22.0", 0))
		if err := os.MkdirAll(filepath.Join(f.dir, "loupe.previous", "x"), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := f.install(t, false); err == nil || !strings.Contains(err.Error(), "keep the running binary as") {
			t.Fatalf("err = %v", err)
		}
		if got := readFile(t, f.target); got != standIn("0.21.0", 0) {
			t.Errorf("the binary changed to %q", got)
		}
	})
}

func TestCopyFileFailures(t *testing.T) {
	dir := t.TempDir()
	if err := copyFile(filepath.Join(dir, "missing"), filepath.Join(dir, "to")); err == nil {
		t.Error("copied a file that is not there")
	}
	from := filepath.Join(dir, "from")
	writeFile(t, from, "x", 0o755)
	if err := copyFile(from, filepath.Join(dir, "missing", "to")); err == nil {
		t.Error("copied into a directory that is not there")
	}
	if err := copyFile(dir, filepath.Join(dir, "to")); err == nil {
		t.Error("copied a directory")
	}
	if os.Geteuid() != 0 {
		unreadable := filepath.Join(dir, "unreadable")
		writeFile(t, unreadable, "x", 0o000)
		if err := copyFile(unreadable, filepath.Join(dir, "to")); err == nil {
			t.Error("copied a file it cannot read")
		}
	}
}

// The new binary that passed every check can still fail to move into place, and the running one stays.
func TestInstallSaysWhenTheNewBinaryCannotMove(t *testing.T) {
	f := newFixture(t, "0.21.0")
	f.rel.publish(t, "0.22.0", standIn("0.22.0", 0))
	f.binary = func(path string, args []string) (Ran, bool) {
		if path == f.target || !slices.Equal(args, []string{"update", "--check"}) {
			return Ran{}, false
		}
		// The last run before the move takes the binary away from under it.
		if err := os.Remove(path); err != nil {
			t.Error(err)
		}
		return Ran{}, true
	}
	if _, err := f.install(t, false); err == nil || !strings.Contains(err.Error(), "put the new binary at "+f.target) {
		t.Fatalf("err = %v, want the move to fail", err)
	}
	if got := readFile(t, f.target); got != standIn("0.21.0", 0) {
		t.Errorf("the binary changed to %q", got)
	}
}

// The archive is written beside the binary, and a directory that refuses it refuses the install.
func TestInstallSaysWhenTheArchiveCannotBeWritten(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into any directory")
	}
	f := newFixture(t, "0.21.0")
	f.rel.publish(t, "0.22.0", standIn("0.22.0", 0))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/releases/")
		if strings.HasSuffix(path, ".tar.gz") {
			dirs, _ := filepath.Glob(filepath.Join(f.dir, ".loupe-update-*"))
			for _, dir := range dirs {
				if err := os.Chmod(dir, 0o555); err != nil {
					t.Error(err)
				}
			}
		}
		_, _ = w.Write(f.rel.files[path])
	}))
	t.Cleanup(srv.Close)
	f.env.Releases = srv.URL + "/releases"
	if _, err := f.install(t, false); err == nil || !strings.Contains(err.Error(), "write "+f.dir) {
		t.Fatalf("err = %v, want the archive's write to fail", err)
	}
	f.unchanged(t, "0.21.0")
}

func TestLockInstall(t *testing.T) {
	dir, root := t.TempDir(), t.TempDir()
	release, err := LockInstall(dir, root, 0)
	if err != nil {
		t.Fatal(err)
	}
	// Another data root that the same binary serves still waits for this install.
	_, err = LockInstall(dir, t.TempDir(), 50*time.Millisecond)
	wantRefusal(t, err, refusal.Lock, "another loupe update is running")
	release()
	again, err := LockInstall(dir, root, 0)
	if err != nil {
		t.Fatalf("the locks stayed held after their release: %v", err)
	}
	again()

	file := filepath.Join(t.TempDir(), "file")
	writeFile(t, file, "", 0o644)
	if _, err := LockInstall(filepath.Join(file, "dir"), root, 0); err == nil {
		t.Error("took a lock under a file")
	}
	if _, err := LockInstall(dir, filepath.Join(file, "root"), 0); err == nil {
		t.Error("took a lock under a file")
	}
}

// A loupe from before the lock beside the binary takes only the one at the data root, so an update holds that one too
// and never runs beside an older one.
func TestLockInstallWaitsForAnOlderUpdate(t *testing.T) {
	dir, root := t.TempDir(), t.TempDir()
	older, err := lock(filepath.Join(root, "update-install.lock"), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer older()
	_, err = LockInstall(dir, root, 50*time.Millisecond)
	wantRefusal(t, err, refusal.Lock, "another loupe update is running")
	if again, err := LockInstall(dir, t.TempDir(), 0); err != nil {
		t.Fatalf("the refusal left the lock beside the binary held: %v", err)
	} else {
		again()
	}
}

func TestReadStateTreatsDamageAsEmpty(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, stateFile), "{not json", 0o644)
	if st := readState(root); st.Background != nil || len(st.Skip) != 0 {
		t.Errorf("state = %+v", st)
	}
}

func TestExec(t *testing.T) {
	ran := Exec(context.Background(), "sh", "-c", "echo out; echo err >&2; exit 3")
	if ran.Err != nil || ran.Status != 3 || string(ran.Stdout) != "out\n" || string(ran.Stderr) != "err\n" {
		t.Errorf("ran = %+v", ran)
	}
	if ran := Exec(context.Background(), filepath.Join(t.TempDir(), "missing")); ran.Err == nil {
		t.Errorf("ran = %+v, want an error for a command that is not there", ran)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if ran := Exec(ctx, "sh", "-c", "sleep 5"); ran.Err == nil {
		t.Errorf("ran = %+v, want an error for a command that was stopped", ran)
	}
}

// A child that a killed program left behind can hold its output open, and a run waits for that output, so a deadline
// ends a hung update only when the run stops waiting soon after the kill. The deadline also ends that child, or it
// would still run once the install lock is released.
func TestARunEndsSoonAfterItsDeadline(t *testing.T) {
	for name, run := range map[string]func(ctx context.Context, pidFile string) error{
		"Exec": func(ctx context.Context, pidFile string) error {
			return Exec(ctx, "sh", "-c", "sleep 15 & echo $! > '"+pidFile+"'; wait").Err
		},
		"RunScript": func(ctx context.Context, pidFile string) error {
			return RunScript(ctx, []byte("sleep 15 &\necho $! > '"+pidFile+"'\nwait\n"), "0.22.0", "loupe update", io.Discard)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			pidFile := filepath.Join(t.TempDir(), "pid")
			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
			defer cancel()
			started := time.Now()
			if err := run(ctx, pidFile); err == nil {
				t.Error("a run that its deadline stopped reported no error")
			}
			if took := time.Since(started); took > 10*time.Second {
				t.Errorf("the run returned %s after its deadline", took)
			}
			pid, err := strconv.Atoi(strings.TrimSpace(readFile(t, pidFile)))
			if err != nil {
				t.Fatal(err)
			}
			for gone := time.Now().Add(5 * time.Second); syscall.Kill(pid, 0) == nil; time.Sleep(50 * time.Millisecond) {
				if time.Now().After(gone) {
					_ = syscall.Kill(pid, syscall.SIGKILL)
					t.Fatalf("the child %d still runs after the deadline ended its run", pid)
				}
			}
		})
	}
}

func TestDescribe(t *testing.T) {
	for _, c := range []struct {
		ran  Ran
		want string
	}{
		{Ran{Err: errors.New("gone")}, "gone"},
		{Ran{Status: 2, Stderr: []byte(" bad \n")}, "exit status 2: bad"},
		{Ran{Status: 2, Stdout: []byte("out")}, "exit status 2: out"},
		{Ran{Status: 2}, "exit status 2"},
	} {
		if got := describe(c.ran); got != c.want {
			t.Errorf("describe(%+v) = %q, want %q", c.ran, got, c.want)
		}
	}
}

// With no runner, no reader of the environment and no writer, an Env runs commands itself and says nothing.
func TestEnvDefaults(t *testing.T) {
	var e Env
	if ran := e.run(context.Background(), "sh", "-c", "exit 4"); ran.Status != 4 {
		t.Errorf("ran = %+v", ran)
	}
	if e.getenv("HOME") != "" {
		t.Error("an Env with no Getenv read the environment")
	}
	e.say("nothing to see")
	if e.now().IsZero() {
		t.Error("an Env with no clock has no time")
	}
}
