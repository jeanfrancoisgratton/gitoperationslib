// Package contracttest holds behaviour checks shared by every backend's
// integration tests, so all backends are held to the same contract.
package contracttest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jeanfrancoisgratton/gitoperationslib"
)

// RepoPrefix starts the name of every repository the checks create. Cleanup
// refuses to delete anything without it.
const RepoPrefix = "gitopslib-it-"

// Env describes the backend under test.
type Env struct {
	Client gitoperationslib.Client
	Org    string // throwaway organisation the authenticated user owns
	Login  string // authenticated user
	// UserRepos enables checks that create repositories in the user's own
	// namespace (not possible with an org-scoped GitHub token).
	UserRepos bool
	// CreateBranch creates branch from the default branch of owner/repo
	// with one commit adding file. Pull request checks need it; the library
	// has no branch or contents API yet.
	CreateBranch func(ctx context.Context, owner, repo, branch, file, content string) error
	// WriteFile commits file with content to an existing branch, creating
	// or replacing it. The diff checks need it.
	WriteFile func(ctx context.Context, owner, repo, branch, file, content string) error
	// PublicProtectionRepo runs the protection checks in a public
	// repository (GitHub free plans offer rulesets only there). It contains
	// only the initial README and is deleted at the end of the test.
	PublicProtectionRepo bool
	// CheckPing, when set, is called after a successful webhook ping, e.g.
	// to verify the recorded delivery's signature against secret.
	CheckPing func(t *testing.T, ctx context.Context, owner, repo string, hookID int64, secret []byte)
	// HookURL overrides the webhook target (Bitbucket requires a URL that
	// resolves in DNS); default HookURL.
	HookURL string
	// Collaborator is a user the collaborator checks may add to a test
	// repository and remove again. On GitHub that sends them an invitation.
	// Without it, these checks are skipped.
	Collaborator string
	// CreateEnvironment creates a repository environment; the library has no
	// call for it. It is nil on a forge without environments.
	CreateEnvironment func(ctx context.Context, owner, repo, name string) error
	// Workflows describes what can run CI workflows; nil skips those checks.
	Workflows *WorkflowEnv
}

// WorkflowEnv is what the WorkflowRuns checks need to run real workflows.
type WorkflowEnv struct {
	RunsOn         string // the runs-on label
	Dir            string // the workflows' directory
	UploadArtifact string // the action to use for storing an artifact
	// Prepare enables workflows on a new repository, if it takes that.
	Prepare func(ctx context.Context, owner, repo string) error
}

// isBitbucket reports whether env tests the Bitbucket backend, whose model
// differs most (no releases, issues or tag protection; final declines).
func isBitbucket(env Env) bool { return env.Client.Backend() == gitoperationslib.BackendBitbucket }

// isGitLab reports whether env tests the GitLab backend (no gitignore or
// license templates, no website, one merge method per project, issues and
// merge requests numbered apart).
func isGitLab(env Env) bool { return env.Client.Backend() == gitoperationslib.BackendGitLab }

// unsupported checks that a backend without capability c reports
// ErrNotSupported from call, and tells the caller to stop.
func unsupported(t *testing.T, env Env, c gitoperationslib.Capability, call func() error) bool {
	t.Helper()
	if env.Client.Capabilities().Has(c) {
		return false
	}
	if err := call(); !errors.Is(err, gitoperationslib.ErrNotSupported) {
		t.Errorf("%s lacks %s but returned %v, want ErrNotSupported", env.Client.Backend(), c, err)
	} else {
		t.Logf("%s: %v", c, err)
	}
	return true
}

// Repos runs the repository checks.
func Repos(t *testing.T, env Env) {
	t.Run("OrgLifecycle", func(t *testing.T) { orgRepoLifecycle(t, env) })
	t.Run("Features", func(t *testing.T) { repoFeatures(t, env) })
	t.Run("UserRepos", func(t *testing.T) {
		if !env.UserRepos {
			t.Skip("user namespace checks disabled for this backend")
		}
		userRepos(t, env)
	})
	t.Run("ListAccessible", func(t *testing.T) { listAccessible(t, env) })
}

func testContext(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	return ctx
}

func repoName(t *testing.T) string {
	t.Helper()
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return RepoPrefix + hex.EncodeToString(b)
}

// retryConflict retries fn while it fails with HTTP 409: GitHub returns it
// while a just-created repository is still being initialised.
func retryConflict(ctx context.Context, t *testing.T, fn func() error) error {
	for delay := time.Second; ; delay *= 2 {
		err := fn()
		if gitoperationslib.StatusCode(err) != http.StatusConflict || delay > 16*time.Second {
			return err
		}
		t.Logf("conflict, retrying in %s: %v", delay, err)
		select {
		case <-ctx.Done():
			return err
		case <-time.After(delay):
		}
	}
}

