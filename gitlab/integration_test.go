//go:build integration

// Integration tests against gitlab.com or a self-managed GitLab. They run only
// with -tags integration and these environment variables set:
//
//	GITOPSLIB_GITLAB_TOKEN  personal access token, scope api
//	GITOPSLIB_GITLAB_ORG    throwaway group (nested paths work); default: the
//	                        user's own namespace, where the group checks
//	                        (group labels, group variables) are skipped
//	GITOPSLIB_GITLAB_URL    optional, a self-managed instance's web address
//
// GITOPSLIB_GITLAB_COLLABORATOR, optional, is a user the collaborator checks
// may add to a test project and remove again.
//
// Only projects named with contracttest.RepoPrefix are created or deleted.
package gitlab

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go"

	"github.com/jeanfrancoisgratton/gitoperationslib"
	"github.com/jeanfrancoisgratton/gitoperationslib/internal/contracttest"
)

func integrationEnv(t *testing.T) contracttest.Env {
	t.Helper()
	token := os.Getenv("GITOPSLIB_GITLAB_TOKEN")
	if token == "" {
		t.Skip("GITOPSLIB_GITLAB_TOKEN must be set")
	}
	var opts []Option
	if u := os.Getenv("GITOPSLIB_GITLAB_URL"); u != "" {
		opts = append(opts, WithBaseURL(u))
	}
	c, err := New(token, opts...)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	me, err := c.currentUser(ctx)
	if err != nil {
		t.Fatal(err)
	}
	org := os.Getenv("GITOPSLIB_GITLAB_ORG")
	if org == "" {
		org = me.Username
	}
	t.Logf("GitLab %s, user %s, owner %s", c.BaseURL(), me.Username, org)
	return contracttest.Env{
		Client: c, Org: org, Login: me.Username, UserRepos: true,
		CreateBranch: c.createBranch, WriteFile: c.writeFile, CreateEnvironment: c.createEnvironment,
		Collaborator: os.Getenv("GITOPSLIB_GITLAB_COLLABORATOR"),
		HookURL:      "https://example.com/gitopslib-hook", // GitLab refuses hosts that do not resolve
	}
}

func TestIntegrationRepos(t *testing.T)           { contracttest.Repos(t, integrationEnv(t)) }
func TestIntegrationBranchesAndTags(t *testing.T) { contracttest.BranchesAndTags(t, integrationEnv(t)) }
func TestIntegrationProtections(t *testing.T)     { contracttest.Protections(t, integrationEnv(t)) }
func TestIntegrationPullRequests(t *testing.T)    { contracttest.PullRequests(t, integrationEnv(t)) }
func TestIntegrationDiffs(t *testing.T)           { contracttest.Diffs(t, integrationEnv(t)) }
func TestIntegrationIssues(t *testing.T)          { contracttest.Issues(t, integrationEnv(t)) }
func TestIntegrationReleases(t *testing.T)        { contracttest.Releases(t, integrationEnv(t)) }
func TestIntegrationWebhooks(t *testing.T)        { contracttest.Webhooks(t, integrationEnv(t)) }
func TestIntegrationCollaborators(t *testing.T)   { contracttest.Collaborators(t, integrationEnv(t)) }
func TestIntegrationCI(t *testing.T)              { contracttest.CI(t, integrationEnv(t)) }
func TestIntegrationCommits(t *testing.T)         { contracttest.Commits(t, integrationEnv(t)) }
func TestIntegrationCommitStatuses(t *testing.T)  { contracttest.CommitStatuses(t, integrationEnv(t)) }
func TestIntegrationBranchInfo(t *testing.T)      { contracttest.BranchInfo(t, integrationEnv(t)) }

func (c *Client) createEnvironment(ctx context.Context, owner, repo, name string) error {
	_, _, err := c.gl.Environments.CreateEnvironment(pid(owner, repo), &gl.CreateEnvironmentOptions{Name: gl.Ptr(name)}, ctxOpt(ctx))
	return convertError(err)
}

// createBranch creates branch from the default branch, with one commit adding
// file.
func (c *Client) createBranch(ctx context.Context, owner, repo, branch, file, content string) error {
	p, _, err := c.gl.Projects.GetProject(pid(owner, repo), nil, ctxOpt(ctx))
	if err != nil {
		return convertError(err)
	}
	_, _, err = c.gl.Commits.CreateCommit(pid(owner, repo), &gl.CreateCommitOptions{
		Branch: gl.Ptr(branch), StartBranch: gl.Ptr(p.DefaultBranch), CommitMessage: gl.Ptr("Add " + file),
		Actions: []*gl.CommitActionOptions{{Action: gl.Ptr(gl.FileCreate), FilePath: gl.Ptr(file), Content: gl.Ptr(content)}},
	}, ctxOpt(ctx))
	return convertError(err)
}

// writeFile commits file to branch, creating or replacing it.
func (c *Client) writeFile(ctx context.Context, owner, repo, branch, file, content string) error {
	action := gl.FileCreate
	if _, _, err := c.gl.RepositoryFiles.GetFileMetaData(pid(owner, repo), file, &gl.GetFileMetaDataOptions{Ref: gl.Ptr(branch)}, ctxOpt(ctx)); err == nil {
		action = gl.FileUpdate
	}
	_, _, err := c.gl.Commits.CreateCommit(pid(owner, repo), &gl.CreateCommitOptions{
		Branch: gl.Ptr(branch), CommitMessage: gl.Ptr("Write " + file),
		Actions: []*gl.CommitActionOptions{{Action: gl.Ptr(action), FilePath: gl.Ptr(file), Content: gl.Ptr(content)}},
	}, ctxOpt(ctx))
	return convertError(err)
}

