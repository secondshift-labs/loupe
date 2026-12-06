package selfupdate

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/secondshift-labs/loupe/internal/refusal"
	"github.com/secondshift-labs/loupe/internal/run"
)

// The update's files at the data root, beside update-check.json.
const (
	stateFile   = "update.json"
	stateLock   = "update.lock"
	installLock = "update-install.lock"
	logFile     = "update.log"
	// lockEvery is how long a wait for a lock rests between tries.
	lockEvery = 25 * time.Millisecond
	// stateWait is how long an update waits for the state lock, which a command holds for one read and one write.
	stateWait = 5 * time.Second
)

// What a background update reports in its record.
const (
	Installed     = "installed"
	PluginsFailed = "plugins-failed"
	Failed        = "failed"
)

// LogPath is the file that takes the output of a background update.
func LogPath(root string) string { return filepath.Join(root, logFile) }

// State is what update.json holds.
type State struct {
	// Background is the update that a command started, until a command has said how it ended.
	Background *Background `json:"background,omitempty"`
	// Skip lists each version whose binary failed where it was installed. The background update skips them.
	Skip []string `json:"skip,omitempty"`
	// AttestedFrom is the first version whose attestation passed here. From then on a release needs one.
	AttestedFrom string `json:"attestedFrom,omitempty"`
}

// Background is the record of an update that a command started.
type Background struct {
	StartedAt time.Time `json:"startedAt"`
	From      string    `json:"from"`
	To        string    `json:"to"`
	// Outcome stays empty until the update ends: Installed, PluginsFailed or Failed.
	Outcome string `json:"outcome,omitempty"`
	// Error is a failed update's message.
	Error string `json:"error,omitempty"`
}

// readState reads update.json. A file that is missing or damaged reads as an empty state, which a write then
// replaces: the state only holds what an update can learn again.
func readState(root string) State {
	var st State
	data, err := os.ReadFile(filepath.Join(root, stateFile))
	if err != nil || json.Unmarshal(data, &st) != nil {
		return State{}
	}
	return st
}

func writeState(root string, st State) error {
	return run.WriteJSONAtomic(filepath.Join(root, stateFile), st)
}

func (st State) skips(version string) bool { return slices.Contains(st.Skip, version) }

// errBusy is a lock that another process held for the whole wait.
var errBusy = errors.New("another loupe holds the lock")

// lock takes an exclusive flock on path, trying for up to wait, and returns what releases it. The kernel drops a
// flock when its holder dies, so a lock that stays held means a live holder, never one left by a crash.
func lock(path string, wait time.Duration) (func(), error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(wait)
	for syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		if !time.Now().Before(deadline) {
			_ = f.Close()
			return nil, errBusy
		}
		time.Sleep(lockEvery)
	}
	return func() { _ = f.Close() }, nil
}

// InstallWait is how long an update waits for another to end.
const InstallWait = time.Minute

// LockInstall takes the lock that keeps two installs apart, waiting up to wait for another to end. It refuses lock
// when the other one is still at work.
func LockInstall(root string, wait time.Duration) (func(), error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	release, err := lock(filepath.Join(root, installLock), wait)
	if errors.Is(err, errBusy) {
		return nil, refusal.New(refusal.Lock, fmt.Sprintf("another loupe update is running, and this one waited %s for it", wait), "run loupe update again once it has ended")
	}
	return release, err
}

// change applies f to the state under the state lock.
func (e Env) change(f func(*State)) error {
	release, err := lock(filepath.Join(e.Root, stateLock), stateWait)
	if err != nil {
		return err
	}
	defer release()
	st := readState(e.Root)
	f(&st)
	return writeState(e.Root, st)
}

// Finish records how a background update ended, in the record that a command made for it. With no outcome, the
// update found nothing to install, and the record goes. It records nothing when the record is another binary's or
// already has an outcome: the update then ran for a person, who read its lines.
func Finish(e Env, to, outcome, message string) error {
	return e.change(func(st *State) {
		b := st.Background
		if b == nil || b.From != e.Version || b.Outcome != "" {
			return
		}
		if outcome == "" {
			st.Background = nil
			return
		}
		if to != "" {
			b.To = to
		}
		b.Outcome, b.Error = outcome, message
	})
}

// Forget drops the record of a background update, once a person's update has put a binary in place.
func Forget(e Env) error {
	return e.change(func(st *State) { st.Background = nil })
}
