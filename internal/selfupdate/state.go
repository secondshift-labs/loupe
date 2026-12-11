package selfupdate

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/secondshift-labs/loupe/internal/refusal"
	"github.com/secondshift-labs/loupe/internal/run"
)

// The update's files at the data root, beside update-check.json.
const (
	stateFile = "update.json"
	stateLock = "update.lock"
	logFile   = "update.log"
)

// installLock sits beside the binary, as attestedFile does: one binary can serve several data roots, and two updates
// that swap it MUST NOT run at once whatever root each resolves. rootInstallLock sits at the data root, the only lock
// an older loupe takes, so an update holds both and never runs beside an older one.
const (
	installLock     = "loupe.lock"
	rootInstallLock = "update-install.lock"
)

// stateWait is how long an update waits for the state lock, which a command holds for one read and one write. A
// variable, so that a test can lower it.
var stateWait = 5 * time.Second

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
// replaces: the state only holds what an update can learn again. The record of an attestation that passed, which
// it could not, is loupe.attested beside the binary.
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

// lock takes an exclusive flock on path, trying for up to wait, and returns what releases it. It returns run.ErrHeld
// when another process held it for the whole wait. The kernel drops a flock when its holder dies, so a lock that
// stays held means a live holder, never one left by a crash.
func lock(path string, wait time.Duration) (func(), error) {
	f, err := run.Flock(path, wait, nil)
	if err != nil {
		return nil, err
	}
	return func() { _ = f.Close() }, nil
}

// InstallWait is how long an update waits for another to end.
const InstallWait = time.Minute

// LockInstall takes the locks that keep two installs into dir apart, the one beside the binary and then the one at
// root, waiting up to wait for each. It refuses lock when another update is still at work.
func LockInstall(dir, root string, wait time.Duration) (func(), error) {
	releaseDir, err := lockInstall(filepath.Join(dir, installLock), wait)
	if err != nil {
		return nil, err
	}
	releaseRoot, err := lockInstall(filepath.Join(root, rootInstallLock), wait)
	if err != nil {
		releaseDir()
		return nil, err
	}
	return func() {
		releaseRoot()
		releaseDir()
	}, nil
}

func lockInstall(path string, wait time.Duration) (func(), error) {
	release, err := lock(path, wait)
	if errors.Is(err, run.ErrHeld) {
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
