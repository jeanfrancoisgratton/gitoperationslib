package gitlab

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go"

	"github.com/jeanfrancoisgratton/gitoperationslib"
)

// Pull requests are merge requests, numbered by their IID in the project.
//
// A draft is a title starting with "Draft:" (GitLab also reads "[Draft]" and
// "(Draft)"); it shows in Title, as on Forgejo. Merging follows the project's
// merge method (merge commit, rebase then merge, or fast-forward): Merge takes
// MergeMethodMerge for it, or MergeMethodSquash, and refuses the others.
// Reviews are GitLab's approvals and reviewer states: they have no ID of their
// own, nor a body (comments are separate notes).
type pulls struct{ c *Client }

// PullRequests implements gitoperationslib.Client.
func (c *Client) PullRequests() gitoperationslib.PullRequests { return pulls{c} }

// List lists merge requests. PRStateClosed includes merged ones: GitLab has no
// such filter, so its pages are filtered and may hold fewer items than asked.
func (r pulls) List(ctx context.Context, owner, repo string, opts gitoperationslib.ListPROptions) (gitoperationslib.Page[gitoperationslib.PullRequest], error) {
	if strings.Contains(opts.Head, ":") {
		return gitoperationslib.Page[gitoperationslib.PullRequest]{}, notSupported("pull_requests.list", "\"user:branch\" heads are GitHub's")
	}
	state := "opened"
	switch opts.State {
	case gitoperationslib.PRStateClosed, gitoperationslib.PRStateAll:
		state = "all"
	}
	mrs, resp, err := r.c.gl.MergeRequests.ListProjectMergeRequests(pid(owner, repo), &gl.ListProjectMergeRequestsOptions{
		ListOptions: listOpts(opts.ListOptions), State: gl.Ptr(state),
		SourceBranch: optString(opts.Head), TargetBranch: optString(opts.Base),
	}, ctxOpt(ctx))
	if err != nil {
		return gitoperationslib.Page[gitoperationslib.PullRequest]{}, convertError(err)
	}
	out := make([]gitoperationslib.PullRequest, 0, len(mrs))
	for _, mr := range mrs {
		pr, err := r.convert(ctx, owner, repo, mr)
		if err != nil {
			return gitoperationslib.Page[gitoperationslib.PullRequest]{}, err
		}
		if opts.State == gitoperationslib.PRStateClosed && pr.State != gitoperationslib.PRStateClosed {
			continue
		}
		out = append(out, *pr)
	}
	return page(out, resp), nil
}

func (r pulls) Get(ctx context.Context, owner, repo string, number int) (*gitoperationslib.PullRequest, error) {
	mr, err := r.get(ctx, owner, repo, number)
	if err != nil {
		return nil, err
	}
	return r.convert(ctx, owner, repo, &mr.BasicMergeRequest)
}

func (r pulls) get(ctx context.Context, owner, repo string, number int) (*gl.MergeRequest, error) {
	mr, _, err := r.c.gl.MergeRequests.GetMergeRequest(pid(owner, repo), int64(number), nil, ctxOpt(ctx))
	return mr, convertError(err)
}

