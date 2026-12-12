package selfupdate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/secondshift-labs/loupe/internal/updatecheck"
)

const (
	// NoAutoEnv, when set, keeps the lookup and the warnings and installs nothing in the background.
	NoAutoEnv = "LOUPE_NO_AUTO_UPDATE"
	// InFlight is how long a background update may still be at work. Within it no command starts a second one, and
	// none says that the first did not end. An update waits a minute at most for the install lock, downloads one
	// archive and sets up the plugins, so it ends well inside this.
	InFlight = 30 * time.Minute
	// logLimit is the size past which update.log is cut to nothing before a background update starts.
	logLimit = 1 << 20
)

// After is what AfterCommand needs from the command that ran.
type After struct {
	// Auto says that a newer release is installed in the background.
	Auto bool
	// Tell says that a person reads stderr. Without it AfterCommand returns no line, and leaves the word about an
	// update for a command that can say it.
	Tell bool
	// Start starts the background update. Nil means Detach.
	Start func(path string, args []string, dir, log string) error
}

// AfterCommand runs once a command has written its own output, and returns the lines for stderr. It says how a
// background update ended, and looks for a newer release when the last look is CheckInterval old. It records the
// look before it makes it, so a machine with no network waits at most once in that time, and a data root that
// cannot be created or written makes no look at all. Of the commands that end at one time, the one that takes the state lock
// looks, so one update starts. It is silent on every failure.
func AfterCommand(ctx context.Context, e Env, a After) []string {
	lines, claimed, look := e.claim(a.Tell)
	if !look {
		return lines
	}
	// mise's answer shares the lookup's deadline, so that a command waits no longer for both than for the release.
	lookCtx, cancel := context.WithTimeout(ctx, updatecheck.LookupTimeout)
	defer cancel()
	latest, err := Latest(lookCtx, e.Releases)
	if err != nil {
		return lines
	}
	// mise's answer from an earlier look goes in the same write as the new release, so that a look cut short never
	// pairs the two.
	if !e.publish(lookCtx, claimed, func(c *updatecheck.Cache) { c.Latest, c.Mise = latest, nil }) {
		return lines
	}
	if updatecheck.Available(e.Version, latest) == "" {
		return lines
	}
	e.rememberMise(lookCtx, claimed)
	if !a.Auto {
		return lines
	}
	if e.start(ctx, latest, a.Start) && a.Tell {
		lines = append(lines, fmt.Sprintf("loupe %s is out, and this is %s; it is being installed in the background", latest, e.Version))
	}
	return lines
}

// rememberMise asks mise, for a loupe that it installed, what installs the latest release, and keeps the answer in
// update-check.json for the warnings that capture and review give without the network. Where mise cannot answer, or
// loupe is not mise's, it keeps no answer, and the warnings guess.
func (e Env) rememberMise(ctx context.Context, claimed time.Time) {
	var answer *updatecheck.MiseAnswer
	_, err := Locate(e.Executable)
	var u *Unsupported
	if errors.As(err, &u) && u.Reason == "mise" && u.Tool != OldMiseTool && !Overridden(e.getenv, u.Tool) {
		home := e.getenv("HOME")
		if a, ok := AskMise(ctx, e.Run, home, e.Dir, u); ok {
			answer = &updatecheck.MiseAnswer{Path: u.Path, Dir: e.Dir, Home: home, Command: a.Command, Config: a.Config, Version: a.Version, Held: a.Held}
		}
	}
	// With no answer there is nothing to write: the claim and the release have dropped any earlier one.
	if answer != nil {
		e.publish(ctx, claimed, func(c *updatecheck.Cache) { c.Mise = answer })
	}
}

// publish changes update-check.json as cache does, only while it still holds the claim that this lookup made at
// claimed, and says whether it did. A lookup that a later claim took over, as after the clock was set back, writes
// nothing, so that its answer never passes for the later one's. It waits for the state lock no longer than ctx
// allows, so that the lookup keeps its deadline.
func (e Env) publish(ctx context.Context, claimed time.Time, f func(*updatecheck.Cache)) bool {
	wait := stateWait
	if deadline, ok := ctx.Deadline(); ok {
		wait = min(wait, time.Until(deadline))
	}
	if wait <= 0 || ctx.Err() != nil {
		return false
	}
	mine := true
	ok := e.cacheWithin(wait, func(c *updatecheck.Cache) {
		if mine = c.CheckedAt.Equal(claimed); mine {
			f(c)
		}
	})
	return ok && mine
}

// claim does what one command at a time may do: it says how a background update ended, and records the look that
// this command is about to make. look says that the look is this command's to make. The lock is taken only when
// there is something to do, which the files say without it, so a command with nothing to do writes nothing.
func (e Env) claim(tell bool) (lines []string, claimed time.Time, look bool) {
	path := updatecheck.CachePath(e.Root)
	due := func() bool {
		age := e.now().Sub(updatecheck.Read(path).CheckedAt)
		return age < 0 || age >= updatecheck.CheckInterval
	}
	over := func(st State) bool {
		if !tell || st.Background == nil {
			return false
		}
		_, ended := e.ended(*st.Background)
		return ended
	}
	if !due() && !over(readState(e.Root)) {
		return nil, time.Time{}, false
	}
	// A machine that has captured nothing yet has no data root, and still looks.
	if err := os.MkdirAll(e.Root, 0o755); err != nil {
		return nil, time.Time{}, false
	}
	release, err := lock(filepath.Join(e.Root, stateLock), 0)
	if err != nil {
		return nil, time.Time{}, false
	}
	defer release()
	// What was read without the lock may be old by now.
	if st := readState(e.Root); over(st) {
		line, _ := e.ended(*st.Background)
		st.Background = nil
		if writeState(e.Root, st) != nil {
			return nil, time.Time{}, false
		}
		if line != "" {
			lines = append(lines, line)
		}
	}
	if !due() {
		return lines, time.Time{}, false
	}
	c := updatecheck.Read(path)
	// mise's answer is dropped with the claim, so a lookup that fails leaves the warnings to the guess, and never to
	// an answer, such as a hold, from a day before.
	c.CheckedAt, c.Mise = e.now(), nil
	return lines, c.CheckedAt, updatecheck.Write(path, c) == nil
}

