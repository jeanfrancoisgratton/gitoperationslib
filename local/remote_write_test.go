package local

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func emptyRepo(t *testing.T) string {
	t.Helper()
	needGit(t)
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	return dir
}

func openT(t *testing.T, dir string) *Repo {
	t.Helper()
	r, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func readT(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

var shaRe = regexp.MustCompile(`[0-9a-f]{40}`)

func noSHA(s string) string { return shaRe.ReplaceAllString(s, "<sha>") }

// What the library writes must be what git writes.
func TestAddRemoteMatchesGit(t *testing.T) {
	a, b := emptyRepo(t), emptyRepo(t)
	const url = "ssh://git@forge.example.com:2222/team/tool.git"
	git(t, a, "remote", "add", "origin", url)
	if err := openT(t, b).AddRemote("origin", url); err != nil {
		t.Fatal(err)
	}
	if ga, gb := readT(t, filepath.Join(a, ".git", "config")), readT(t, filepath.Join(b, ".git", "config")); ga != gb {
		t.Fatalf("config differs from git's:\n--- git\n%s\n--- lib\n%s", ga, gb)
	}
	if got := git(t, b, "remote", "get-url", "origin"); got != url {
		t.Fatalf("git reads %q", got)
	}
	rs, err := openT(t, b).Remotes()
	if err != nil || len(rs) != 1 || rs[0] != (Remote{Name: "origin", URL: url}) {
		t.Fatalf("Remotes() = %v, %v", rs, err)
	}
}

func TestAddRemoteQuoting(t *testing.T) {
	for _, url := range []string{"https://h/o/r#frag", "https://h/o/r;x", `https://h/o/"r"`, `/srv/with\backslash`, "/srv/with\ttab"} {
		dir := emptyRepo(t)
		if err := openT(t, dir).AddRemote("q", url); err != nil {
			t.Fatal(err)
		}
		if got := git(t, dir, "remote", "get-url", "q"); got != url {
			t.Errorf("git reads %q, wrote %q", got, url)
		}
		if rs, _ := openT(t, dir).Remotes(); len(rs) != 1 || rs[0].URL != url {
			t.Errorf("Remotes() reads %v, wrote %q", rs, url)
		}
	}
}

func TestAddRemoteNoFinalNewline(t *testing.T) {
	dir := emptyRepo(t)
	p := filepath.Join(dir, ".git", "config")
	if err := os.WriteFile(p, []byte("[core]\n\tbare = false"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := openT(t, dir).AddRemote("o", "https://h/o/r"); err != nil {
		t.Fatal(err)
	}
	if got := git(t, dir, "remote", "get-url", "o"); got != "https://h/o/r" {
		t.Fatal(got)
	}
	if got := git(t, dir, "config", "core.bare"); got != "false" {
		t.Fatal("core.bare lost:", got)
	}
}

const layoutBefore = "# my repo\r\n" +
	"[core]\n\tbare = false\n" +
	"[alias]\n\tx = !echo a \\\n\t\tb\n" +
	"[remote \"origin\"]\n\t# primary\n\t  URL=https://old/o/r.git ; trailing\n\tfetch = +refs/heads/*:refs/remotes/origin/*\n" +
	"[remote \"other\"]\n\turl = https://other/o/r.git\n" +
	"[branch \"main\"]\n\tremote = origin\n"

func TestSetRemoteURLChangesOneLine(t *testing.T) {
	dir := emptyRepo(t)
	p := filepath.Join(dir, ".git", "config")
	os.WriteFile(p, []byte(layoutBefore), 0o644)
	if err := openT(t, dir).SetRemoteURL("origin", "git@forge:o/r.git"); err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(layoutBefore, "\t  URL=https://old/o/r.git ; trailing\n", "\t  URL = git@forge:o/r.git\n", 1)
	if got := readT(t, p); got != want {
		t.Fatalf("got:\n%q\nwant:\n%q", got, want)
	}
	// read back through the package, not git: the [alias] above would make
	// some git wrappers warn on stderr
	rs, err := openT(t, dir).Remotes()
	if err != nil || len(rs) != 2 || rs[0] != (Remote{"origin", "git@forge:o/r.git"}) || rs[1] != (Remote{"other", "https://other/o/r.git"}) {
		t.Fatalf("Remotes() = %v, %v", rs, err)
	}
}

func TestSetRemoteURLKeepsCRLF(t *testing.T) {
	dir := emptyRepo(t)
	p := filepath.Join(dir, ".git", "config")
	os.WriteFile(p, []byte("[remote \"o\"]\r\n\turl = a\r\n\tfetch = +refs/heads/*:refs/remotes/o/*\r\n"), 0o644)
	if err := openT(t, dir).SetRemoteURL("o", "b"); err != nil {
		t.Fatal(err)
	}
	if got, want := readT(t, p), "[remote \"o\"]\r\n\turl = b\r\n\tfetch = +refs/heads/*:refs/remotes/o/*\r\n"; got != want {
		t.Fatalf("%q", got)
	}
}

func TestSetRemoteURLErrors(t *testing.T) {
	dir := emptyRepo(t)
	r := openT(t, dir)
	if err := r.SetRemoteURL("nope", "u"); !errors.Is(err, ErrNoSuchRemote) {
		t.Fatalf("missing remote: %v", err)
	}
	git(t, dir, "remote", "add", "m", "https://one/a/b")
	git(t, dir, "config", "--add", "remote.m.url", "https://two/a/b")
	before := readT(t, filepath.Join(dir, ".git", "config"))
	if err := r.SetRemoteURL("m", "u"); !errors.Is(err, ErrMultipleURLs) {
		t.Fatalf("two urls: %v", err)
	}
	if readT(t, filepath.Join(dir, ".git", "config")) != before {
		t.Fatal("config changed on error")
	}
	os.WriteFile(filepath.Join(dir, ".git", "config"), []byte("[remote \"i\"] url = x\n"), 0o644)
	if err := r.SetRemoteURL("i", "u"); !errors.Is(err, ErrUnsupportedConfig) {
		t.Fatalf("url on the header line: %v", err)
	}
}

func TestSetRemoteURLWithoutURLLine(t *testing.T) {
	dir := emptyRepo(t)
	os.WriteFile(filepath.Join(dir, ".git", "config"), []byte("[remote \"f\"]\n\tfetch = +refs/heads/*:refs/remotes/f/*\n"), 0o644)
	if err := openT(t, dir).SetRemoteURL("f", "https://h/o/r"); err != nil {
		t.Fatal(err)
	}
	if got := git(t, dir, "remote", "get-url", "f"); got != "https://h/o/r" {
		t.Fatal(got)
	}
}

func TestAddRemoteErrors(t *testing.T) {
	dir := emptyRepo(t)
	r := openT(t, dir)
	if err := r.AddRemote("origin", "https://h/o/r"); err != nil {
		t.Fatal(err)
	}
	if err := r.AddRemote("origin", "https://h/o/other"); !errors.Is(err, ErrRemoteExists) {
		t.Fatalf("twice: %v", err)
	}
	for _, name := range []string{"", "a b", "a/b", "-x", ".x", "x.", "x.lock", "a..b", "a:b", "a~1", "a@{b", "a\"b", "a\\b", "a\x00b"} {
		if err := r.AddRemote(name, "u"); !errors.Is(err, ErrInvalidRemote) {
			t.Errorf("name %q: %v", name, err)
		}
	}
	for _, url := range []string{"", " u", "u ", "u\nv", "u\rv"} {
		if err := r.AddRemote("ok", url); !errors.Is(err, ErrInvalidRemote) {
			t.Errorf("url %q: %v", url, err)
		}
	}
}

// removeFixture: a remote with tracking branches, loose and packed refs, next
// to one whose name starts the same, and a branch left with nothing but its
// header once the remote is gone.
func removeFixture(t *testing.T) string {
	dir := emptyRepo(t)
	git(t, dir, "commit", "-q", "--allow-empty", "-m", "a")
	git(t, dir, "remote", "add", "o1", "https://h/o/r.git")
	git(t, dir, "remote", "add", "o10", "https://h/o/r10.git")
	git(t, dir, "update-ref", "refs/remotes/o1/main", "HEAD")
	git(t, dir, "update-ref", "refs/remotes/o10/main", "HEAD")
	git(t, dir, "branch", "solo")
	for _, b := range []string{"main", "solo"} {
		git(t, dir, "config", "branch."+b+".remote", "o1")
		git(t, dir, "config", "branch."+b+".merge", "refs/heads/main")
	}
	git(t, dir, "config", "branch.main.rebase", "true")
	git(t, dir, "branch", "other")
	git(t, dir, "config", "branch.other.remote", "o10")
	git(t, dir, "config", "branch.other.merge", "refs/heads/main")
	git(t, dir, "pack-refs", "--all")
	git(t, dir, "update-ref", "refs/remotes/o1/loose", "HEAD")
	return dir
}

func state(t *testing.T, dir string) string {
	t.Helper()
	g := filepath.Join(dir, ".git")
	var b strings.Builder
	b.WriteString(readT(t, filepath.Join(g, "config")))
	b.WriteString("--- packed-refs\n" + readT(t, filepath.Join(g, "packed-refs")))
	b.WriteString("--- refs\n" + git(t, dir, "for-each-ref", "--format=%(refname) %(objectname)"))
	b.WriteString("\n--- loose\n")
	filepath.WalkDir(filepath.Join(g, "refs", "remotes"), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(g, p)
			b.WriteString(filepath.ToSlash(rel) + "\n")
		}
		return nil
	})
	return noSHA(b.String())
}

func TestRemoveRemoteMatchesGit(t *testing.T) {
	a, b := removeFixture(t), removeFixture(t)
	git(t, a, "remote", "remove", "o1")
	if err := openT(t, b).RemoveRemote("o1"); err != nil {
		t.Fatal(err)
	}
	if sa, sb := state(t, a), state(t, b); sa != sb {
		t.Fatalf("not what git leaves:\n--- git\n%s\n--- lib\n%s", sa, sb)
	}
	// the sibling that shares a name prefix is untouched
	if got := git(t, b, "rev-parse", "--verify", "-q", "refs/remotes/o10/main"); got == "" {
		t.Fatal("o10's ref is gone")
	}
	if rs, _ := openT(t, b).Remotes(); len(rs) != 1 || rs[0].Name != "o10" {
		t.Fatalf("Remotes() = %v", rs)
	}
}

func TestRemoveRemoteErrors(t *testing.T) {
	dir := emptyRepo(t)
	r := openT(t, dir)
	if err := r.RemoveRemote("nope"); !errors.Is(err, ErrNoSuchRemote) {
		t.Fatal(err)
	}
	if err := r.RemoveRemote("../x"); !errors.Is(err, ErrInvalidRemote) {
		t.Fatal(err)
	}
}

// A lock held by git, or by another process, is respected, and left alone.
func TestWritesRespectTheLock(t *testing.T) {
	dir := emptyRepo(t)
	r := openT(t, dir)
	git(t, dir, "remote", "add", "o", "https://h/o/r")
	cfg := filepath.Join(dir, ".git", "config")
	before := readT(t, cfg)
	lock := cfg + ".lock"
	os.WriteFile(lock, nil, 0o644)
	for name, err := range map[string]error{
		"add":    r.AddRemote("n", "u"),
		"set":    r.SetRemoteURL("o", "u"),
		"remove": r.RemoveRemote("o"),
	} {
		if !errors.Is(err, ErrConfigLocked) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if readT(t, cfg) != before {
		t.Fatal("config changed under a lock")
	}
	if _, err := os.Stat(lock); err != nil {
		t.Fatal("someone else's lock was removed")
	}
	os.Remove(lock)
	if err := r.SetRemoteURL("o", "u"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(lock); err == nil {
		t.Fatal("our own lock was left behind")
	}
}

func TestPreservesFileMode(t *testing.T) {
	dir := emptyRepo(t)
	cfg := filepath.Join(dir, ".git", "config")
	os.Chmod(cfg, 0o600)
	if err := openT(t, dir).AddRemote("o", "u"); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(cfg); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode is now %v", fi.Mode().Perm())
	}
}

// Worktrees share the main working copy's config.
func TestWriteFromLinkedWorktree(t *testing.T) {
	clone, wt := fixture(t)
	if err := openT(t, wt).AddRemote("fromwt", "https://h/o/r"); err != nil {
		t.Fatal(err)
	}
	if got := git(t, clone, "remote", "get-url", "fromwt"); got != "https://h/o/r" {
		t.Fatal(got)
	}
	if err := openT(t, wt).SetRemoteURL("origin", "git@forge:o/r.git"); err != nil {
		t.Fatal(err)
	}
	if got := git(t, clone, "remote", "get-url", "origin"); got != "git@forge:o/r.git" {
		t.Fatal(got)
	}
}

// The case that started it: https at creation, ssh for day-to-day use.
func TestSwitchOriginToSSH(t *testing.T) {
	dir := emptyRepo(t)
	r := openT(t, dir)
	if err := r.AddRemote("origin", "https://forge.example.com/team/tool.git"); err != nil {
		t.Fatal(err)
	}
	if err := r.SetRemoteURL("origin", "ssh://git@forge.example.com:2222/team/tool.git"); err != nil {
		t.Fatal(err)
	}
	if got := git(t, dir, "remote", "-v"); !strings.Contains(got, "origin\tssh://git@forge.example.com:2222/team/tool.git (push)") {
		t.Fatal(got)
	}
	repo, err := r.RepoOn("https://forge.example.com")
	if err != nil || repo.Owner != "team" || repo.Name != "tool" {
		t.Fatalf("RepoOn after the switch: %v, %v", repo, err)
	}
}
