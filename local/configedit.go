package local

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

// Errors of the functions that write the clone's config and refs, matched with
// errors.Is.
var (
	// ErrConfigLocked: another process, git included, holds the lock file of
	// the config (or of packed-refs). Nothing was written; retry later. A lock
	// left behind by a crashed process must be removed by hand.
	ErrConfigLocked = errors.New("the repository's config is locked by another process")
	// ErrUnsupportedConfig: the part of the config to change is written in a
	// layout this package will not edit blindly. Nothing was written.
	ErrUnsupportedConfig = errors.New("config layout not supported for editing")
)

// errUnchanged is returned by a transform that has nothing to write.
var errUnchanged = errors.New("unchanged")

// writeLocked replaces the file at path with what transform makes of its
// content, the way git does: it takes path+".lock" (created exclusively, so git
// and this package keep each other out), reads the file under that lock, writes
// the lock file, then renames it over the original. A reader never sees a
// half-written file, and a failure leaves the original untouched.
//
// transform gets nil for a missing file. Returning errUnchanged ends the call
// without writing anything.
func writeLocked(path string, transform func(old []byte) ([]byte, error)) (err error) {
	lock := path + ".lock"
	mode := fs.FileMode(0o644)
	if fi, serr := os.Stat(path); serr == nil {
		mode = fi.Mode().Perm()
	}
	f, err := os.OpenFile(lock, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("%w: %s exists", ErrConfigLocked, lock)
		}
		return err
	}
	done := false
	defer func() {
		if !done {
			f.Close()
			os.Remove(lock)
		}
	}()

	old, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	data, err := transform(old)
	if errors.Is(err, errUnchanged) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(lock, path); err != nil {
		return err
	}
	done = true
	return nil
}

// cfgFile is a git config file kept line by line, so that an edit changes
// only the lines it means to: comments, blank lines, ordering, indentation,
// line endings and every section it does not touch come out as they went in.
// (config, which reads, drops all of that.)
type cfgFile struct {
	lines []cfgLine
}

// cfgLine is one logical line: a physical line with the continuation lines
// that follow it (a trailing backslash).
type cfgLine struct {
	text string // verbatim, newline(s) included
	hdr  bool   // a section header
	sec  string // the section the line is in, as sectionName spells it; "" before the first
	key  string // lowercased key of a "key = value" line, or of the one beside a header
	val  string // that key's value, unquoted (first physical line only)
}

func parseCfgFile(data []byte) *cfgFile {
	f := &cfgFile{}
	sec := ""
	for _, text := range logicalLines(string(data)) {
		l := cfgLine{text: text, sec: sec}
		first, _, _ := strings.Cut(text, "\n")
		line := strings.TrimSpace(first)
		switch {
		case strings.HasPrefix(line, "["):
			if end := strings.LastIndex(line, "]"); end >= 0 {
				sec = sectionName(line[1:end])
				l.hdr, l.sec = true, sec
				// "[remote "o"] url = x" is valid config
				if rest := strings.TrimSpace(line[end+1:]); rest != "" && rest[0] != '#' && rest[0] != ';' {
					l.key, l.val = splitKV(rest)
				}
			}
		case line == "" || line[0] == '#' || line[0] == ';':
		default:
			l.key, l.val = splitKV(line)
		}
		f.lines = append(f.lines, l)
	}
	return f
}

func splitKV(line string) (key, val string) {
	k, v, found := strings.Cut(line, "=")
	if !found {
		v = "true"
	}
	return strings.ToLower(strings.TrimSpace(k)), configValue(v)
}