// Deleting a release removes the files UploadAsset stored for it, as its assets
// go with it on the other forges.
func TestIntegrationReleaseDeleteRemovesUploads(t *testing.T) {
	env := integrationEnv(t)
	c := env.Client.(*Client)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	name := contracttest.RepoPrefix + "release-uploads"
	t.Cleanup(func() { _ = c.Repos().Delete(context.Background(), env.Org, name) })
	if _, err := c.Repos().Create(ctx, gitoperationslib.CreateRepoOptions{Owner: env.Org, Name: name, AutoInit: true, Visibility: gitoperationslib.VisibilityPrivate}); err != nil {
		t.Fatal(err)
	}
	rel, err := c.Releases().Create(ctx, env.Org, name, gitoperationslib.CreateReleaseOptions{TagName: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Releases().UploadAsset(ctx, env.Org, name, rel.ID, "a.txt", strings.NewReader("hello"), 5, ""); err != nil {
		t.Fatal(err)
	}
	if files, err := c.packageFiles(ctx, env.Org, name, "v1"); err != nil || files["a.txt"] == nil {
		t.Fatalf("after the upload: %v, %v", files, err)
	}
	if err := c.Releases().Delete(ctx, env.Org, name, rel.ID); err != nil {
		t.Fatal(err)
	}
	if files, err := c.packageFiles(ctx, env.Org, name, "v1"); err != nil || len(files) != 0 {
		t.Errorf("after deleting the release: %v, %v", files, err)
	}
}

// A group's labels: managed by ID, inherited by its projects, refused when the
// name is taken; a user has none. Needs GITOPSLIB_GITLAB_ORG to be a group.
// Group webhooks need a paid tier: their outcome is only logged.
func TestIntegrationGroupLabelsAndHooks(t *testing.T) {
	env := integrationEnv(t)
	if env.Org == env.Login {
		t.Skip("GITOPSLIB_GITLAB_ORG is not a group")
	}
	c := env.Client.(*Client)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	gls := c.Orgs().Labels()
	name := contracttest.RepoPrefix + "label"
	l, err := gls.Create(ctx, env.Org, gitoperationslib.Label{Name: name, Color: "AA3300", Description: "group label"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gls.Delete(context.Background(), env.Org, l.ID) })
	if l.Color != "aa3300" || l.Description != "group label" {
		t.Errorf("created = %+v", l)
	}
	if _, err := gls.Create(ctx, env.Org, gitoperationslib.Label{Name: name, Color: "000000"}); !errors.Is(err, gitoperationslib.ErrNameTaken) {
		t.Errorf("duplicate: err = %v, want ErrNameTaken", err)
	}
	renamed, err := gls.Edit(ctx, env.Org, l.ID, gitoperationslib.EditLabelOptions{Name: gitoperationslib.Ptr(name + "-2")})
	if err != nil || renamed.Name != name+"-2" {
		t.Errorf("renamed = %+v, %v", renamed, err)
	}
	page, err := gls.List(ctx, env.Org, gitoperationslib.ListOptions{})
	if err != nil || !slices.ContainsFunc(page.Items, func(x gitoperationslib.Label) bool { return x.ID == l.ID }) {
		t.Errorf("List = %+v, %v", page.Items, err)
	}
	if mine, err := gls.List(ctx, env.Login, gitoperationslib.ListOptions{}); err != nil || len(mine.Items) != 0 {
		t.Errorf("a user's labels = %+v, %v", mine.Items, err)
	}

	// A project of the group sees the label, and can put it on an issue
	repo := contracttest.RepoPrefix + "group-labels"
	t.Cleanup(func() { _ = c.Repos().Delete(context.Background(), env.Org, repo) })
	if _, err := c.Repos().Create(ctx, gitoperationslib.CreateRepoOptions{Owner: env.Org, Name: repo, Visibility: gitoperationslib.VisibilityPrivate}); err != nil {
		t.Fatal(err)
	}
	is, err := c.Issues().Create(ctx, env.Org, repo, gitoperationslib.CreateIssueOptions{Title: "labelled", Labels: []string{name + "-2"}})
	if err != nil || !slices.Equal(is.Labels, []string{name + "-2"}) {
		t.Errorf("issue with a group label = %+v, %v", is, err)
	}

	hook, err := c.Webhooks().Create(ctx, gitoperationslib.OrgHooks(env.Org), gitoperationslib.CreateWebhookOptions{
		URL: "https://example.com/gitopslib-hook", Events: []gitoperationslib.HookEvent{gitoperationslib.HookEventPush, "subgroup_events"}})
	if err != nil {
		t.Logf("group webhook refused (paid tier?): %v", err)
		return
	}
	t.Logf("group webhook created: %+v", hook.Events)
	if err := c.Webhooks().Delete(ctx, gitoperationslib.OrgHooks(env.Org), hook.ID); err != nil {
		t.Error(err)
	}
}
