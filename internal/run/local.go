package run

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/secondshift-labs/loupe/internal/refusal"
)

// LocalEntry is returned by WalkLocal for each numeric local run directory.
type LocalEntry struct {
	N   int
	Dir string
}

// NextLocal allocates the next local run number under a lock, writes n+1 to local/next, and creates the run
// directory through CreateRun. target.Local must not be nil; NextLocal sets its N field before writing.
func NextLocal(root, cmd string, getenv func(string) string, target Target, diff, draftJSON []byte, optional map[string][]byte) (string, Ref, error) {
	localRoot := LocalRoot(root)
	if err := os.MkdirAll(localRoot, 0o755); err != nil {
		return "", Ref{}, fmt.Errorf("create local runs directory %s: %w", localRoot, err)
	}
	held, err := Lock(localRoot, cmd, getenv)
	if err != nil {
		return "", Ref{}, err
	}
	defer func() { _ = held.Unlock() }()

	n, err := readLocalNext(localRoot)
	if err != nil {
		return "", Ref{}, err
	}
	// A counter lost while runs remain starts again at 1. Refused before the counter moves, so every call says the
	// same.
	if _, err := os.Lstat(LocalDir(root, n)); err == nil {
		return "", Ref{}, counterBehind(root, n)
	}
	if err := writeLocalNext(localRoot, n+1); err != nil {
		return "", Ref{}, err
	}

	target.Local.N = n
	dir := LocalDir(root, n)
	if err := CreateRun(dir, target, diff, draftJSON, optional); err != nil {
		return "", Ref{}, err
	}

	prefix := target.Local.Prefix
	return dir, Ref{Local: n, Prefix: prefix}, nil
}

// counterBehind names the number after the last run in its fix, since a lost counter leaves no file to inspect. Runs it
// cannot list could hide the last one, so then it names no number.
func counterBehind(root string, n int) error {
	next := filepath.Join(LocalRoot(root), "next")
	runs, err := WalkLocal(root)
	if err != nil {
		return refusal.New(refusal.Record,
			fmt.Sprintf("cannot read %s: it names local run %d, which already exists, and the runs cannot be listed: %v", next, n, err),
			"make "+shellQuote(LocalRoot(root))+" readable, then run the command again")
	}
	free := n + 1
	if len(runs) > 0 {
		free = max(free, runs[len(runs)-1].N+1)
	}
	return refusal.New(refusal.Record, fmt.Sprintf("cannot read %s: it names local run %d, which already exists", next, n),
		fmt.Sprintf("set the counter past the last run with: echo %d > %s", free, shellQuote(next)))
}

var shellSafe = regexp.MustCompile(`^[A-Za-z0-9@%+=:,./_-]+$`)

// shellQuote keeps a printed fix pasteable when the data root has spaces or shell metacharacters.
func shellQuote(s string) string {
	if shellSafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func readLocalNext(localRoot string) (int, error) {
	path := filepath.Join(localRoot, "next")
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return 1, nil
	}
	if err != nil {
		return 0, RecordRefusal(path, err)
	}
	n, convErr := strconv.Atoi(strings.TrimSpace(string(data)))
	if convErr != nil || n < 1 {
		return 0, RecordRefusal(path, fmt.Errorf("cannot parse local run counter: %q", data))
	}
	return n, nil
}

func writeLocalNext(localRoot string, n int) error {
	return WriteFileAtomic(filepath.Join(localRoot, "next"), []byte(strconv.Itoa(n)))
}

// WalkLocal returns every local run in numeric order, skipping non-numeric and non-directory entries.
func WalkLocal(root string) ([]LocalEntry, error) {
	names, err := subdirs(LocalRoot(root))
	if err != nil {
		return nil, err
	}
	var ns []int
	for _, name := range names {
		n, err := strconv.Atoi(name)
		if err == nil && n >= 1 {
			ns = append(ns, n)
		}
	}
	sort.Ints(ns)
	entries := make([]LocalEntry, 0, len(ns))
	for _, n := range ns {
		entries = append(entries, LocalEntry{N: n, Dir: LocalDir(root, n)})
	}
	return entries, nil
}

// HasReturn reports whether the run directory contains a return.json, which seals the run.
func HasReturn(dir string) (bool, error) {
	return exists(filepath.Join(dir, "return.json"))
}

// noLocalRun returns a no-run refusal for a local ref, with a fix that names loupe list.
func noLocalRun(ref Ref) error {
	return refusal.New(refusal.NoRun,
		fmt.Sprintf("no run found for %s", ref),
		"loupe list")
}
