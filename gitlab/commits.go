package gitlab

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go"

	"github.com/jeanfrancoisgratton/gitoperationslib"
)

// Commits reads a project's history. GitLab's API serves diffs as JSON, one
// entry per file: Diff rebuilds the unified diff from them, and the patch
// format (git format-patch) from the commit and its diff, without the
// diffstat. Exclude takes a comparison, then the commits are filtered: one
// request more, two with Path. Author returns ErrNotSupported: GitLab matches
// commit author names and e-mails, not accounts.
type commits struct{ c *Client }

// Commits implements gitoperationslib.Client.
func (c *Client) Commits() gitoperationslib.Commits { return commits{c} }

func (r commits) List(ctx context.Context, owner, repo string, opts gitoperationslib.ListCommitsOptions) (gitoperationslib.Page[gitoperationslib.Commit], error) {
	if opts.Author != "" {
		return gitoperationslib.Page[gitoperationslib.Commit]{}, notSupported("commits.list", "GitLab filters commits by author name or e-mail, not by account")
	}
	lo := &gl.ListCommitsOptions{ListOptions: listOpts(opts.ListOptions), RefName: optString(opts.Ref), Path: optString(opts.Path)}
	if !opts.Since.IsZero() {
		lo.Since = gl.Ptr(opts.Since)
	}
	if !opts.Until.IsZero() {
		lo.Until = gl.Ptr(opts.Until)
	}
	if opts.Exclude != "" {
		return r.listExcluding(ctx, owner, repo, opts, lo)
	}
	cs, resp, err := r.c.gl.Commits.ListCommits(pid(owner, repo), lo, ctxOpt(ctx))
	if err != nil {
		return gitoperationslib.Page[gitoperationslib.Commit]{}, convertError(err)
	}
	out := make([]gitoperationslib.Commit, len(cs))
	for i, c := range cs {
		out[i] = convertCommit(c)
	}
	return page(out, resp), nil
}

// listExcluding lists what Ref has and Exclude has not, newest first, as git
// log Exclude..Ref, paging the result itself.
func (r commits) listExcluding(ctx context.Context, owner, repo string, opts gitoperationslib.ListCommitsOptions, lo *gl.ListCommitsOptions) (gitoperationslib.Page[gitoperationslib.Commit], error) {
	ref := opts.Ref
	if ref == "" {
		p, _, err := r.c.gl.Projects.GetProject(pid(owner, repo), nil, ctxOpt(ctx))
		if err != nil {
			return gitoperationslib.Page[gitoperationslib.Commit]{}, convertError(err)
		}
		ref = p.DefaultBranch
	}
	cmp, _, err := r.c.gl.Repositories.Compare(pid(owner, repo), &gl.CompareOptions{From: gl.Ptr(opts.Exclude), To: gl.Ptr(ref)}, ctxOpt(ctx))
	if err != nil {
		return gitoperationslib.Page[gitoperationslib.Commit]{}, convertError(err)
	}
	var keep func(*gl.Commit) bool
	if lo.Path != nil || lo.Since != nil || lo.Until != nil {
		// The comparison knows no paths nor dates: the commits that match them are listed apart
		filtered := map[string]bool{}
		lo.ListOptions = gl.ListOptions{}
		lo.RefName = gl.Ptr(ref)
		cs, err := all(func(o gl.ListOptions) ([]*gl.Commit, *gl.Response, error) {
			lo.ListOptions = o
			return r.c.gl.Commits.ListCommits(pid(owner, repo), lo, ctxOpt(ctx))
		})
		if err != nil {
			return gitoperationslib.Page[gitoperationslib.Commit]{}, err
		}
		for _, c := range cs {
			filtered[c.ID] = true
		}
		keep = func(c *gl.Commit) bool { return filtered[c.ID] }
	}
	var out []gitoperationslib.Commit
	for _, c := range slices.Backward(cmp.Commits) { // the comparison lists the oldest first
		if keep == nil || keep(c) {
			out = append(out, convertCommit(c))
		}
	}
	perPage, pageNo := opts.PerPage, max(opts.Page, 1)
	if perPage <= 0 {
		perPage = 20
	}
	start := min((pageNo-1)*perPage, len(out))
	end := min(start+perPage, len(out))
	next := 0
	if end < len(out) {
		next = pageNo + 1
	}
	items := out[start:end]
	if items == nil {
		items = []gitoperationslib.Commit{}
	}
	return gitoperationslib.Page[gitoperationslib.Commit]{Items: items, NextPage: next}, nil
}

