package run

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// Session is a running review's shared flock on the run. The kernel drops it when the process ends by any route, so
// an open session is always a live one; several reviews of one run can hold it at once.
type Session struct {
	file *os.File
}

func sessionPath(dir string) string { return filepath.Join(dir, ".review") }

func HoldSession(dir string) (*Session, error) {
	path := sessionPath(dir)
	f, err := os.OpenFile(path, os.O_RDONLY|os.O_CREATE, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open review session %s: %w", path, err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_SH); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("hold review session %s: %w", path, err)
	}
	return &Session{file: f}, nil
}

// Alone reports whether no other review holds the session. A shared flock cannot be counted, so it upgrades this one
// to exclusive in place, which fails while another is held, and takes the shared lock back either way: other probes
// see the session open throughout but for the instants the kernel swaps the lock.
func (s *Session) Alone() (bool, error) {
	err := syscall.Flock(int(s.file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err != nil && !errors.Is(err, syscall.EWOULDBLOCK) {
		return false, fmt.Errorf("probe review session %s: %w", s.file.Name(), err)
	}
	// A failed upgrade may have dropped the shared lock.
	if shareErr := syscall.Flock(int(s.file.Fd()), syscall.LOCK_SH); shareErr != nil {
		return false, fmt.Errorf("hold review session %s again: %w", s.file.Name(), shareErr)
	}
	return err == nil, nil
}

func (s *Session) Release() error {
	unlockErr := syscall.Flock(int(s.file.Fd()), syscall.LOCK_UN)
	closeErr := s.file.Close()
	if unlockErr != nil {
		return fmt.Errorf("release review session %s: %w", s.file.Name(), unlockErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close review session %s: %w", s.file.Name(), closeErr)
	}
	return nil
}

// SessionOpen reports whether any review of the run is running: an exclusive flock fails only while one holds it.
func SessionOpen(dir string) (bool, error) {
	path := sessionPath(dir)
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("open review session %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	switch {
	case errors.Is(err, syscall.EWOULDBLOCK):
		return true, nil
	case err != nil:
		return false, fmt.Errorf("probe review session %s: %w", path, err)
	}
	return false, syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
}

// roundsListed runs after OpenSession lists the rounds. Tests set it to create a round between the listing and the
// probes.
var roundsListed = func() {}

// OpenSession reports a review running on any round of ref's pull request: the resolved run first, then the others
// newest first. A new round is a new run, so a per-run probe would let a second pane open on the same pull request.
// For local refs, only that run's directory is probed.
func OpenSession(root string, ref Ref) (Ref, bool, error) {
	if ref.Local > 0 {
		open, err := SessionOpen(LocalDir(root, ref.Local))
		if err != nil {
			return Ref{}, false, err
		}
		if open {
			return ref, true, nil
		}
		return Ref{}, false, nil
	}
	// A review that carries to a new round holds the new round before it lets go of the old one. A scan that listed the
	// rounds before the new one appeared lists them again, so it cannot find the old one let go and miss the new one.
	probed := map[int]bool{}
	for {
		rounds, err := Rounds(root, ref.Owner, ref.Repo, ref.Number)
		if err != nil {
			return Ref{}, false, err
		}
		roundsListed()
		order := []int{ref.Round}
		for i := len(rounds) - 1; i >= 0; i-- {
			if rounds[i] != ref.Round {
				order = append(order, rounds[i])
			}
		}
		fresh := false
		for _, round := range order {
			if probed[round] {
				continue
			}
			probed[round], fresh = true, true
			open, err := SessionOpen(RunDir(root, ref.Owner, ref.Repo, ref.Number, round))
			if err != nil {
				return Ref{}, false, err
			}
			if open {
				found := ref
				found.Round = round
				return found, true, nil
			}
		}
		if !fresh {
			return Ref{}, false, nil
		}
	}
}
