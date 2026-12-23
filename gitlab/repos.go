package gitlab

import (
	"context"
	"errors"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go"

	"github.com/jeanfrancoisgratton/gitoperationslib"
)

type repos struct{ c *Client }

// Repos implements gitoperationslib.Client. Repositories are GitLab projects,
// named by their path (not their display name) within their namespace.
func (c *Client) Repos() gitoperationslib.Repos { return repos{c} }

func (r repos) Get(ctx context.Context, owner, name string) (*gitoperationslib.Repo, error) {
	p, _, err := r.c.gl.Projects.GetProject(pid(owner, name), nil, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	return convertRepo(p), nil
}

// List returns the projects of a group (not those of its subgroups) or a user;
// with no owner, every project the authenticated user is a member of.
func (r repos) List(ctx context.Context, owner string, opts gitoperationslib.ListOptions) (gitoperationslib.Page[gitoperationslib.Repo], error) {
	var ps []*gl.Project
	var resp *gl.Response
	var err error
	switch {
	case owner == "":
		ps, resp, err = r.c.gl.Projects.ListProjects(&gl.ListProjectsOptions{ListOptions: listOpts(opts), Membership: gl.Ptr(true)}, ctxOpt(ctx))
	default:
		ps, resp, err = r.c.gl.Groups.ListGroupProjects(owner, &gl.ListGroupProjectsOptions{ListOptions: listOpts(opts)}, ctxOpt(ctx))
		if err = convertError(err); gitoperationslib.IsNotFound(err) && !strings.Contains(owner, "/") {
			ps, resp, err = r.c.gl.Projects.ListUserProjects(owner, &gl.ListProjectsOptions{ListOptions: listOpts(opts)}, ctxOpt(ctx))
		}
	}
	if err = convertError(err); err != nil {
		return gitoperationslib.Page[gitoperationslib.Repo]{}, err
	}
	out := make([]gitoperationslib.Repo, len(ps))
	for i, p := range ps {
		out[i] = *convertRepo(p)
	}
	return page(out, resp), nil
}

// Create creates a project. GitLab has no gitignore nor license templates, and
// no template repositories set from the API: those return ErrNotSupported, as
// does DefaultBranch without AutoInit (an empty project has no branch).
func (r repos) Create(ctx context.Context, opts gitoperationslib.CreateRepoOptions) (*gitoperationslib.Repo, error) {
	switch {
	case len(opts.Gitignores) > 0 || opts.License != "":
		return nil, notSupported("repos.create", "GitLab has no gitignore nor license templates")
	case opts.Template:
		return nil, notSupported("repos.create", "GitLab's template projects are set on a group, not on the project")
	case opts.DefaultBranch != "" && !opts.AutoInit:
		return nil, notSupported("repos.create", "GitLab sets a new project's default branch only when it initializes it")
	}
	co := &gl.CreateProjectOptions{
		Name:        gl.Ptr(opts.Name),
		Path:        gl.Ptr(opts.Name),
		Description: optString(opts.Description),
	}
	if opts.Visibility != "" {
		co.Visibility = gl.Ptr(gl.VisibilityValue(opts.Visibility))
	}
	if opts.AutoInit {
		co.InitializeWithReadme = gl.Ptr(true)
		co.DefaultBranch = optString(opts.DefaultBranch)
	}
	if err := setFeatures(opts.Features, &co.IssuesAccessLevel, &co.WikiAccessLevel, &co.MergeRequestsAccessLevel,
		&co.BuildsAccessLevel, &co.ReleasesAccessLevel, &co.PackagesEnabled); err != nil {
		return nil, err
	}
	if opts.Owner != "" {
		me, err := r.c.currentUser(ctx)
		if err != nil {
			return nil, err
		}
		if !strings.EqualFold(opts.Owner, me.Username) {
			ns, _, err := r.c.gl.Namespaces.GetNamespace(opts.Owner, ctxOpt(ctx))
			if err != nil {
				return nil, convertError(err)
			}
			co.NamespaceID = gl.Ptr(ns.ID)
		}
	}
	p, _, err := r.c.gl.Projects.CreateProject(co, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	return convertRepo(p), nil
}

// Edit changes a project. Name renames both its path and its display name.
// Merge methods are exclusive on GitLab: exactly one of MergeCommit,
// RebaseMerge and FastForwardOnly may be set, to true. Archiving takes one
// more request.
func (r repos) Edit(ctx context.Context, owner, name string, opts gitoperationslib.EditRepoOptions) (*gitoperationslib.Repo, error) {
	if opts.Template != nil {
		return nil, notSupported("repos.edit", "GitLab's template projects are set on a group, not on the project")
	}
	if opts.IssueTracker != (gitoperationslib.IssueTrackerSettings{}) || opts.Wiki != (gitoperationslib.WikiSettings{}) ||
		opts.Actions != (gitoperationslib.ActionsSettings{}) {
		return nil, notSupported("repos.edit", "issue tracker, wiki and Actions settings are Forgejo's and GitHub's")
	}
	eo := &gl.EditProjectOptions{Description: opts.Description, DefaultBranch: opts.DefaultBranch}
	if opts.Name != nil {
		eo.Name, eo.Path = opts.Name, opts.Name
	}
	if opts.Visibility != nil {
		eo.Visibility = gl.Ptr(gl.VisibilityValue(*opts.Visibility))
	}
	if opts.Website != nil {
		return nil, notSupported("repos.edit", "GitLab projects have no website field")
	}
	if err := setFeatures(opts.Features, &eo.IssuesAccessLevel, &eo.WikiAccessLevel, &eo.MergeRequestsAccessLevel,
		&eo.BuildsAccessLevel, &eo.ReleasesAccessLevel, &eo.PackagesEnabled); err != nil {
		return nil, err
	}
	if err := setMerge(opts.Merge, eo); err != nil {
		return nil, err
	}
	path := pid(owner, name)
	var p *gl.Project
	if *eo != (gl.EditProjectOptions{}) {
		var err error
		if p, _, err = r.c.gl.Projects.EditProject(path, eo, ctxOpt(ctx)); err != nil {
			return nil, convertError(err)
		}
		path = p.PathWithNamespace
	}
	if opts.Archived != nil {
		var err error
		if *opts.Archived {
			p, _, err = r.c.gl.Projects.ArchiveProject(path, ctxOpt(ctx))
		} else {
			p, _, err = r.c.gl.Projects.UnarchiveProject(path, ctxOpt(ctx))
		}
		if err != nil {
			return nil, convertError(err)
		}
	}
	if p == nil {
		owner, name = splitPath(path)
		return r.Get(ctx, owner, name)
	}
	return convertRepo(p), nil
}

// Delete deletes a project. Where GitLab only marks it for deletion (delayed
// deletion, the default on gitlab.com), a second request removes it for good,
// so that its name is free at once.
func (r repos) Delete(ctx context.Context, owner, name string) error {
	path := pid(owner, name)
	if _, err := r.c.gl.Projects.DeleteProject(path, nil, ctxOpt(ctx)); err != nil {
		return convertError(err)
	}
	p, _, err := r.c.gl.Projects.GetProject(path, nil, ctxOpt(ctx))
	if err = convertError(err); gitoperationslib.IsNotFound(err) {
		return nil
	} else if err != nil {
		return err
	}
	if p.MarkedForDeletionOn == nil {
		return nil
	}
	// A project marked for deletion is renamed (path-deletion_scheduled-ID): the
	// permanent removal needs that new path
	_, err = r.c.gl.Projects.DeleteProject(p.ID, &gl.DeleteProjectOptions{
		FullPath: gl.Ptr(p.PathWithNamespace), PermanentlyRemove: gl.Ptr(true)}, ctxOpt(ctx))
	return convertError(err)
}

func convertRepo(p *gl.Project) *gitoperationslib.Repo {
	owner, _ := splitPath(p.PathWithNamespace)
	if p.Namespace != nil {
		owner = p.Namespace.FullPath
	}
	enabled := func(a gl.AccessControlValue) *bool {
		if a == "" {
			return nil
		}
		return gl.Ptr(a != gl.DisabledAccessControl)
	}
	r := &gitoperationslib.Repo{
		ID:            p.ID,
		Owner:         owner,
		Name:          p.Path,
		FullName:      p.PathWithNamespace,
		Description:   p.Description,
		Visibility:    gitoperationslib.Visibility(p.Visibility),
		DefaultBranch: p.DefaultBranch,
		Fork:          p.ForkedFromProject != nil,
		Mirror:        p.Mirror,
		Archived:      p.Archived,
		Empty:         p.EmptyRepo,
		HTMLURL:       p.WebURL,
		CloneURL:      p.HTTPURLToRepo,
		SSHURL:        p.SSHURLToRepo,
		CreatedAt:     timeOf(p.CreatedAt),
		UpdatedAt:     timeOf(p.UpdatedAt),
		Features: gitoperationslib.RepoFeatures{
			Issues:       enabled(p.IssuesAccessLevel),
			Wiki:         enabled(p.WikiAccessLevel),
			PullRequests: enabled(p.MergeRequestsAccessLevel),
			Actions:      enabled(p.BuildsAccessLevel),
			Releases:     enabled(p.ReleasesAccessLevel),
		},
	}
	if p.IssuesAccessLevel != "" { // a full project, not a simple one
		r.Features.Packages = gl.Ptr(p.PackagesEnabled)
		r.Merge = gitoperationslib.MergeSettings{
			MergeCommit:     gl.Ptr(p.MergeMethod == gl.NoFastForwardMerge),
			RebaseMerge:     gl.Ptr(p.MergeMethod == gl.RebaseMerge),
			FastForwardOnly: gl.Ptr(p.MergeMethod == gl.FastForwardMerge),
			Squash:          gl.Ptr(p.SquashOption != "" && p.SquashOption != gl.SquashOptionNever),
			DeleteBranch:    gl.Ptr(p.RemoveSourceBranchAfterMerge),
		}
	}
	return r
}

// setFeatures fills a project's options from RepoFeatures.
func setFeatures(f gitoperationslib.RepoFeatures, issues, wiki, mrs, builds, releases **gl.AccessControlValue, packages **bool) error {
	if f.Projects != nil || f.Discussions != nil {
		return notSupported("repos.features", "GitLab has no projects (boards are always there) nor discussions feature")
	}
	level := func(on *bool) *gl.AccessControlValue {
		if on == nil {
			return nil
		}
		if *on {
			return gl.Ptr(gl.EnabledAccessControl)
		}
		return gl.Ptr(gl.DisabledAccessControl)
	}
	*issues, *wiki, *mrs, *builds, *releases = level(f.Issues), level(f.Wiki), level(f.PullRequests), level(f.Actions), level(f.Releases)
	*packages = f.Packages
	return nil
}

// setMerge maps MergeSettings to GitLab's single merge method and squash option.
func setMerge(m gitoperationslib.MergeSettings, eo *gl.EditProjectOptions) error {
	if m.Rebase != nil || m.DefaultMethod != nil || m.AutoMerge != nil || m.UpdateBranch != nil || m.RebaseUpdate != nil {
		return notSupported("repos.edit", "GitLab sets one merge method (merge commit, rebase then merge, or fast-forward), and squashing")
	}
	var methods []gl.MergeMethodValue
	turnedOff := false
	for _, x := range []struct {
		on     *bool
		method gl.MergeMethodValue
	}{{m.MergeCommit, gl.NoFastForwardMerge}, {m.RebaseMerge, gl.RebaseMerge}, {m.FastForwardOnly, gl.FastForwardMerge}} {
		if x.on != nil && *x.on {
			methods = append(methods, x.method)
		} else if x.on != nil {
			turnedOff = true
		}
	}
	switch {
	case len(methods) > 1:
		return errors.New("gitlab: merge methods are exclusive: set only one of MergeCommit, RebaseMerge and FastForwardOnly")
	case len(methods) == 1:
		eo.MergeMethod = gl.Ptr(methods[0])
	case turnedOff:
		return errors.New("gitlab: a project has exactly one merge method: turn the wanted one on, rather than others off")
	}
	if m.Squash != nil {
		if *m.Squash {
			eo.SquashOption = gl.Ptr(gl.SquashOptionDefaultOff)
		} else {
			eo.SquashOption = gl.Ptr(gl.SquashOptionNever)
		}
	}
	eo.RemoveSourceBranchAfterMerge = m.DeleteBranch
	return nil
}

func optString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
