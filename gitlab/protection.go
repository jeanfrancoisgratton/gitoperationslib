package gitlab

import (
	"context"
	"slices"

	gl "gitlab.com/gitlab-org/api/client-go"

	"github.com/jeanfrancoisgratton/gitoperationslib"
)

// GitLab's protected branches say who may push and who may merge, by role or,
// on the paid tiers, by user. The library's allowlists map to them this way:
//
//   - nil: Developers and Maintainers (anyone with write access);
//   - empty: Maintainers only, or nobody at all with ApplyToAdmins (the
//     project's maintainers stand for the repository's administrators);
//   - users: those users (paid tiers), plus Maintainers unless ApplyToAdmins.
//
// Teams are refused: GitLab has none. Approvals, status checks, signed
// commits and the like are project settings or approval rules (paid) on
// GitLab, not part of the protection, and are refused too. A protected branch
// cannot be deleted by a push, so AllowDeletion cannot be set.
type branchProtections struct{ c *Client }

// BranchProtections implements gitoperationslib.Client.
func (c *Client) BranchProtections() gitoperationslib.BranchProtections { return branchProtections{c} }

func (r branchProtections) List(ctx context.Context, owner, repo string) ([]gitoperationslib.BranchProtection, error) {
	pbs, err := all(func(o gl.ListOptions) ([]*gl.ProtectedBranch, *gl.Response, error) {
		return r.c.gl.ProtectedBranches.ListProtectedBranches(pid(owner, repo), &gl.ListProtectedBranchesOptions{ListOptions: o}, ctxOpt(ctx))
	})
	if err != nil {
		return nil, err
	}
	out := make([]gitoperationslib.BranchProtection, 0, len(pbs))
	for _, pb := range pbs {
		rule, err := r.c.convertBranchProtection(ctx, pb)
		if err != nil {
			return nil, err
		}
		out = append(out, *rule)
	}
	return out, nil
}

