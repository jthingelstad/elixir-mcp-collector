// Package envfile loads the collector's .env (two secrets, KEY=value
// lines) into the environment, and keeps it private on POSIX hosts.
//
// Issue #6: a group- or world-readable .env hands both secrets to every
// account on the box. The collector repairs rather than refuses - a
// released binary updates itself, and a refusal would stop a collector
// that ran fine the hour before. It tightens the file to owner-only and
// says so; when it cannot (the file belongs to another account), it
// warns and carries on, and `collector doctor` shows the same finding.
package envfile

import (
	"bufio"
	"fmt"
	"os"
	"regexp"
	"runtime"
	"strings"
)

// Result says what Load found, for the startup log and for doctor.
type Result struct {
	Path  string
	Found bool
	// POSIX only: the mode the file had when opened, and whether it was
	// readable by group or others at that moment.
	Mode  os.FileMode
	Loose bool
	// Repaired: Load tightened it (Mode is still the old mode).
	// RepairErr: it tried and could not.
	Repaired  bool
	RepairErr error
	// Err: the file could not be read to its end (a line over the
	// scanner's 64 KB, an I/O error). The lines before it were loaded.
	Err error
}

// One assignment, already trimmed: an optional shell `export`, the name,
// the value.
var line = regexp.MustCompile(`^(?:export[ \t]+)?([A-Z0-9_]+)=(.*)$`)

// parse reads one line of the file as NAME=value. It forgives what
// editors and habit add around the two secrets, none of which can be
// part of one: a UTF-8 byte order mark on the first line (Windows
// editors), spaces around the line or the value, a leading `export`, and
// one pair of matching quotes around the value. A line that loaded
// before loads the same; a comment or anything else is not ours.
func parse(text string, first bool) (name, value string, ok bool) {
	if first {
		text = strings.TrimPrefix(text, "\xef\xbb\xbf")
	}
	m := line.FindStringSubmatch(strings.TrimSpace(text))
	if m == nil {
		return "", "", false
	}
	value = strings.TrimSpace(m[2])
	if n := len(value); n >= 2 && (value[0] == '"' || value[0] == '\'') && value[n-1] == value[0] {
		value = value[1 : n-1]
	}
	return m[1], value, true
}

// Load reads path into the environment without overriding a variable
// that is already set. With repair, a loose file is tightened to its
// owner's bits only (0644 -> 0600, 0640 -> 0600, 0400 stays). The
// chmod goes through the open descriptor, so what is tightened is the
// file that was read, not whatever the path names a moment later.
// Doctor loads without repair: it reports, it does not change the box.
func Load(path string, repair bool) Result {
	r := Result{Path: path}
	f, err := os.Open(path)
	if err != nil {
		return r // env vars only
	}
	defer f.Close()
	r.Found = true
	if runtime.GOOS != "windows" {
		if st, err := f.Stat(); err == nil {
			r.Mode = st.Mode().Perm()
			r.Loose = r.Mode&0o077 != 0
			if r.Loose && repair {
				if err := f.Chmod(r.Mode &^ 0o077); err != nil {
					r.RepairErr = err
				} else {
					r.Repaired = true
				}
			}
		}
	}
	sc := bufio.NewScanner(f)
	for first := true; sc.Scan(); first = false {
		if name, value, ok := parse(sc.Text(), first); ok && os.Getenv(name) == "" {
			os.Setenv(name, value)
		}
	}
	r.Err = sc.Err()
	return r
}

// ReadWarning is the log line for a file that could not be read to its
// end, or "" when it was. It names the path and the error, never a value.
func (r Result) ReadWarning() string {
	if r.Err == nil {
		return ""
	}
	return fmt.Sprintf("%s could not be read to the end, so any variable after that point is missing: %v", r.Path, r.Err)
}

// Warning is the log line for a loose file, or "" when there is none.
// It names the path and the modes, never a value.
func (r Result) Warning() string {
	switch {
	case !r.Loose:
		return ""
	case r.Repaired:
		return fmt.Sprintf("%s was mode %o (readable by other accounts); tightened to %o - it holds two secrets",
			r.Path, r.Mode, r.Mode&^0o077)
	case r.RepairErr != nil:
		return fmt.Sprintf("%s is mode %o (readable by other accounts) and could not be tightened: %v - run: chmod 600 %s",
			r.Path, r.Mode, r.RepairErr, r.Path)
	default:
		return fmt.Sprintf("%s is mode %o (readable by other accounts) - run: chmod 600 %s", r.Path, r.Mode, r.Path)
	}
}
