package local

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Errors of AddRemote, SetRemoteURL and RemoveRemote, matched with errors.Is.
var (
	ErrRemoteExists  = errors.New("the remote already exists")
	ErrNoSuchRemote  = errors.New("no such remote")
	ErrInvalidRemote = errors.New("invalid remote name or URL")
	// ErrMultipleURLs: SetRemoteURL will not choose between several "url"
	// lines, and git does not either.
	ErrMultipleURLs = errors.New("the remote has several urls")
)

// internal outcomes of cfgFile.setKey, turned into the errors above by the caller
var (
	errNoSection = errors.New("no such section")
	errManyLines = errors.New("several lines")
)

// AddRemote adds a remote to the working copy's config, as
// "git remote add name url" does: a [remote "name"] section with its url and
// the default fetch refspec (+refs/heads/*:refs/remotes/name/*). Nothing is
// fetched, and no server is contacted.
//
// name must be a plain name: no slash, space or character git refuses in a ref
// name. ErrRemoteExists is returned when the config already has a section for
// that name.
//
// Like the rest of the package, it works on the clone's .git directory, and
// for a linked worktree on the main one's config, which the worktrees share.
// It takes git's own lock (config.lock): it fails with ErrConfigLocked rather
// than wait for, or race with, a running git command.
func (r *Repo) AddRemote(name, url string) error {
	if err := checkRemote(name, url); err != nil {
		return err
	}
	return r.editConfig(func(f *cfgFile) error {
		if f.hasSection("remote." + name) {
			return fmt.Errorf("%w: %s", ErrRemoteExists, name)
		}
		f.appendSection("remote", name, [][2]string{
			{"url", url},
			{"fetch", "+refs/heads/*:refs/remotes/" + name + "/*"},
		})
		return nil
	})
}

// SetRemoteURL changes the url of a remote, as "git remote set-url name url"
// does. Everything else in the config, comments and layout included, is left
// as it was. A remote with no url line gets one.
//
// It returns ErrNoSuchRemote for a remote the config does not have, and
// ErrMultipleURLs for one with several urls, which are not this function's to
// choose between. ErrConfigLocked is as for AddRemote.
func (r *Repo) SetRemoteURL(name, url string) error {
	if err := checkRemote(name, url); err != nil {
		return err
	}
	return r.editConfig(func(f *cfgFile) error {
		if !f.hasSection("remote." + name) {
			return fmt.Errorf("%w: %s", ErrNoSuchRemote, name)
		}
		err := f.setKey("remote."+name, "url", url)
		switch {
		case errors.Is(err, errManyLines):
			return fmt.Errorf("%w: %s", ErrMultipleURLs, name)
		case errors.Is(err, errNoSection):
			return fmt.Errorf("%w: %s", ErrNoSuchRemote, name)
		}
		return err
	})
}

// RemoveRemote removes a remote, as "git remote remove name" does:
//
//   - its [remote "name"] section;
//   - the remote and merge settings of the branches that tracked it, which
//     stop having an upstream;
//   - its remote-tracking branches (refs/remotes/name/...), loose and packed,
//     and their reflogs.
//
// Nothing on the server is touched. It returns ErrNoSuchRemote for a remote
// the config does not have, and ErrConfigLocked as AddRemote does. The config
// is changed first: if removing the refs then fails, the remote is gone and
// the error says which ref files are left, to be removed by hand.
func (r *Repo) RemoveRemote(name string) error {
	if err := checkRemoteName(name); err != nil {
		return err
	}
	err := r.editConfig(func(f *cfgFile) error {
		sec := "remote." + name
		if !f.hasSection(sec) {
			return fmt.Errorf("%w: %s", ErrNoSuchRemote, name)
		}
		for _, b := range f.trackingBranches(name) {
			if err := f.dropKeys("branch."+b, "remote", "merge"); err != nil {
				return err
			}
		}
		f.dropSection(sec)
		return nil
	})
	if err != nil {
		return err
	}
	if err := r.removeRemoteRefs(name); err != nil {
		return fmt.Errorf("remote %q is removed from the config, but its remote-tracking refs are not: %w", name, err)
	}
	return nil
}

func (r *Repo) editConfig(fn func(*cfgFile) error) error {
	return writeLocked(filepath.Join(r.commonDir, "config"), func(old []byte) ([]byte, error) {
		f := parseCfgFile(old)
		if err := fn(f); err != nil {
			return nil, err
		}
		return f.bytes(), nil
	})
}

// removeRemoteRefs deletes refs/remotes/<name>/ and its reflogs, and the packed
// refs under it.
func (r *Repo) removeRemoteRefs(name string) error {
	// the name was checked: no slash, so no other remote's refs live below it
	for _, dir := range []string{
		filepath.Join(r.commonDir, "refs", "remotes", name),
		filepath.Join(r.commonDir, "logs", "refs", "remotes", name),
	} {
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
	}
	prefix := "refs/remotes/" + name + "/"
	return writeLocked(filepath.Join(r.commonDir, "packed-refs"), func(old []byte) ([]byte, error) {
		if old == nil {
			return nil, errUnchanged
		}
		var out bytes.Buffer
		changed, skipPeeled := false, false
		s := bufio.NewScanner(bytes.NewReader(old))
		s.Buffer(nil, 1<<20)
		for s.Scan() {
			line := s.Text()
			switch {
			case strings.HasPrefix(line, "^"): // the peeled value of the ref just above
				if skipPeeled {
					continue
				}
			case strings.HasPrefix(line, "#"):
				skipPeeled = false
			default:
				_, ref, _ := strings.Cut(line, " ")
				skipPeeled = strings.HasPrefix(ref, prefix)
				if skipPeeled {
					changed = true
					continue
				}
			}
			out.WriteString(line)
			out.WriteByte('\n')
		}
		if err := s.Err(); err != nil {
			return nil, err
		}
		if !changed {
			return nil, errUnchanged
		}
		return out.Bytes(), nil
	})
}

// checkRemote validates what the writing functions take.
func checkRemote(name, url string) error {
	if err := checkRemoteName(name); err != nil {
		return err
	}
	switch {
	case url == "":
		return fmt.Errorf("%w: empty url", ErrInvalidRemote)
	case url != strings.TrimSpace(url):
		return fmt.Errorf("%w: url %q has leading or trailing space", ErrInvalidRemote, url)
	case strings.ContainsAny(url, "\n\r\x00"):
		return fmt.Errorf("%w: url has a line break or NUL", ErrInvalidRemote)
	}
	return nil
}

// checkRemoteName is stricter than git: a name goes into a section header and
// a refs/remotes/ path, and one with a slash would make the refs of one remote
// the sub-directory of another's.
func checkRemoteName(name string) error {
	bad := func(why string) error { return fmt.Errorf("%w: name %q %s", ErrInvalidRemote, name, why) }
	switch {
	case name == "":
		return fmt.Errorf("%w: empty name", ErrInvalidRemote)
	case strings.HasPrefix(name, "-") || strings.HasPrefix(name, "."):
		return bad("starts with - or .")
	case strings.HasSuffix(name, ".") || strings.HasSuffix(name, ".lock"):
		return bad("ends with . or .lock")
	case strings.Contains(name, "..") || strings.Contains(name, "@{"):
		return bad("contains .. or @{")
	}
	for _, c := range name {
		if c <= ' ' || c == 0x7f || strings.ContainsRune("/\\\"~^:?*[", c) {
			return bad(fmt.Sprintf("contains %q", c))
		}
	}
	return nil
}
