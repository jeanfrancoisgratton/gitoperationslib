package gitoperationslib

// Backend identifies which forge implementation a Client talks to.
type Backend string

const (
	BackendForgejo Backend = "forgejo"
	BackendGitHub  Backend = "github"
	// BackendBitbucket is Bitbucket Cloud (REST API 2.0).
	BackendBitbucket Backend = "bitbucket"
	// BackendGitLab is gitlab.com or a self-managed GitLab (REST API v4).
	BackendGitLab Backend = "gitlab"
)

// Visibility is the visibility of a repository.
// The zero value means "use the backend default" in option structs.
type Visibility string

const (
	VisibilityPublic  Visibility = "public"
	VisibilityPrivate Visibility = "private"
	// VisibilityInternal is visible to all members of a GitHub enterprise.
	// Forgejo and Bitbucket repositories only have a private flag, so those
	// backends return ErrNotSupported for it.
	VisibilityInternal Visibility = "internal"
)

// Valid reports whether v is one of the named visibilities.
func (v Visibility) Valid() bool {
	switch v {
	case VisibilityPublic, VisibilityPrivate, VisibilityInternal:
		return true
	}
	return false
}

// OwnerVisibility is the visibility of a user or organisation profile.
// The zero value means "use the backend default" in option structs.
type OwnerVisibility string

const (
	OwnerVisibilityPublic OwnerVisibility = "public"
	// OwnerVisibilityLimited is visible to signed-in users only.
	OwnerVisibilityLimited OwnerVisibility = "limited"
	OwnerVisibilityPrivate OwnerVisibility = "private"
)

// Valid reports whether v is one of the named owner visibilities.
func (v OwnerVisibility) Valid() bool {
	switch v {
	case OwnerVisibilityPublic, OwnerVisibilityLimited, OwnerVisibilityPrivate:
		return true
	}
	return false
}

// MergeMethod is the strategy used to merge a pull request.
// Values match Forgejo's "Do" field; the GitHub backend supports only
// MergeMethodMerge, MergeMethodSquash and MergeMethodRebase.
//
// MergeMethodRebase replays the commits without a merge commit;
// MergeMethodRebaseMerge rebases and then adds a merge commit;
// MergeMethodManuallyMerged only marks a pull request whose commits are
// already in the base branch as merged.
type MergeMethod string

const (
	MergeMethodMerge           MergeMethod = "merge"
	MergeMethodRebase          MergeMethod = "rebase"
	MergeMethodRebaseMerge     MergeMethod = "rebase-merge"
	MergeMethodSquash          MergeMethod = "squash"
	MergeMethodFastForwardOnly MergeMethod = "fast-forward-only"
	MergeMethodManuallyMerged  MergeMethod = "manually-merged"
)

// Valid reports whether m is one of the named merge methods.
func (m MergeMethod) Valid() bool {
	switch m {
	case MergeMethodMerge, MergeMethodRebase, MergeMethodRebaseMerge,
		MergeMethodSquash, MergeMethodFastForwardOnly, MergeMethodManuallyMerged:
		return true
	}
	return false
}