func (r branchProtections) Get(ctx context.Context, owner, repo, pattern string) (*gitoperationslib.BranchProtection, error) {
	pb, _, err := r.c.gl.ProtectedBranches.GetProtectedBranch(pid(owner, repo), pattern, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	return r.c.convertBranchProtection(ctx, pb)
}

func (r branchProtections) Create(ctx context.Context, owner, repo string, rule gitoperationslib.BranchProtection) (*gitoperationslib.BranchProtection, error) {
	if err := checkBranchRule(rule); err != nil {
		return nil, err
	}
	push, err := r.c.branchPermissions(ctx, rule.PushAllowlist, rule.ApplyToAdmins)
	if err != nil {
		return nil, err
	}
	merge, err := r.c.branchPermissions(ctx, rule.MergeAllowlist, rule.ApplyToAdmins)
	if err != nil {
		return nil, err
	}
	pb, _, err := r.c.gl.ProtectedBranches.ProtectRepositoryBranches(pid(owner, repo), &gl.ProtectRepositoryBranchesOptions{
		Name: gl.Ptr(rule.Pattern), AllowForcePush: gl.Ptr(rule.AllowForcePush), AllowedToPush: &push, AllowedToMerge: &merge,
	}, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	return r.c.convertBranchProtection(ctx, pb)
}

// Edit replaces the rule in one request. A different rule.Pattern moves it,
// which GitLab cannot do: the new rule is created, then the old one deleted.
func (r branchProtections) Edit(ctx context.Context, owner, repo, pattern string, rule gitoperationslib.BranchProtection) (*gitoperationslib.BranchProtection, error) {
	if rule.Pattern == "" {
		rule.Pattern = pattern
	}
	if err := checkBranchRule(rule); err != nil {
		return nil, err
	}
	cur, _, err := r.c.gl.ProtectedBranches.GetProtectedBranch(pid(owner, repo), pattern, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	push, err := r.c.branchPermissions(ctx, rule.PushAllowlist, rule.ApplyToAdmins)
	if err != nil {
		return nil, err
	}
	merge, err := r.c.branchPermissions(ctx, rule.MergeAllowlist, rule.ApplyToAdmins)
	if err != nil {
		return nil, err
	}
	if rule.Pattern != pattern {
		// GitLab cannot change a rule's pattern: the new rule is created first,
		// so that nothing changes if that fails
		created, err := r.Create(ctx, owner, repo, rule)
		if err != nil {
			return nil, err
		}
		return created, r.Delete(ctx, owner, repo, pattern)
	}
	uo := &gl.UpdateProtectedBranchOptions{
		AllowForcePush: gl.Ptr(rule.AllowForcePush),
		AllowedToPush:  gl.Ptr(permissionChanges(cur.PushAccessLevels, push)),
		AllowedToMerge: gl.Ptr(permissionChanges(cur.MergeAccessLevels, merge)),
	}
	pb, _, err := r.c.gl.ProtectedBranches.UpdateProtectedBranch(pid(owner, repo), pattern, uo, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	return r.c.convertBranchProtection(ctx, pb)
}

func (r branchProtections) Delete(ctx context.Context, owner, repo, pattern string) error {
	_, err := r.c.gl.ProtectedBranches.UnprotectRepositoryBranches(pid(owner, repo), pattern, ctxOpt(ctx))
	return convertError(err)
}

func checkBranchRule(rule gitoperationslib.BranchProtection) error {
	const op = "branch_protections.set"
	switch {
	case rule.Pattern == "":
		return &gitoperationslib.APIError{Backend: b, StatusCode: 422, Message: "the pattern is required"}
	case rule.AllowDeletion:
		return notSupported(op, "a protected branch cannot be deleted by a push on GitLab")
	case rule.RequiredApprovals > 0 || rule.DismissStaleApprovals || rule.ApprovalsAllowlist != nil ||
		rule.BlockOnRejectedReviews || rule.BlockOnOfficialReviewRequests:
		return notSupported(op, "approvals are approval rules on GitLab (paid tiers), not part of a protected branch")
	case len(rule.RequiredStatusChecks) > 0 || rule.RequireUpToDate || rule.RequireSignedCommits ||
		rule.RequireLinearHistory || rule.RequireConversationResolution:
		return notSupported(op, "status checks, signed commits, linear history and resolved threads are project settings on GitLab")
	case rule.ProtectedFilePatterns != "" || rule.UnprotectedFilePatterns != "":
		return notSupported(op, "GitLab protects files through CODEOWNERS, not branch rules")
	}
	for _, a := range []*gitoperationslib.Allowlist{rule.PushAllowlist, rule.MergeAllowlist} {
		if a != nil && len(a.Teams) > 0 {
			return notSupported(op, noTeams)
		}
	}
	return nil
}

// branchPermissions turns an allowlist into GitLab's permissions (see
// branchProtections).
func (c *Client) branchPermissions(ctx context.Context, a *gitoperationslib.Allowlist, applyToAdmins bool) ([]*gl.BranchPermissionOptions, error) {
	level := func(l gl.AccessLevelValue) *gl.BranchPermissionOptions {
		return &gl.BranchPermissionOptions{AccessLevel: gl.Ptr(l)}
	}
	switch {
	case a == nil:
		return []*gl.BranchPermissionOptions{level(gl.DeveloperPermissions)}, nil
	case len(a.Users) == 0 && applyToAdmins:
		return []*gl.BranchPermissionOptions{level(gl.NoPermissions)}, nil
	}
	var out []*gl.BranchPermissionOptions
	if !applyToAdmins {
		out = append(out, level(gl.MaintainerPermissions))
	}
	ids, err := c.userIDs(ctx, a.Users)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		out = append(out, &gl.BranchPermissionOptions{UserID: gl.Ptr(id)})
	}
	return out, nil
}

// permissionChanges turns the current permissions into the wanted ones: those
// in both stay untouched (GitLab refuses to drop and add the same one at
// once), the others are dropped or added.
func permissionChanges(cur []*gl.BranchAccessDescription, want []*gl.BranchPermissionOptions) []*gl.BranchPermissionOptions {
	same := func(d *gl.BranchAccessDescription, w *gl.BranchPermissionOptions) bool {
		if w.UserID != nil {
			return d.UserID == *w.UserID
		}
		return d.UserID == 0 && d.GroupID == 0 && d.DeployKeyID == 0 && w.AccessLevel != nil && d.AccessLevel == *w.AccessLevel
	}
	out := []*gl.BranchPermissionOptions{}
	for _, d := range cur {
		if !slices.ContainsFunc(want, func(w *gl.BranchPermissionOptions) bool { return same(d, w) }) {
			out = append(out, &gl.BranchPermissionOptions{ID: gl.Ptr(d.ID), Destroy: gl.Ptr(true)})
		}
	}
	for _, w := range want {
		if !slices.ContainsFunc(cur, func(d *gl.BranchAccessDescription) bool { return same(d, w) }) {
			out = append(out, w)
		}
	}
	return out
}

func (c *Client) convertBranchProtection(ctx context.Context, pb *gl.ProtectedBranch) (*gitoperationslib.BranchProtection, error) {
	push, pushAdmins, err := c.allowlist(ctx, pb.PushAccessLevels)
	if err != nil {
		return nil, err
	}
	merge, mergeAdmins, err := c.allowlist(ctx, pb.MergeAccessLevels)
	if err != nil {
		return nil, err
	}
	applyToAdmins := (push != nil && !pushAdmins) || (push == nil && merge != nil && !mergeAdmins)
	return &gitoperationslib.BranchProtection{
		ID:             pb.ID,
		Pattern:        pb.Name,
		PushAllowlist:  push,
		MergeAllowlist: merge,
		ApplyToAdmins:  applyToAdmins,
		AllowForcePush: pb.AllowForcePush,
	}, nil
}

// allowlist reads GitLab's permissions back: nil when Developers may, and
// whether Maintainers may.
func (c *Client) allowlist(ctx context.Context, levels []*gl.BranchAccessDescription) (*gitoperationslib.Allowlist, bool, error) {
	a := &gitoperationslib.Allowlist{Users: []string{}, Teams: []string{}}
	maintainers := false
	for _, l := range levels {
		switch {
		case l.UserID != 0:
			u, _, err := c.gl.Users.GetUser(l.UserID, gl.GetUsersOptions{}, ctxOpt(ctx))
			if err != nil {
				return nil, false, convertError(err)
			}
			a.Users = append(a.Users, u.Username)
		case l.GroupID != 0:
			// a group's members: no equivalent in the library, left out
		case l.AccessLevel == gl.DeveloperPermissions:
			return nil, true, nil
		case l.AccessLevel >= gl.MaintainerPermissions:
			maintainers = true
		}
	}
	return a, maintainers, nil
}

// GitLab's protected tags say who may create the tags matching a pattern. The
// allowlist's users need a paid tier; an empty one lets nobody, which is
// GitLab's "No one". A rule allowing a role (Developers, Maintainers) reads as
// an empty allowlist: the library has no field for roles. Teams are refused.
// GitLab cannot change a protected tag: Edit deletes it and creates it again,
// which is not atomic.
type tagProtections struct{ c *Client }

// TagProtections implements gitoperationslib.Client.
func (c *Client) TagProtections() gitoperationslib.TagProtections { return tagProtections{c} }

func (r tagProtections) List(ctx context.Context, owner, repo string) ([]gitoperationslib.TagProtection, error) {
	pts, err := all(func(o gl.ListOptions) ([]*gl.ProtectedTag, *gl.Response, error) {
		return r.c.gl.ProtectedTags.ListProtectedTags(pid(owner, repo), &gl.ListProtectedTagsOptions{ListOptions: o}, ctxOpt(ctx))
	})
	if err != nil {
		return nil, err
	}
	out := make([]gitoperationslib.TagProtection, 0, len(pts))
	for _, pt := range pts {
		rule, err := r.c.convertTagProtection(ctx, pt)
		if err != nil {
			return nil, err
		}
		out = append(out, *rule)
	}
	return out, nil
}

func (r tagProtections) Get(ctx context.Context, owner, repo, pattern string) (*gitoperationslib.TagProtection, error) {
	pt, _, err := r.c.gl.ProtectedTags.GetProtectedTag(pid(owner, repo), pattern, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	return r.c.convertTagProtection(ctx, pt)
}

func (r tagProtections) Create(ctx context.Context, owner, repo string, rule gitoperationslib.TagProtection) (*gitoperationslib.TagProtection, error) {
	if len(rule.Allowlist.Teams) > 0 {
		return nil, notSupported("tag_protections.create", noTeams)
	}
	to := &gl.ProtectRepositoryTagsOptions{Name: gl.Ptr(rule.Pattern)}
	if len(rule.Allowlist.Users) == 0 {
		to.CreateAccessLevel = gl.Ptr(gl.NoPermissions)
	} else {
		ids, err := r.c.userIDs(ctx, rule.Allowlist.Users)
		if err != nil {
			return nil, err
		}
		perms := make([]*gl.TagsPermissionOptions, len(ids))
		for i, id := range ids {
			perms[i] = &gl.TagsPermissionOptions{UserID: gl.Ptr(id)}
		}
		to.AllowedToCreate = &perms
	}
	pt, _, err := r.c.gl.ProtectedTags.ProtectRepositoryTags(pid(owner, repo), to, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	return r.c.convertTagProtection(ctx, pt)
}

func (r tagProtections) Edit(ctx context.Context, owner, repo, pattern string, rule gitoperationslib.TagProtection) (*gitoperationslib.TagProtection, error) {
	if len(rule.Allowlist.Teams) > 0 {
		return nil, notSupported("tag_protections.edit", noTeams)
	}
	if _, err := r.Get(ctx, owner, repo, pattern); err != nil {
		return nil, err
	}
	if rule.Pattern == "" {
		rule.Pattern = pattern
	}
	if err := r.Delete(ctx, owner, repo, pattern); err != nil {
		return nil, err
	}
	return r.Create(ctx, owner, repo, rule)
}

func (r tagProtections) Delete(ctx context.Context, owner, repo, pattern string) error {
	_, err := r.c.gl.ProtectedTags.UnprotectRepositoryTags(pid(owner, repo), pattern, ctxOpt(ctx))
	return convertError(err)
}

func (c *Client) convertTagProtection(ctx context.Context, pt *gl.ProtectedTag) (*gitoperationslib.TagProtection, error) {
	out := &gitoperationslib.TagProtection{Pattern: pt.Name, Allowlist: gitoperationslib.Allowlist{Users: []string{}, Teams: []string{}}}
	for _, l := range pt.CreateAccessLevels {
		if l.UserID != 0 {
			u, _, err := c.gl.Users.GetUser(l.UserID, gl.GetUsersOptions{}, ctxOpt(ctx))
			if err != nil {
				return nil, convertError(err)
			}
			out.Allowlist.Users = append(out.Allowlist.Users, u.Username)
		}
	}
	return out, nil
}
