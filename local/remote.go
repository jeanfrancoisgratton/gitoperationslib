package local

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
)

// Remote is a remote of the working copy.
type Remote struct {
	Name string `json:"name"`
	URL  string `json:"url"` // the first url line; git fetches from it
}

// Remotes lists the remotes, sorted by name.
func (r *Repo) Remotes() ([]Remote, error) {
	cfg, err := r.config()
	if err != nil {
		return nil, err
	}
	var out []Remote
	for key, vals := range cfg {
		if name, ok := strings.CutPrefix(key, "remote."); ok {
			if name, ok = strings.CutSuffix(name, ".url"); ok && len(vals) > 0 {
				out = append(out, Remote{Name: name, URL: vals[0]})
			}
		}
	}
	slices.SortFunc(out, func(a, b Remote) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// ParseRemoteURL splits a remote's URL: https://forge/owner/repo(.git),
// ssh://git@forge:2222/owner/repo, git@forge:owner/repo.git... ok is false for
// what points to no server (a local path, file://). The owner is the segment
// before the repository's, whatever comes before it (a forge served under a
// path): ParseRemoteURLNested keeps every segment, for GitLab's groups.
func ParseRemoteURL(remote string) (host, owner, repo string, ok bool) {
	host, parts, ok := splitRemoteURL(remote)
	if !ok {
		return "", "", "", false
	}
	n := len(parts)
	return host, parts[n-2], parts[n-1], true
}

// ParseRemoteURLNested is ParseRemoteURL with an owner of any depth: every
// segment before the repository's. https://gitlab.com/acme/platform/backend.git
// is owned by acme/platform (a GitLab group and its subgroup).
func ParseRemoteURLNested(remote string) (host, owner, repo string, ok bool) {
	host, parts, ok := splitRemoteURL(remote)
	if !ok || slices.Contains(parts, "") {
		return "", "", "", false
	}
	n := len(parts)
	return host, strings.Join(parts[:n-1], "/"), parts[n-1], true
}

// splitRemoteURL returns a remote's host and the segments of its path, without
// .git; there are at least two, and the last two are not empty.
func splitRemoteURL(remote string) (host string, parts []string, ok bool) {
	var path string
	if strings.Contains(remote, "://") {
		u, err := url.Parse(remote)
		if err != nil || u.Hostname() == "" {
			return "", nil, false
		}
		host, path = u.Hostname(), u.Path
	} else {
		// scp-like syntax: git itself takes a colon after the first slash as part of a local path
		h, p, found := strings.Cut(remote, ":")
		if !found || strings.Contains(h, "/") {
			return "", nil, false
		}
		if i := strings.LastIndex(h, "@"); i >= 0 {
			h = h[i+1:]
		}
		host, path = h, p
	}
	parts = strings.Split(strings.TrimSuffix(strings.Trim(path, "/"), ".git"), "/")
	n := len(parts)
	if n < 2 || parts[n-2] == "" || parts[n-1] == "" {
		return "", nil, false
	}
	return host, parts, true
}

// SameHost compares a forge's hosts: the SSH and API hosts are often separate
// from the web one (ssh.bitbucket.org, api.github.com).
func SameHost(a, b string) bool {
	norm := func(h string) string {
		h = strings.ToLower(h)
		for _, prefix := range []string{"altssh.", "ssh.", "api.", "www."} {
			if trimmed, ok := strings.CutPrefix(h, prefix); ok {
				return trimmed
			}
		}
		return h
	}
	return norm(a) == norm(b)
}

// RemoteRepo is the repository on a server that a remote points to.
type RemoteRepo struct {
	Owner  string `json:"owner"`
	Name   string `json:"name"`
	Remote string `json:"remote"` // the remote it was read from
}

// Errors of RepoOn, matched with errors.Is.
var (
	ErrNoRemote        = errors.New("the working copy has no remote")
	ErrNoRemoteOnHost  = errors.New("no remote of the working copy is on this server")
	ErrAmbiguousRemote = errors.New("the working copy's remotes on this server point to different repositories")
)

// RepoOnOption tunes RepoOn.
type RepoOnOption func(*repoOnConfig)

type repoOnConfig struct {
	nested bool
}

// NestedOwners makes RepoOn read owners of any depth, as GitLab's groups and
// subgroups are (acme/platform/backend is owned by acme/platform). The path of
// serverURL, for an instance served under one (https://host/gitlab), is first
// dropped from the HTTP remotes' paths that start with it. Without it, the owner is
// the one segment before the repository's.
func NestedOwners() RepoOnOption { return func(c *repoOnConfig) { c.nested = true } }

// RepoOn finds the repository this working copy is a clone of on the server at
// serverURL. Only the remotes on that server count: another forge's repository
// of the same name is not the one asked about. Among several, origin wins;
// failing that, they must all point to the same repository.
func (r *Repo) RepoOn(serverURL string, opts ...RepoOnOption) (*RemoteRepo, error) {
	var cfg repoOnConfig
	for _, opt := range opts {
		opt(&cfg)
	}
	remotes, err := r.Remotes()
	if err != nil {
		return nil, err
	}
	if len(remotes) == 0 {
		return nil, ErrNoRemote
	}
	if !strings.Contains(serverURL, "://") {
		serverURL = "https://" + serverURL
	}
	server, err := url.Parse(serverURL)
	if err != nil {
		return nil, err
	}
	var found []RemoteRepo
	var seen []string
	for _, rm := range remotes {
		host, owner, name, ok := ParseRemoteURL(rm.URL)
		if cfg.nested {
			host, owner, name, ok = parseUnder(rm.URL, server.Path)
		}
		if !ok {
			continue
		}
		seen = append(seen, rm.Name+" is on "+host)
		if SameHost(host, server.Hostname()) {
			if rm.Name == "origin" {
				return &RemoteRepo{Owner: owner, Name: name, Remote: rm.Name}, nil
			}
			found = append(found, RemoteRepo{Owner: owner, Name: name, Remote: rm.Name})
		}
	}
	if len(found) == 0 {
		return nil, fmt.Errorf("%w: %s (%s)", ErrNoRemoteOnHost, server.Hostname(), strings.Join(seen, ", "))
	}
	for _, f := range found[1:] {
		if !strings.EqualFold(f.Owner, found[0].Owner) || !strings.EqualFold(f.Name, found[0].Name) {
			names := make([]string, len(found))
			for i, f := range found {
				names[i] = f.Remote + ": " + f.Owner + "/" + f.Name
			}
			return nil, fmt.Errorf("%w: %s (%s), and none is called origin", ErrAmbiguousRemote,
				server.Hostname(), strings.Join(names, ", "))
		}
	}
	return &found[0], nil
}

// parseUnder is ParseRemoteURLNested, less the leading segments of an HTTP
// remote's path that are the server's own path (prefix). SSH remotes never
// carry it: there, a first segment of the same name is a group.
func parseUnder(remote, prefix string) (host, owner, repo string, ok bool) {
	host, owner, repo, ok = ParseRemoteURLNested(remote)
	lower := strings.ToLower(remote)
	isHTTP := strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://")
	if prefix = strings.Trim(prefix, "/"); ok && isHTTP && prefix != "" {
		if rest, cut := strings.CutPrefix(owner+"/", prefix+"/"); cut && rest != "" {
			owner = strings.TrimSuffix(rest, "/")
		}
	}
	return host, owner, repo, ok
}

// MatchesRepo tells if one of the remotes points to owner/repo, whatever the
// host and protocol. An empty owner matches any owner. The owner may have
// several segments (a GitLab group and subgroup: acme/platform); it matches
// the end of the remote's path, so acme/platform/backend also matches platform
// and backend.
func (r *Repo) MatchesRepo(owner, repo string) (bool, error) {
	remotes, err := r.Remotes()
	if err != nil {
		return false, err
	}
	for _, rm := range remotes {
		if _, o, n, ok := ParseRemoteURLNested(rm.URL); ok && OwnerMatches(o, owner) && strings.EqualFold(n, repo) {
			return true, nil
		}
	}
	return false, nil
}

// OwnerMatches tells if owner, of one or several segments, ends the owner path
// read from a remote (ParseRemoteURLNested), case aside. An empty owner
// matches any path.
func OwnerMatches(path, owner string) bool {
	path, owner = strings.ToLower(strings.Trim(path, "/")), strings.ToLower(strings.Trim(owner, "/"))
	return owner == "" || path == owner || strings.HasSuffix(path, "/"+owner)
}
