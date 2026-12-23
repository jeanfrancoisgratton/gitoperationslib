package gitlab

import (
	"context"

	gl "gitlab.com/gitlab-org/api/client-go"

	"github.com/jeanfrancoisgratton/gitoperationslib"
)

// Collaborators are a project's members. Permissions map to GitLab's roles:
// read is Reporter, write Developer and admin Maintainer; Guest and Planner
// read as read, Owner as admin. Triage and maintain return ErrNotSupported.
// Members are added at once: GitLab sends no invitation to existing users.
type collaborators struct{ c *Client }

// Collaborators implements gitoperationslib.Client.
func (c *Client) Collaborators() gitoperationslib.Collaborators { return collaborators{c} }

// List lists the project's direct members, not those it inherits from its
// groups.
func (r collaborators) List(ctx context.Context, owner, repo string, opts gitoperationslib.ListOptions) (gitoperationslib.Page[gitoperationslib.Collaborator], error) {
	ms, resp, err := r.c.gl.ProjectMembers.ListProjectMembers(pid(owner, repo), &gl.ListProjectMembersOptions{ListOptions: listOpts(opts)}, ctxOpt(ctx))
	if err != nil {
		return gitoperationslib.Page[gitoperationslib.Collaborator]{}, convertError(err)
	}
	out := make([]gitoperationslib.Collaborator, len(ms))
	for i, m := range ms {
		out[i] = gitoperationslib.Collaborator{Login: m.Username, Permission: permissionOf(m.AccessLevel)}
	}
	return page(out, resp), nil
}

// Get also finds those with access through a group.
func (r collaborators) Get(ctx context.Context, owner, repo, user string) (*gitoperationslib.Collaborator, error) {
	id, err := r.c.userID(ctx, user)
	if err != nil {
		return nil, err
	}
	m, _, err := r.c.gl.ProjectMembers.GetInheritedProjectMember(pid(owner, repo), id, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	return &gitoperationslib.Collaborator{Login: m.Username, Permission: permissionOf(m.AccessLevel)}, nil
}

func (r collaborators) Add(ctx context.Context, owner, repo, user string, permission gitoperationslib.CollaboratorPermission) (bool, error) {
	level, err := accessLevel(permission)
	if err != nil {
		return false, err
	}
	id, err := r.c.userID(ctx, user)
	if err != nil {
		return false, err
	}
	_, _, err = r.c.gl.ProjectMembers.GetProjectMember(pid(owner, repo), id, ctxOpt(ctx))
	switch err = convertError(err); {
	case err == nil:
		_, _, err = r.c.gl.ProjectMembers.EditProjectMember(pid(owner, repo), id, &gl.EditProjectMemberOptions{AccessLevel: gl.Ptr(level)}, ctxOpt(ctx))
	case gitoperationslib.IsNotFound(err):
		_, _, err = r.c.gl.ProjectMembers.AddProjectMember(pid(owner, repo), &gl.AddProjectMemberOptions{UserID: id, AccessLevel: gl.Ptr(level)}, ctxOpt(ctx))
	default:
		return false, err
	}
	return false, convertError(err)
}

func (r collaborators) Remove(ctx context.Context, owner, repo, user string) error {
	id, err := r.c.userID(ctx, user)
	if err != nil {
		return err
	}
	_, err = r.c.gl.ProjectMembers.DeleteProjectMember(pid(owner, repo), id, ctxOpt(ctx))
	if err = convertError(err); gitoperationslib.IsNotFound(err) {
		return nil
	}
	return err
}

func (r collaborators) ListInvitations(context.Context, string, string, gitoperationslib.ListOptions) (gitoperationslib.Page[gitoperationslib.CollaboratorInvitation], error) {
	return gitoperationslib.Page[gitoperationslib.CollaboratorInvitation]{}, notSupported("collaborators.list_invitations", "GitLab adds existing users at once")
}

func accessLevel(p gitoperationslib.CollaboratorPermission) (gl.AccessLevelValue, error) {
	switch p {
	case gitoperationslib.CollaboratorRead:
		return gl.ReporterPermissions, nil
	case gitoperationslib.CollaboratorWrite:
		return gl.DeveloperPermissions, nil
	case gitoperationslib.CollaboratorAdmin:
		return gl.MaintainerPermissions, nil
	}
	return 0, notSupported("collaborators.add", "GitLab's roles map to read, write and admin only")
}

func permissionOf(l gl.AccessLevelValue) gitoperationslib.CollaboratorPermission {
	switch {
	case l >= gl.MaintainerPermissions:
		return gitoperationslib.CollaboratorAdmin
	case l >= gl.DeveloperPermissions:
		return gitoperationslib.CollaboratorWrite
	case l > gl.NoPermissions:
		return gitoperationslib.CollaboratorRead
	}
	return ""
}