// logicalLines splits s into lines, newlines kept, joining a line that ends
// with an odd number of backslashes to the next one.
func logicalLines(s string) []string {
	var out []string
	var cur strings.Builder
	for len(s) > 0 {
		i := strings.IndexByte(s, '\n')
		phys := s
		if i >= 0 {
			phys = s[:i+1]
		}
		s = s[len(phys):]
		cur.WriteString(phys)
		if i >= 0 && oddBackslashes(strings.TrimSuffix(strings.TrimSuffix(phys, "\n"), "\r")) {
			continue
		}
		out = append(out, cur.String())
		cur.Reset()
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

func oddBackslashes(s string) bool {
	n := len(s) - len(strings.TrimRight(s, `\`))
	return n%2 == 1
}

func (f *cfgFile) bytes() []byte {
	var b strings.Builder
	for _, l := range f.lines {
		b.WriteString(l.text)
	}
	return []byte(b.String())
}

// hasSection tells if a header for sec ("remote.origin") is in the file.
func (f *cfgFile) hasSection(sec string) bool {
	for _, l := range f.lines {
		if l.hdr && l.sec == sec {
			return true
		}
	}
	return false
}

// dropSection removes every section named sec, header and body.
func (f *cfgFile) dropSection(sec string) {
	kept := f.lines[:0:0]
	for _, l := range f.lines {
		if l.sec != sec {
			kept = append(kept, l)
		}
	}
	f.lines = kept
}

// keyLines returns the indexes of the lines setting key in sec, a key written
// beside a header included.
func (f *cfgFile) keyLines(sec, key string) []int {
	var out []int
	for i, l := range f.lines {
		if l.sec == sec && l.key == key {
			out = append(out, i)
		}
	}
	return out
}

// dropKeys removes the lines setting keys in sec. A section left with nothing
// in it but its header is removed too, as git does.
func (f *cfgFile) dropKeys(sec string, keys ...string) error {
	isKey := func(l cfgLine) bool {
		for _, k := range keys {
			if l.key == k {
				return true
			}
		}
		return false
	}
	for _, l := range f.lines {
		if l.sec == sec && l.hdr && isKey(l) {
			return fmt.Errorf("%w: [%s] has %s on its header line", ErrUnsupportedConfig, sec, l.key)
		}
	}
	kept := f.lines[:0:0]
	content := false
	for _, l := range f.lines {
		if l.sec == sec && !l.hdr {
			if isKey(l) {
				continue
			}
			if strings.TrimSpace(l.text) != "" {
				content = true
			}
		}
		kept = append(kept, l)
	}
	f.lines = kept
	if !content {
		f.dropSection(sec)
	}
	return nil
}

// trackingBranches names the branches whose remote is remote.
func (f *cfgFile) trackingBranches(remote string) []string {
	var out []string
	seen := map[string]bool{}
	for _, l := range f.lines {
		if name, ok := strings.CutPrefix(l.sec, "branch."); ok && l.key == "remote" && l.val == remote && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

// appendSection adds a section at the end of the file.
func (f *cfgFile) appendSection(subsystem, name string, kv [][2]string) {
	if n := len(f.lines); n > 0 && !strings.HasSuffix(f.lines[n-1].text, "\n") {
		f.lines[n-1].text += "\n"
	}
	sec := subsystem + "." + name
	f.lines = append(f.lines, cfgLine{text: fmt.Sprintf("[%s \"%s\"]\n", subsystem, name), hdr: true, sec: sec})
	for _, p := range kv {
		f.lines = append(f.lines, cfgLine{text: "\t" + p[0] + " = " + quoteValue(p[1]) + "\n", sec: sec, key: strings.ToLower(p[0]), val: p[1]})
	}
}

// setKey replaces the value of the only line setting key in sec, keeping its
// indentation, spelling of the key and line ending; with none, it adds one
// under the first header of sec. It refuses several lines, and a key written
// beside the header.
func (f *cfgFile) setKey(sec, key, val string) error {
	idx := f.keyLines(sec, key)
	switch {
	case len(idx) > 1:
		return fmt.Errorf("%w: %s.%s is set %d times", errManyLines, sec, key, len(idx))
	case len(idx) == 1:
		l := f.lines[idx[0]]
		if l.hdr {
			return fmt.Errorf("%w: %s.%s is written on its header line", ErrUnsupportedConfig, sec, key)
		}
		first, _, _ := strings.Cut(l.text, "\n")
		eol := "\n"
		if strings.HasSuffix(first, "\r") {
			eol = "\r\n"
		}
		indent := first[:len(first)-len(strings.TrimLeft(first, " \t"))]
		spelled, _, _ := strings.Cut(strings.TrimSpace(first), "=")
		f.lines[idx[0]].text = indent + strings.TrimSpace(spelled) + " = " + quoteValue(val) + eol
		f.lines[idx[0]].val = val
		return nil
	}
	for i, l := range f.lines {
		if l.hdr && l.sec == sec {
			nl := cfgLine{text: "\t" + key + " = " + quoteValue(val) + "\n", sec: sec, key: key, val: val}
			f.lines = append(f.lines[:i+1], append([]cfgLine{nl}, f.lines[i+1:]...)...)
			return nil
		}
	}
	return fmt.Errorf("%w: [%s]", errNoSection, sec)
}

// quoteValue writes a value so that readConfig, and git, read it back as is.
func quoteValue(v string) string {
	if v == strings.TrimSpace(v) && !strings.ContainsAny(v, "#;\"\\\n\t") {
		return v
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\t", `\t`).Replace(v) + `"`
}