// eventually polls cond for up to 15 seconds, for endpoints that are only
// eventually consistent.
func eventually(ctx context.Context, cond func() bool) bool {
	deadline := time.Now().Add(15 * time.Second)
	for {
		if cond() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(time.Second):
		}
	}
}

// cleanup deletes owner/*name at the end of the test; name is a pointer so
// renames are followed.
func cleanup(t *testing.T, c gitoperationslib.Client, owner string, name *string) {
	t.Cleanup(func() {
		if !strings.HasPrefix(*name, RepoPrefix) {
			t.Errorf("refusing to delete %s/%s: missing %q prefix", owner, *name, RepoPrefix)
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		err := retryConflict(ctx, t, func() error { return c.Repos().Delete(ctx, owner, *name) })
		if err != nil && !gitoperationslib.IsNotFound(err) {
			t.Errorf("cleanup %s/%s: %v", owner, *name, err)
		}
	})
}

// create creates a private repository and registers its cleanup.
func create(t *testing.T, ctx context.Context, env Env, opts gitoperationslib.CreateRepoOptions) (*gitoperationslib.Repo, *string) {
	t.Helper()
	name := repoName(t)
	opts.Name = name
	if opts.Visibility == "" {
		opts.Visibility = gitoperationslib.VisibilityPrivate
	}
	owner := opts.Owner
	if owner == "" {
		owner = env.Login
	}
	cleanup(t, env.Client, owner, &name)
	repo, err := env.Client.Repos().Create(ctx, opts)
	if err != nil {
		t.Fatalf("create in %q: %v", opts.Owner, err)
	}
	removeDefaultHooks(t, ctx, env, owner, name)
	return repo, &name
}

// removeDefaultHooks deletes the webhooks Forgejo copied into a new repository
// from the instance's default webhooks, so that tests running on a real server
// deliver nothing to its integrations.
func removeDefaultHooks(t *testing.T, ctx context.Context, env Env, owner, repo string) {
	t.Helper()
	if env.Client.Backend() != gitoperationslib.BackendForgejo {
		return
	}
	scope := gitoperationslib.RepoHooks(owner, repo)
	var ids []int64
	for hook, err := range gitoperationslib.All(ctx, gitoperationslib.ListOptions{}, func(ctx context.Context, o gitoperationslib.ListOptions) (gitoperationslib.Page[gitoperationslib.Webhook], error) {
		return env.Client.Webhooks().List(ctx, scope, o)
	}) {
		if err != nil {
			t.Fatalf("list the hooks of %s/%s: %v", owner, repo, err)
		}
		ids = append(ids, hook.ID)
	}
	for _, id := range ids {
		if err := env.Client.Webhooks().Delete(ctx, scope, id); err != nil {
			t.Fatalf("delete hook %d of %s/%s: %v", id, owner, repo, err)
		}
	}
}

func orgRepoLifecycle(t *testing.T, env Env) {
	ctx := testContext(t)
	repos := env.Client.Repos()

	opts := gitoperationslib.CreateRepoOptions{
		Owner: env.Org, Description: "gitoperationslib integration test",
		AutoInit: true, Gitignores: []string{"Go"}, License: "MIT",
	}
	if isBitbucket(env) || isGitLab(env) { // no gitignore or license templates
		opts.Gitignores, opts.License = nil, ""
	}
	created, name := create(t, ctx, env, opts)
	// Fatal, so cleanup runs at once if a test repo was exposed publicly.
	if created.Visibility != gitoperationslib.VisibilityPrivate {
		t.Fatalf("created with visibility %q, want private", created.Visibility)
	}
	if !strings.EqualFold(created.Owner, env.Org) || created.Name != *name {
		t.Errorf("created = %+v", created)
	}
	_, second := create(t, ctx, env, gitoperationslib.CreateRepoOptions{Owner: env.Org})

	got, err := repos.Get(ctx, env.Org, *name)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != created.ID || got.FullName != env.Org+"/"+*name || got.DefaultBranch == "" ||
		got.CloneURL == "" || got.HTMLURL == "" || got.CreatedAt.IsZero() {
		t.Errorf("got = %+v", got)
	}

	// PerPage 1 forces one request per repository.
	found := map[string]bool{}
	fetch := func(ctx context.Context, o gitoperationslib.ListOptions) (gitoperationslib.Page[gitoperationslib.Repo], error) {
		return repos.List(ctx, env.Org, o)
	}
	for repo, err := range gitoperationslib.All(ctx, gitoperationslib.ListOptions{PerPage: 1}, fetch) {
		if err != nil {
			t.Fatal(err)
		}
		found[repo.Name] = true
	}
	if !found[*name] || !found[*second] {
		t.Errorf("List did not return both test repos; found %v", found)
	}

	newName := *name + "-renamed"
	website := gitoperationslib.Ptr("https://example.com")
	if isGitLab(env) { // no website field
		website = nil
	}
	var edited *gitoperationslib.Repo
	err = retryConflict(ctx, t, func() (err error) {
		edited, err = repos.Edit(ctx, env.Org, *name, gitoperationslib.EditRepoOptions{
			Name: &newName, Description: gitoperationslib.Ptr("edited"), Website: website,
		})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	*name = newName
	if edited.Name != newName || edited.Description != "edited" || (website != nil && edited.Website != *website) {
		t.Errorf("edited = %+v", edited)
	}

	if err := retryConflict(ctx, t, func() error { return repos.Delete(ctx, env.Org, newName) }); err != nil {
		t.Fatal(err)
	}
	if _, err := repos.Get(ctx, env.Org, newName); !gitoperationslib.IsNotFound(err) {
		t.Errorf("Get after delete: err = %v, want 404", err)
	}
}

func userRepos(t *testing.T, env Env) {
	ctx := testContext(t)
	for _, owner := range []string{"", env.Login} {
		created, _ := create(t, ctx, env, gitoperationslib.CreateRepoOptions{Owner: owner})
		if !strings.EqualFold(created.Owner, env.Login) {
			t.Errorf("owner %q: created in %q, want %q", owner, created.Owner, env.Login)
		}
	}
}

// listAccessible checks that an empty-owner List includes repositories of
// organisations the user belongs to.
func listAccessible(t *testing.T, env Env) {
	ctx := testContext(t)
	_, name := create(t, ctx, env, gitoperationslib.CreateRepoOptions{Owner: env.Org})
	fetch := func(ctx context.Context, o gitoperationslib.ListOptions) (gitoperationslib.Page[gitoperationslib.Repo], error) {
		return env.Client.Repos().List(ctx, "", o)
	}
	for repo, err := range gitoperationslib.All(ctx, gitoperationslib.ListOptions{PerPage: 50}, fetch) {
		if err != nil {
			t.Fatal(err)
		}
		if repo.Owner == env.Org && repo.Name == *name {
			return
		}
	}
	t.Errorf("List(\"\") did not include %s/%s", env.Org, *name)
}

// repoFeatures turns Actions and issues off at creation, then on again. Bitbucket
// has none of these.
func repoFeatures(t *testing.T, env Env) {
	ctx := testContext(t)
	repos := env.Client.Repos()
	off := gitoperationslib.RepoFeatures{Actions: gitoperationslib.Ptr(false), Issues: gitoperationslib.Ptr(false)}
	if isBitbucket(env) {
		if _, err := repos.Create(ctx, gitoperationslib.CreateRepoOptions{Owner: env.Org, Name: repoName(t), Features: off}); !errors.Is(err, gitoperationslib.ErrNotSupported) {
			t.Errorf("Create with features: err = %v, want ErrNotSupported", err)
		}
		_, name := create(t, ctx, env, gitoperationslib.CreateRepoOptions{Owner: env.Org})
		if _, err := repos.Edit(ctx, env.Org, *name, gitoperationslib.EditRepoOptions{Merge: gitoperationslib.MergeSettings{Squash: gitoperationslib.Ptr(true)}}); !errors.Is(err, gitoperationslib.ErrNotSupported) {
			t.Errorf("Edit with merge settings: err = %v, want ErrNotSupported", err)
		}
		return
	}
	created, name := create(t, ctx, env, gitoperationslib.CreateRepoOptions{Owner: env.Org, AutoInit: true, Features: off})
	is := func(p *bool, want bool) bool { return p != nil && *p == want }
	if !is(created.Features.Actions, false) || !is(created.Features.Issues, false) || !is(created.Features.PullRequests, true) {
		t.Errorf("created = %+v", created.Features)
	}
	got, err := repos.Get(ctx, env.Org, *name)
	if err != nil {
		t.Fatal(err)
	}
	if !is(got.Features.Actions, false) || !is(got.Features.Issues, false) {
		t.Errorf("Get = %+v", got.Features)
	}
	on := gitoperationslib.RepoFeatures{Actions: gitoperationslib.Ptr(true), Issues: gitoperationslib.Ptr(true), PullRequests: gitoperationslib.Ptr(false)}
	edited, err := repos.Edit(ctx, env.Org, *name, gitoperationslib.EditRepoOptions{Features: on})
	if err != nil {
		t.Fatal(err)
	}
	if !is(edited.Features.Actions, true) || !is(edited.Features.Issues, true) || !is(edited.Features.PullRequests, false) {
		t.Errorf("edited = %+v", edited.Features)
	}
	// Editing something else leaves them as they are.
	again, err := repos.Edit(ctx, env.Org, *name, gitoperationslib.EditRepoOptions{Description: gitoperationslib.Ptr("features")})
	if err != nil {
		t.Fatal(err)
	}
	if !is(again.Features.Issues, true) || !is(again.Features.PullRequests, false) {
		t.Errorf("after another edit = %+v", again.Features)
	}
	// Merge settings both forges have; Forgejo ignores them while pull requests are
	// off, so the library refuses that.
	merge := gitoperationslib.MergeSettings{MergeCommit: gitoperationslib.Ptr(false), Squash: gitoperationslib.Ptr(true), DeleteBranch: gitoperationslib.Ptr(true)}
	if isGitLab(env) { // one merge method, turned on rather than the others off
		merge = gitoperationslib.MergeSettings{FastForwardOnly: gitoperationslib.Ptr(true), Squash: gitoperationslib.Ptr(true), DeleteBranch: gitoperationslib.Ptr(true)}
	}
	if env.Client.Backend() == gitoperationslib.BackendForgejo {
		if _, err := repos.Edit(ctx, env.Org, *name, gitoperationslib.EditRepoOptions{Merge: merge}); err == nil {
			t.Error("merge settings with pull requests off accepted")
		}
	}
	merged, err := repos.Edit(ctx, env.Org, *name, gitoperationslib.EditRepoOptions{Merge: merge, Features: gitoperationslib.RepoFeatures{PullRequests: gitoperationslib.Ptr(true)}})
	if err != nil {
		t.Fatal(err)
	}
	if m := merged.Merge; isGitLab(env) {
		if !is(m.MergeCommit, false) || !is(m.FastForwardOnly, true) || !is(m.Squash, true) || !is(m.DeleteBranch, true) {
			t.Errorf("merge = %+v", m)
		}
	} else if !is(m.MergeCommit, false) || !is(m.Squash, true) || !is(m.DeleteBranch, true) || !is(m.Rebase, true) {
		t.Errorf("merge = %+v", m)
	}
	if got, err := repos.Get(ctx, env.Org, *name); err != nil || !is(got.Merge.Squash, true) || !is(got.Merge.DeleteBranch, true) {
		t.Errorf("Get merge = %+v, %v", got.Merge, err)
	}

	// A feature the forge does not have is refused before any change.
	other := gitoperationslib.RepoFeatures{Discussions: gitoperationslib.Ptr(true)}
	if env.Client.Backend() == gitoperationslib.BackendGitHub {
		other = gitoperationslib.RepoFeatures{Packages: gitoperationslib.Ptr(true)}
	}
	for label, opts := range map[string]gitoperationslib.EditRepoOptions{
		"merge":    {Merge: gitoperationslib.MergeSettings{FastForwardOnly: gitoperationslib.Ptr(true)}},
		"settings": {IssueTracker: gitoperationslib.IssueTrackerSettings{TimeTracking: gitoperationslib.Ptr(false)}},
	} {
		if isGitLab(env) && label == "merge" {
			opts = gitoperationslib.EditRepoOptions{Merge: gitoperationslib.MergeSettings{Rebase: gitoperationslib.Ptr(true)}}
		}
		if env.Client.Backend() == gitoperationslib.BackendForgejo {
			if label == "merge" {
				opts = gitoperationslib.EditRepoOptions{Merge: gitoperationslib.MergeSettings{AutoMerge: gitoperationslib.Ptr(true)}}
			} else {
				opts = gitoperationslib.EditRepoOptions{Actions: gitoperationslib.ActionsSettings{ApprovePullRequests: gitoperationslib.Ptr(true)}}
			}
		}
		opts.Description = gitoperationslib.Ptr("refused")
		if _, err := repos.Edit(ctx, env.Org, *name, opts); !errors.Is(err, gitoperationslib.ErrNotSupported) {
			t.Errorf("%s the forge lacks: err = %v, want ErrNotSupported", label, err)
		}
	}
	if _, err := repos.Edit(ctx, env.Org, *name, gitoperationslib.EditRepoOptions{Features: other, Description: gitoperationslib.Ptr("refused")}); !errors.Is(err, gitoperationslib.ErrNotSupported) {
		t.Errorf("a feature the forge lacks: err = %v, want ErrNotSupported", err)
	}
	if after, err := repos.Get(ctx, env.Org, *name); err != nil || after.Description != "features" {
		t.Errorf("a refused edit changed the repository: %+v, %v", after, err)
	}
}
