package run

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/secondshift-labs/loupe/internal/refusal"
)

const (
	defaultLockTimeoutMS = 3000
	maxLockTimeoutMS     = 60000
	lockRetryInterval    = 25 * time.Millisecond
)

type Held struct {
	file *os.File
}

// ErrHeld is a flock that another process held for the whole wait.
var ErrHeld = errors.New("another process holds the lock")

// Flock takes an exclusive flock on path, creating the file, and tries for up to wait. It returns the open file,
// whose Close releases the lock, or ErrHeld when the lock was held for the whole wait. busy, when set, is called each
// time the lock is found held, so a test can order a race on the lock instead of sleeping.
func Flock(path string, wait time.Duration, busy func()) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if errors.Is(err, fs.ErrPermission) {
		// A flock needs no write access, so a lock file another account created still serves this one.
		f, err = os.Open(path)
	}
	if err != nil {
		return nil, fmt.Errorf("open lock %s: %w", path, err)
	}
	deadline := time.Now().Add(wait)
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			_ = f.Close()
			return nil, fmt.Errorf("lock %s: %w", path, err)
		}
		// The hook fires on every observed hold, before the deadline can turn the same observation into a refusal.
		if busy != nil {
			busy()
		}
		if !time.Now().Before(deadline) {
			_ = f.Close()
			return nil, ErrHeld
		}
		time.Sleep(lockRetryInterval)
	}
}

// Lock takes the run's exclusive flock. The kernel drops a flock when its holder dies, so a timeout means a live
// contender or a wedged process, never a leftover from a crash.
func Lock(dir, command string, getenv func(string) string) (*Held, error) {
	return LockNotifying(dir, command, getenv, nil)
}

// LockNotifying is Lock that calls busy, when set, each time it finds the lock held, so a test can order a race on
// the lock instead of sleeping and hoping the other process got there first.
func LockNotifying(dir, command string, getenv func(string) string, busy func()) (*Held, error) {
	timeout, err := lockTimeout(getenv)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, ".lock")
	f, err := Flock(path, timeout, busy)
	if errors.Is(err, ErrHeld) {
		return nil, heldRefusal(path)
	}
	if err != nil {
		return nil, err
	}
	held := &Held{file: f}
	if err := f.Truncate(0); err != nil {
		_ = held.Unlock()
		return nil, fmt.Errorf("truncate lock %s: %w", path, err)
	}
	if _, err := f.WriteAt([]byte(fmt.Sprintf("%d %s", os.Getpid(), command)), 0); err != nil {
		_ = held.Unlock()
		return nil, fmt.Errorf("write lock %s: %w", path, err)
	}
	return held, nil
}

func (h *Held) Unlock() error {
	unlockErr := syscall.Flock(int(h.file.Fd()), syscall.LOCK_UN)
	closeErr := h.file.Close()
	if unlockErr != nil {
		return fmt.Errorf("unlock %s: %w", h.file.Name(), unlockErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close lock %s: %w", h.file.Name(), closeErr)
	}
	return nil
}

func lockTimeout(getenv func(string) string) (time.Duration, error) {
	v := getenv("LOUPE_LOCK_TIMEOUT_MS")
	if v == "" {
		return defaultLockTimeoutMS * time.Millisecond, nil
	}
	ms, err := strconv.Atoi(v)
	if err != nil || ms < 0 || ms > maxLockTimeoutMS {
		return 0, refusal.New(refusal.Usage,
			fmt.Sprintf("LOUPE_LOCK_TIMEOUT_MS must be an integer from 0 to %d, got %q", maxLockTimeoutMS, v),
			fmt.Sprintf("set LOUPE_LOCK_TIMEOUT_MS to an integer from 0 to %d, or unset it for %d", maxLockTimeoutMS, defaultLockTimeoutMS))
	}
	return time.Duration(ms) * time.Millisecond, nil
}

func heldRefusal(path string) error {
	content, err := os.ReadFile(path)
	pid, command, found := strings.Cut(string(content), " ")
	if err != nil || !found || pid == "" {
		return refusal.New(refusal.Lock,
			fmt.Sprintf("run is locked: %s is held by an unknown process", path),
			"wait for the other loupe process to finish, or stop it, then retry")
	}
	return refusal.New(refusal.Lock,
		fmt.Sprintf("run is locked: %s is held by pid %s (%s)", path, pid, command),
		fmt.Sprintf("wait for pid %s (%s) to finish, or stop it, then retry", pid, command))
}
