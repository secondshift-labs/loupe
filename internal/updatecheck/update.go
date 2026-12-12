// Package updatecheck tells a person running an old release that a newer one exists. The check is a convenience, so
// a failed lookup or an unreadable cache means loupe says nothing.
package updatecheck

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/secondshift-labs/loupe/internal/run"
)

const (
	// Owner and Repo name the repository whose latest release is checked.
	Owner = "secondshift-labs"
	Repo  = "loupe"
	// Command is what a warning tells a person to run. It refuses an install it cannot update, with that install's fix.
	Command = "loupe update"
	// CheckInterval is the least time between lookups.
	CheckInterval = 24 * time.Hour
	// LookupTimeout is the most a lookup may add to a command.
	LookupTimeout = 2 * time.Second
	// DisableEnv, when set, stops the check, the warning and the notice.
	DisableEnv = "LOUPE_NO_UPDATE_CHECK"
)

// Cache is what update-check.json holds: the time of the last lookup and the version it found.
type Cache struct {
	CheckedAt time.Time `json:"checkedAt"`
	Latest    string    `json:"latest"`
	// Mise is what mise answered at the last look, for a loupe that mise installed and that is out of date, or nil
	// where the look asked mise nothing or mise could not answer.
	Mise *MiseAnswer `json:"mise,omitempty"`
}

// MiseAnswer is what installs the latest release over a loupe that mise installed, as mise answered it
// (specs/062-auto-update). capture and review read it, so that their warnings need no network.
type MiseAnswer struct {
	// Path is the binary that mise answered for, Dir the working directory that it answered from, whose mise config
	// counts, and Home the HOME that it answered under, whose global config counts. An answer for another install,
	// another directory or another home, as where LOUPE_HOME keeps one data root under two, is not taken.
	Path string `json:"path"`
	Dir  string `json:"dir"`
	Home string `json:"home"`
	// Command installs the release. Held says that mise has nothing newer to install, as for a release that its
	// minimum_release_age still holds back, and capture and review then say nothing.
	Command string `json:"command,omitempty"`
	Held    bool   `json:"held,omitempty"`
	// Config is the project config that Command edits.
	Config string `json:"config,omitempty"`
	// Version is the release that Command installs.
	Version string `json:"version,omitempty"`
}

// CachePath is a file at the data root, outside the runs directory that run.Walk lists.
func CachePath(root string) string {
	return filepath.Join(root, "update-check.json")
}

// Enabled is false for a build that is not a release and for a CI job, which pins its version on purpose.
func Enabled(current string, getenv func(string) string) bool {
	if _, ok := parse(current); !ok {
		return false
	}
	return getenv("CI") == "" && getenv(DisableEnv) == ""
}

// IsRelease says that version is X.Y.Z, which only a release build carries.
func IsRelease(version string) bool {
	_, ok := parse(version)
	return ok
}

// Cached returns the latest version from the last check, or nothing.
func Cached(path string) string {
	return Read(path).Latest
}

// Read returns the cache, or an empty one when it is missing or damaged.
func Read(path string) Cache {
	var c Cache
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &c) != nil {
		return Cache{}
	}
	return c
}

// Write replaces the cache.
func Write(path string, c Cache) error {
	return run.WriteJSONAtomic(path, c)
}

// Available says that latest is newer than current, or returns nothing. It compares when read, not when cached, so an
// upgrade clears it at once.
func Available(current, latest string) string {
	have, ok := parse(current)
	if !ok {
		return ""
	}
	want, ok := parse(latest)
	if !ok {
		return ""
	}
	for i := range have {
		if want[i] != have[i] {
			if want[i] < have[i] {
				return ""
			}
			return fmt.Sprintf("loupe %s is available, you have %s", latest, current)
		}
	}
	return ""
}

// parse accepts only X.Y.Z, which is what a release stamps. A dev build and git describe output are not releases.
func parse(version string) ([3]uint64, bool) {
	var out [3]uint64
	parts := strings.Split(version, ".")
	if len(parts) != len(out) {
		return out, false
	}
	for i, part := range parts {
		n, err := strconv.ParseUint(part, 10, 32)
		if err != nil {
			return out, false
		}
		out[i] = n
	}
	return out, true
}