func (r commits) Get(ctx context.Context, owner, repo, ref string) (*gitoperationslib.Commit, error) {
	c, _, err := r.c.gl.Commits.GetCommit(pid(owner, repo), ref, &gl.GetCommitOptions{Stats: gl.Ptr(true)}, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	diffs, err := r.diffs(ctx, owner, repo, c.ID)
	if err != nil {
		return nil, err
	}
	out := convertCommit(c)
	out.Files = make([]gitoperationslib.ChangedFile, len(diffs))
	for i, d := range diffs {
		out.Files[i] = changedFile(d.OldPath, d.NewPath, d.Diff, d.NewFile, d.RenamedFile, d.DeletedFile)
	}
	if c.Stats != nil {
		out.Stats = &gitoperationslib.CommitStats{Additions: int(c.Stats.Additions), Deletions: int(c.Stats.Deletions)}
	}
	return &out, nil
}

func (r commits) diffs(ctx context.Context, owner, repo, sha string) ([]*gl.Diff, error) {
	return all(func(o gl.ListOptions) ([]*gl.Diff, *gl.Response, error) {
		return r.c.gl.Commits.GetCommitDiff(pid(owner, repo), sha, &gl.GetCommitDiffOptions{ListOptions: o}, ctxOpt(ctx))
	})
}

func (r commits) Diff(ctx context.Context, owner, repo, ref string, format gitoperationslib.DiffFormat) (io.ReadCloser, error) {
	if !format.Valid() {
		return nil, fmt.Errorf("gitlab: commits.diff: invalid format %q", format)
	}
	c, _, err := r.c.gl.Commits.GetCommit(pid(owner, repo), ref, nil, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	diffs, err := r.diffs(ctx, owner, repo, c.ID)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if format == gitoperationslib.DiffPatch {
		writePatchHeader(&buf, c)
	}
	writeUnified(&buf, diffs)
	if format == gitoperationslib.DiffPatch {
		buf.WriteString("-- \ngitoperationslib\n\n")
	}
	return io.NopCloser(&buf), nil
}

// writePatchHeader writes a commit's header as git format-patch does.
func writePatchHeader(buf *bytes.Buffer, c *gl.Commit) {
	title, body, _ := strings.Cut(c.Message, "\n")
	fmt.Fprintf(buf, "From %s Mon Sep 17 00:00:00 2001\nFrom: %s <%s>\n", c.ID, c.AuthorName, c.AuthorEmail)
	fmt.Fprintf(buf, "Date: %s\nSubject: [PATCH] %s\n\n", timeOf(c.AuthoredDate).Format(time.RFC1123Z), title)
	if body = strings.TrimSpace(body); body != "" {
		buf.WriteString(body + "\n")
	}
	buf.WriteString("---\n\n")
}

// writeUnified rebuilds a unified diff from GitLab's per-file entries.
func writeUnified(buf *bytes.Buffer, diffs []*gl.Diff) {
	for _, d := range diffs {
		fmt.Fprintf(buf, "diff --git a/%s b/%s\n", d.OldPath, d.NewPath)
		oldName, newName := "a/"+d.OldPath, "b/"+d.NewPath
		switch {
		case d.NewFile:
			fmt.Fprintf(buf, "new file mode %s\n", d.BMode)
			oldName = "/dev/null"
		case d.DeletedFile:
			fmt.Fprintf(buf, "deleted file mode %s\n", d.AMode)
			newName = "/dev/null"
		case d.RenamedFile:
			fmt.Fprintf(buf, "rename from %s\nrename to %s\n", d.OldPath, d.NewPath)
		case d.AMode != d.BMode:
			fmt.Fprintf(buf, "old mode %s\nnew mode %s\n", d.AMode, d.BMode)
		}
		if d.Diff == "" {
			continue
		}
		fmt.Fprintf(buf, "--- %s\n+++ %s\n", oldName, newName)
		buf.WriteString(d.Diff)
		if !strings.HasSuffix(d.Diff, "\n") {
			buf.WriteString("\n")
		}
	}
}

// Status combines the commit's statuses: GitLab's pipeline jobs and external
// statuses, the latest of each name.
func (r commits) Status(ctx context.Context, owner, repo, ref string) (*gitoperationslib.CombinedStatus, error) {
	c, _, err := r.c.gl.Commits.GetCommit(pid(owner, repo), ref, nil, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	sts, err := all(func(o gl.ListOptions) ([]*gl.CommitStatus, *gl.Response, error) {
		return r.c.gl.Commits.GetCommitStatuses(pid(owner, repo), c.ID, &gl.GetCommitStatusesOptions{ListOptions: o}, ctxOpt(ctx))
	})
	if err != nil {
		return nil, err
	}
	out := &gitoperationslib.CombinedStatus{SHA: c.ID}
	var states []gitoperationslib.StatusState
	for _, s := range sts {
		st := gitoperationslib.CommitStatus{
			Context: s.Name, State: statusState(s.Status), Description: s.Description, TargetURL: s.TargetURL,
			CreatedAt: timeOf(s.CreatedAt), UpdatedAt: timeOf(s.FinishedAt),
		}
		if st.UpdatedAt.IsZero() {
			st.UpdatedAt = st.CreatedAt
		}
		out.Statuses = append(out.Statuses, st)
		states = append(states, st.State)
	}
	out.State = gitoperationslib.CombineStates(states...)
	return out, nil
}

// SetStatus reports an external status: pending, success, failure, or error
// (GitLab's canceled). Warnings are Forgejo's.
func (r commits) SetStatus(ctx context.Context, owner, repo, sha string, status gitoperationslib.CommitStatus) error {
	if status.Context == "" || status.State == "" {
		return &gitoperationslib.APIError{Backend: b, StatusCode: http.StatusUnprocessableEntity, Message: "context and state are required"}
	}
	var state gl.BuildStateValue
	switch status.State {
	case gitoperationslib.StatusPending:
		state = gl.Pending
	case gitoperationslib.StatusSuccess:
		state = gl.Success
	case gitoperationslib.StatusFailure:
		state = gl.Failed
	case gitoperationslib.StatusError:
		state = gl.Canceled
	default:
		return notSupported("commits.set_status", "GitLab has no "+string(status.State)+" state")
	}
	_, _, err := r.c.gl.Commits.SetCommitStatus(pid(owner, repo), sha, &gl.SetCommitStatusOptions{
		State: state, Name: gl.Ptr(status.Context), Description: optString(status.Description), TargetURL: optString(status.TargetURL),
	}, ctxOpt(ctx))
	return convertError(err)
}

func statusState(s string) gitoperationslib.StatusState {
	switch s {
	case "success":
		return gitoperationslib.StatusSuccess
	case "failed":
		return gitoperationslib.StatusFailure
	case "canceled", "canceling":
		return gitoperationslib.StatusError
	case "skipped", "manual":
		return gitoperationslib.StatusSuccess
	}
	return gitoperationslib.StatusPending
}