// Create opens a merge request. Heads from a fork ("user:branch") are not
// supported yet.
func (r pulls) Create(ctx context.Context, owner, repo string, opts gitoperationslib.CreatePROptions) (*gitoperationslib.PullRequest, error) {
	if strings.Contains(opts.Head, ":") {
		return nil, notSupported("pull_requests.create", "merge requests from a fork are not supported yet")
	}
	title := opts.Title
	if opts.Draft && !draftPrefix.MatchString(title) {
		title = "Draft: " + title
	}
	mr, _, err := r.c.gl.MergeRequests.CreateMergeRequest(pid(owner, repo), &gl.CreateMergeRequestOptions{
		Title: gl.Ptr(title), Description: optString(opts.Body), SourceBranch: gl.Ptr(opts.Head),
		TargetBranch: gl.Ptr(opts.Base), AllowCollaboration: opts.AllowMaintainerEdit,
	}, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	return r.convert(ctx, owner, repo, &mr.BasicMergeRequest)
}

func (r pulls) Edit(ctx context.Context, owner, repo string, number int, opts gitoperationslib.EditPROptions) (*gitoperationslib.PullRequest, error) {
	uo := &gl.UpdateMergeRequestOptions{Title: opts.Title, Description: opts.Body, TargetBranch: opts.Base, AllowCollaboration: opts.AllowMaintainerEdit}
	if opts.State != nil {
		switch *opts.State {
		case gitoperationslib.PRStateClosed:
			uo.StateEvent = gl.Ptr("close")
		case gitoperationslib.PRStateOpen:
			uo.StateEvent = gl.Ptr("reopen")
		default:
			return nil, &gitoperationslib.APIError{Backend: b, StatusCode: http.StatusUnprocessableEntity, Message: "state must be open or closed"}
		}
	}
	if opts.Draft != nil {
		title := ""
		if opts.Title != nil {
			title = *opts.Title
		} else {
			mr, err := r.get(ctx, owner, repo, number)
			if err != nil {
				return nil, err
			}
			title = mr.Title
		}
		bare := draftPrefix.ReplaceAllString(title, "")
		if *opts.Draft {
			title = "Draft: " + bare
		} else {
			title = bare
		}
		uo.Title = &title
	}
	mr, _, err := r.c.gl.MergeRequests.UpdateMergeRequest(pid(owner, repo), int64(number), uo, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	return r.convert(ctx, owner, repo, &mr.BasicMergeRequest)
}

// draftPrefix is what GitLab takes for a draft: "Draft:", "[Draft]" or
// "(Draft)", in any case, at the start of the title.
var draftPrefix = regexp.MustCompile(`(?i)^\s*(\[draft\]|\(draft\)|draft:|draft\s-\s)\s*`)

// Merge merges with the project's merge method, or squashes. Title and Message
// make the commit message, as GitLab takes it whole.
func (r pulls) Merge(ctx context.Context, owner, repo string, number int, opts gitoperationslib.MergeOptions) error {
	ao := &gl.AcceptMergeRequestOptions{SHA: optString(opts.HeadSHA)}
	msg := strings.TrimSpace(strings.Join([]string{opts.Title, opts.Message}, "\n\n"))
	switch opts.Method {
	case "", gitoperationslib.MergeMethodMerge:
		ao.MergeCommitMessage = optString(msg)
	case gitoperationslib.MergeMethodSquash:
		ao.Squash, ao.SquashCommitMessage = gl.Ptr(true), optString(msg)
	default:
		return notSupported("pull_requests.merge", "GitLab merges with the project's merge method; only merge (that method) and squash can be asked")
	}
	if opts.DeleteBranch {
		ao.ShouldRemoveSourceBranch = gl.Ptr(true)
	}
	if opts.WhenChecksSucceed {
		ao.AutoMerge = gl.Ptr(true)
	}
	// GitLab answers 405 while it is still working out whether the merge request
	// can be merged (just after it was opened or pushed to): wait for that, a few
	// seconds at most
	for delay := 500 * time.Millisecond; ; delay *= 2 {
		_, _, err := r.c.gl.MergeRequests.AcceptMergeRequest(pid(owner, repo), int64(number), ao, ctxOpt(ctx))
		err = convertError(err)
		if gitoperationslib.StatusCode(err) != http.StatusMethodNotAllowed || delay > 8*time.Second {
			return err
		}
		mr, gerr := r.get(ctx, owner, repo, number)
		if gerr != nil || !pendingMergeStatus(mr.DetailedMergeStatus) {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(delay):
		}
	}
}

// pendingMergeStatus tells the merge statuses GitLab is still computing.
func pendingMergeStatus(s string) bool {
	switch s {
	case "checking", "unchecked", "preparing", "approvals_syncing", "":
		return true
	}
	return false
}

func (r pulls) CancelAutoMerge(ctx context.Context, owner, repo string, number int) error {
	_, _, err := r.c.gl.MergeRequests.CancelMergeWhenPipelineSucceeds(pid(owner, repo), int64(number), ctxOpt(ctx))
	return convertError(err)
}

func (r pulls) IsMerged(ctx context.Context, owner, repo string, number int) (bool, error) {
	mr, err := r.get(ctx, owner, repo, number)
	if err != nil {
		return false, err
	}
	return mr.State == "merged", nil
}

func (r pulls) RequestReviewers(ctx context.Context, owner, repo string, number int, users, teams []string) error {
	return r.setReviewers(ctx, owner, repo, number, users, teams, true)
}

func (r pulls) RemoveReviewers(ctx context.Context, owner, repo string, number int, users, teams []string) error {
	return r.setReviewers(ctx, owner, repo, number, users, teams, false)
}

func (r pulls) setReviewers(ctx context.Context, owner, repo string, number int, users, teams []string, add bool) error {
	if len(teams) > 0 {
		return notSupported("pull_requests.reviewers", noTeams)
	}
	mr, err := r.get(ctx, owner, repo, number)
	if err != nil {
		return err
	}
	ids := make([]int64, 0, len(mr.Reviewers)+len(users))
	for _, u := range mr.Reviewers {
		ids = append(ids, u.ID)
	}
	changed, err := r.c.userIDs(ctx, users)
	if err != nil {
		return err
	}
	for _, id := range changed {
		switch i := slices.Index(ids, id); {
		case add && i < 0:
			ids = append(ids, id)
		case !add && i >= 0:
			ids = slices.Delete(ids, i, i+1)
		}
	}
	_, _, err = r.c.gl.MergeRequests.UpdateMergeRequest(pid(owner, repo), int64(number), &gl.UpdateMergeRequestOptions{ReviewerIDs: &ids}, ctxOpt(ctx))
	return convertError(err)
}

// ListReviews returns one review per reviewer, from their state, and one per
// approval given by someone who is not a reviewer; all at once, ignoring opts.
// The reviews' ID is the reviewer's user ID.
func (r pulls) ListReviews(ctx context.Context, owner, repo string, number int, _ gitoperationslib.ListOptions) (gitoperationslib.Page[gitoperationslib.Review], error) {
	reviewers, _, err := r.c.gl.MergeRequests.GetMergeRequestReviewers(pid(owner, repo), int64(number), ctxOpt(ctx))
	if err != nil {
		return gitoperationslib.Page[gitoperationslib.Review]{}, convertError(err)
	}
	approvals, _, err := r.c.gl.MergeRequestApprovals.GetConfiguration(pid(owner, repo), int64(number), ctxOpt(ctx))
	if err != nil {
		return gitoperationslib.Page[gitoperationslib.Review]{}, convertError(err)
	}
	var out []gitoperationslib.Review
	seen := map[int64]bool{}
	for _, rv := range reviewers {
		if rv.User == nil {
			continue
		}
		seen[rv.User.ID] = true
		out = append(out, gitoperationslib.Review{ID: rv.User.ID, Reviewer: rv.User.Username, State: reviewState(rv.State), SubmittedAt: timeOf(rv.CreatedAt)})
	}
	for _, a := range approvals.ApprovedBy {
		if a.User == nil || seen[a.User.ID] {
			continue
		}
		out = append(out, gitoperationslib.Review{ID: a.User.ID, Reviewer: a.User.Username, State: gitoperationslib.ReviewApproved})
	}
	return page(out, nil), nil
}

func reviewState(s string) gitoperationslib.ReviewState {
	switch s {
	case "approved":
		return gitoperationslib.ReviewApproved
	case "requested_changes":
		return gitoperationslib.ReviewChangesRequested
	case "reviewed":
		return gitoperationslib.ReviewCommented
	case "unapproved", "unreviewed", "review_started":
		return gitoperationslib.ReviewRequested
	}
	return gitoperationslib.ReviewState(s)
}

// CreateReview approves (adding Body as a comment, if any) or comments.
// GitLab's API cannot request changes: that returns ErrNotSupported.
func (r pulls) CreateReview(ctx context.Context, owner, repo string, number int, opts gitoperationslib.CreateReviewOptions) (*gitoperationslib.Review, error) {
	me, err := r.c.currentUser(ctx)
	if err != nil {
		return nil, err
	}
	review := &gitoperationslib.Review{ID: me.ID, Reviewer: me.Username, Body: opts.Body, CommitID: opts.CommitID}
	switch opts.Event {
	case gitoperationslib.ReviewEventApprove:
		if _, _, err := r.c.gl.MergeRequestApprovals.ApproveMergeRequest(pid(owner, repo), int64(number),
			&gl.ApproveMergeRequestOptions{SHA: optString(opts.CommitID)}, ctxOpt(ctx)); err != nil {
			return nil, convertError(err)
		}
		review.State = gitoperationslib.ReviewApproved
	case gitoperationslib.ReviewEventComment:
		if opts.Body == "" {
			return nil, &gitoperationslib.APIError{Backend: b, StatusCode: http.StatusUnprocessableEntity, Message: "a comment needs a body"}
		}
		review.State = gitoperationslib.ReviewCommented
	case gitoperationslib.ReviewEventRequestChanges:
		return nil, notSupported("pull_requests.create_review", "GitLab's REST API cannot request changes")
	default:
		return nil, &gitoperationslib.APIError{Backend: b, StatusCode: http.StatusUnprocessableEntity, Message: "unknown review event " + string(opts.Event)}
	}
	if opts.Body != "" {
		n, _, err := r.c.gl.Notes.CreateMergeRequestNote(pid(owner, repo), int64(number), &gl.CreateMergeRequestNoteOptions{Body: gl.Ptr(opts.Body)}, ctxOpt(ctx))
		if err != nil {
			return review, convertError(err)
		}
		review.SubmittedAt = timeOf(n.CreatedAt)
	}
	return review, nil
}

// Diff returns the unified diff, or the commits' patches, oldest first, as
// git format-patch writes them (one request per commit).
func (r pulls) Diff(ctx context.Context, owner, repo string, number int, format gitoperationslib.DiffFormat) (io.ReadCloser, error) {
	switch format {
	case gitoperationslib.DiffUnified:
		raw, _, err := r.c.gl.MergeRequests.ShowMergeRequestRawDiffs(pid(owner, repo), int64(number), nil, ctxOpt(ctx))
		if err != nil {
			return nil, convertError(err)
		}
		return io.NopCloser(bytes.NewReader(raw)), nil
	case gitoperationslib.DiffPatch:
	default:
		return nil, fmt.Errorf("gitlab: pull_requests.diff: invalid format %q", format)
	}
	cs, err := all(func(o gl.ListOptions) ([]*gl.Commit, *gl.Response, error) {
		return r.c.gl.MergeRequests.GetMergeRequestCommits(pid(owner, repo), int64(number), &gl.GetMergeRequestCommitsOptions{ListOptions: o}, ctxOpt(ctx))
	})
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	for _, c := range slices.Backward(cs) {
		diffs, err := commits{r.c}.diffs(ctx, owner, repo, c.ID)
		if err != nil {
			return nil, err
		}
		writePatchHeader(&buf, c)
		writeUnified(&buf, diffs)
		buf.WriteString("-- \ngitoperationslib\n\n")
	}
	return io.NopCloser(&buf), nil
}

func (r pulls) Files(ctx context.Context, owner, repo string, number int, opts gitoperationslib.ListOptions) (gitoperationslib.Page[gitoperationslib.ChangedFile], error) {
	diffs, resp, err := r.c.gl.MergeRequests.ListMergeRequestDiffs(pid(owner, repo), int64(number), &gl.ListMergeRequestDiffsOptions{ListOptions: listOpts(opts)}, ctxOpt(ctx))
	if err != nil {
		return gitoperationslib.Page[gitoperationslib.ChangedFile]{}, convertError(err)
	}
	out := make([]gitoperationslib.ChangedFile, len(diffs))
	for i, d := range diffs {
		out[i] = changedFile(d.OldPath, d.NewPath, d.Diff, d.NewFile, d.RenamedFile, d.DeletedFile)
	}
	return page(out, resp), nil
}

// changedFile describes a file of a diff, counting its lines from the hunks.
func changedFile(oldPath, newPath, diff string, added, renamed, deleted bool) gitoperationslib.ChangedFile {
	f := gitoperationslib.ChangedFile{Path: newPath, Status: gitoperationslib.FileModified}
	switch {
	case added:
		f.Status = gitoperationslib.FileAdded
	case deleted:
		f.Status, f.Path = gitoperationslib.FileRemoved, oldPath
	case renamed:
		f.Status, f.PreviousPath = gitoperationslib.FileRenamed, oldPath
	}
	for line := range strings.SplitSeq(diff, "\n") {
		switch {
		case strings.HasPrefix(line, "+++"), strings.HasPrefix(line, "---"):
		case strings.HasPrefix(line, "+"):
			f.Additions++
		case strings.HasPrefix(line, "-"):
			f.Deletions++
		}
	}
	return f
}

func (r pulls) Commits(ctx context.Context, owner, repo string, number int, opts gitoperationslib.ListOptions) (gitoperationslib.Page[gitoperationslib.Commit], error) {
	cs, resp, err := r.c.gl.MergeRequests.GetMergeRequestCommits(pid(owner, repo), int64(number), &gl.GetMergeRequestCommitsOptions{ListOptions: listOpts(opts)}, ctxOpt(ctx))
	if err != nil {
		return gitoperationslib.Page[gitoperationslib.Commit]{}, convertError(err)
	}
	out := make([]gitoperationslib.Commit, len(cs))
	for i, c := range cs {
		out[i] = convertCommit(c)
	}
	return page(out, resp), nil
}

func convertCommit(c *gl.Commit) gitoperationslib.Commit {
	parents := c.ParentIDs
	if parents == nil {
		parents = []string{}
	}
	return gitoperationslib.Commit{
		SHA:       c.ID,
		Message:   c.Message,
		Author:    gitoperationslib.CommitAuthor{Name: c.AuthorName, Email: c.AuthorEmail, Date: timeOf(c.AuthoredDate)},
		Committer: gitoperationslib.CommitAuthor{Name: c.CommitterName, Email: c.CommitterEmail, Date: timeOf(c.CommittedDate)},
		Parents:   parents,
		HTMLURL:   c.WebURL,
	}
}

// ListReviewComments returns the notes on the diff's lines, all at once,
// ignoring opts.
func (r pulls) ListReviewComments(ctx context.Context, owner, repo string, number int, _ gitoperationslib.ListOptions) (gitoperationslib.Page[gitoperationslib.ReviewComment], error) {
	ds, err := all(func(o gl.ListOptions) ([]*gl.Discussion, *gl.Response, error) {
		return r.c.gl.Discussions.ListMergeRequestDiscussions(pid(owner, repo), int64(number), &gl.ListMergeRequestDiscussionsOptions{ListOptions: o}, ctxOpt(ctx))
	})
	if err != nil {
		return gitoperationslib.Page[gitoperationslib.ReviewComment]{}, err
	}
	var out []gitoperationslib.ReviewComment
	for _, d := range ds {
		for _, n := range d.Notes {
			if n.Position != nil && !n.System {
				out = append(out, r.c.reviewComment(owner, repo, number, n))
			}
		}
	}
	return page(out, nil), nil
}

func (c *Client) reviewComment(owner, repo string, number int, n *gl.Note) gitoperationslib.ReviewComment {
	rc := gitoperationslib.ReviewComment{
		ID: n.ID, Author: n.Author.Username, Body: n.Body,
		HTMLURL:   c.BaseURL() + "/" + pid(owner, repo) + "/-/merge_requests/" + itoa(number) + "#note_" + itoa(int(n.ID)),
		CreatedAt: timeOf(n.CreatedAt), UpdatedAt: timeOf(n.UpdatedAt),
	}
	if p := n.Position; p != nil {
		rc.CommitID = p.HeadSHA
		rc.Path = p.NewPath
		if p.NewLine > 0 {
			rc.Line = int(p.NewLine)
		} else {
			rc.OldLine, rc.Path = int(p.OldLine), p.OldPath
		}
	}
	return rc
}

// CreateReviewComment comments on a line the merge request adds (Line) or
// removes (OldLine), at its head or, with CommitID, in that commit's own
// changes. GitLab needs the diff's commits, which takes one more request (two
// with CommitID). ExtraLines is not supported.
func (r pulls) CreateReviewComment(ctx context.Context, owner, repo string, number int, opts gitoperationslib.CreateReviewCommentOptions) (*gitoperationslib.ReviewComment, error) {
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	if opts.ExtraLines > 0 {
		return nil, notSupported("pull_requests.create_review_comment", "multi-line comments are not supported on GitLab yet")
	}
	mr, err := r.get(ctx, owner, repo, number)
	if err != nil {
		return nil, err
	}
	base, start, head := mr.DiffRefs.BaseSha, mr.DiffRefs.StartSha, mr.DiffRefs.HeadSha
	if opts.CommitID != "" && opts.CommitID != head {
		// A commit's own changes: against its first parent
		c, _, err := r.c.gl.Commits.GetCommit(pid(owner, repo), opts.CommitID, nil, ctxOpt(ctx))
		if err != nil {
			return nil, convertError(err)
		}
		if len(c.ParentIDs) == 0 {
			return nil, notSupported("pull_requests.create_review_comment", "the commit has no parent")
		}
		base, start, head = c.ParentIDs[0], c.ParentIDs[0], c.ID
	}
	pos := &gl.PositionOptions{
		BaseSHA: gl.Ptr(base), StartSHA: gl.Ptr(start), HeadSHA: gl.Ptr(head),
		PositionType: gl.Ptr("text"), NewPath: gl.Ptr(opts.Path), OldPath: gl.Ptr(opts.Path),
	}
	if opts.Line > 0 {
		pos.NewLine = gl.Ptr(int64(opts.Line))
	} else {
		pos.OldLine = gl.Ptr(int64(opts.OldLine))
	}
	d, _, err := r.c.gl.Discussions.CreateMergeRequestDiscussion(pid(owner, repo), int64(number),
		&gl.CreateMergeRequestDiscussionOptions{Body: gl.Ptr(opts.Body), Position: pos}, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	if len(d.Notes) == 0 {
		return nil, &gitoperationslib.APIError{Backend: b, StatusCode: http.StatusBadGateway, Message: "the server returned a discussion without its note"}
	}
	rc := r.c.reviewComment(owner, repo, number, d.Notes[0])
	return &rc, nil
}

func (r pulls) DeleteReviewComment(ctx context.Context, owner, repo string, number int, id int64) error {
	_, err := r.c.gl.Notes.DeleteMergeRequestNote(pid(owner, repo), int64(number), id, ctxOpt(ctx))
	return convertError(err)
}

func (r pulls) convert(ctx context.Context, owner, repo string, mr *gl.BasicMergeRequest) (*gitoperationslib.PullRequest, error) {
	pr := &gitoperationslib.PullRequest{
		Number: int(mr.IID), Title: mr.Title, Body: mr.Description, Draft: mr.Draft, Author: login(mr.Author),
		Head:      gitoperationslib.PRBranch{Ref: mr.SourceBranch, SHA: mr.SHA, Repo: pid(owner, repo)},
		Base:      gitoperationslib.PRBranch{Ref: mr.TargetBranch, Repo: pid(owner, repo)},
		Merged:    mr.State == "merged",
		MergedBy:  login(mr.MergedBy),
		MergedAt:  timeOf(mr.MergedAt),
		HTMLURL:   mr.WebURL,
		CreatedAt: timeOf(mr.CreatedAt), UpdatedAt: timeOf(mr.UpdatedAt), ClosedAt: timeOf(mr.ClosedAt),
	}
	switch mr.State {
	case "opened", "locked":
		pr.State = gitoperationslib.PRStateOpen
	default:
		pr.State = gitoperationslib.PRStateClosed
	}
	if pr.Merged {
		pr.MergeCommitSHA = mr.MergeCommitSHA
		if pr.MergeCommitSHA == "" {
			pr.MergeCommitSHA = mr.SquashCommitSHA
		}
		if pr.ClosedAt.IsZero() {
			pr.ClosedAt = pr.MergedAt
		}
	}
	switch mr.DetailedMergeStatus {
	case "mergeable":
		pr.Mergeable = gl.Ptr(true)
	case "checking", "unchecked", "preparing", "":
	default:
		pr.Mergeable = gl.Ptr(false)
	}
	if mr.SourceProjectID != 0 && mr.SourceProjectID != mr.TargetProjectID {
		p, _, err := r.c.gl.Projects.GetProject(mr.SourceProjectID, nil, ctxOpt(ctx))
		if err != nil {
			return nil, convertError(err)
		}
		pr.Head.Repo = p.PathWithNamespace
	}
	return pr, nil
}