// cacheWithin changes update-check.json under the state lock, waiting for it no longer than wait, and says whether it
// did.
func (e Env) cacheWithin(wait time.Duration, f func(*updatecheck.Cache)) bool {
	release, err := lock(filepath.Join(e.Root, stateLock), wait)
	if err != nil {
		return false
	}
	defer release()
	path := updatecheck.CachePath(e.Root)
	c := updatecheck.Read(path)
	f(&c)
	return updatecheck.Write(path, c) == nil
}

// start records a background update to version and starts `loupe update --background`, and says whether it did. It
// starts none while an earlier one may be at work, none for a version on the skip list, none where update would
// refuse the binary's place, and none when the binary in place is no longer this one: a command that outlived an
// update runs the old binary, and the new one has nothing to install.
func (e Env) start(ctx context.Context, version string, startFn func(string, []string, string, string) error) bool {
	if startFn == nil {
		startFn = Detach
	}
	target, err := Locate(e.Executable)
	if err != nil || e.versionAt(ctx, target) != e.Version {
		return false
	}
	release, err := lock(filepath.Join(e.Root, stateLock), stateWait)
	if err != nil {
		return false
	}
	defer release()
	st := readState(e.Root)
	if b := st.Background; st.skips(version) || b != nil && b.Outcome == "" && e.now().Sub(b.StartedAt) < InFlight {
		return false
	}
	log := LogPath(e.Root)
	if info, err := os.Stat(log); err == nil && info.Size() > logLimit {
		_ = os.Truncate(log, 0)
	}
	now := e.now().UTC()
	// A line of the log's own first, so that the update's lines have a time and a reason above them.
	if f, err := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		_, _ = fmt.Fprintf(f, "%s loupe %s starts `loupe update --background` for %s\n", now.Format(time.RFC3339), e.Version, version)
		_ = f.Close()
	}
	// The record goes first: the update reads the state and writes it again, and a record made after its read would
	// be lost with that write.
	before := st.Background
	st.Background = &Background{StartedAt: now, From: e.Version, To: version}
	if writeState(e.Root, st) != nil {
		return false
	}
	// The data root is the update's working directory. The command's own can be a checkout, which loupe never touches.
	if err := startFn(target, []string{"update", "--background"}, e.Root, log); err != nil {
		st.Background = before
		_ = writeState(e.Root, st)
		return false
	}
	return true
}

// ended says how a background update came out, and whether it is over. The binary that runs is the evidence, with
// the outcome that the update recorded.
func (e Env) ended(b Background) (line string, over bool) {
	log := LogPath(e.Root)
	switch {
	case b.Outcome == Failed:
		return fmt.Sprintf("loupe could not update itself to %s: %s; read %s", b.To, b.Error, log), true
	case e.Version != b.From && e.Version != b.To:
		// A person installed another release since. Nothing is left to say.
		return "", true
	case b.Outcome == Installed && e.Version == b.To:
		return fmt.Sprintf("loupe updated itself from %s to %s", b.From, b.To), true
	case b.Outcome == PluginsFailed && e.Version == b.To:
		return fmt.Sprintf("loupe updated itself from %s to %s, but could not set up the agent plugins; run loupe update, which sets them up again, or read %s", b.From, b.To, log), true
	case b.Outcome != "":
		// The old binary, in a command that ran through the swap. The record waits for the new binary, which says it.
		return "", false
	case e.now().Sub(b.StartedAt) < InFlight:
		return "", false
	case e.Version == b.To:
		return fmt.Sprintf("loupe updated itself from %s to %s, but did not say how its plugin step ended; run loupe update, which sets up the plugins again, or read %s", b.From, b.To, log), true
	}
	return fmt.Sprintf("loupe could not update itself to %s and did not say why; run loupe update, which says why, or read %s", b.To, log), true
}

// Detach starts a command in its own session, with dir, the data root, as its working directory and as its
// LOUPE_HOME, and its output appended to log, and does not wait for it. LOUPE_HOME makes the command resolve the root
// that started it, whichever variable named that root. The end of this process or of its terminal does not end it.
func Detach(path string, args []string, dir, log string) error {
	out, err := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	// The child holds its own copy of the file once it has started.
	defer func() { _ = out.Close() }()
	c := exec.Command(path, args...)
	c.Dir = dir
	c.Env = append(os.Environ(), "LOUPE_HOME="+dir)
	c.Stdout, c.Stderr = out, out
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := c.Start(); err != nil {
		return err
	}
	return c.Process.Release()
}
