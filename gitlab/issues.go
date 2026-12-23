package gitlab

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go"

	"github.com/jeanfrancoisgratton/gitoperationslib"
	"github.com/jeanfrancoisgratton/gitoperationslib/internal/unsupported"
)

// Issues are numbered apart from merge requests on GitLab: these methods
// address issues only, and IsPullRequest is never set. Comments are notes;
// system notes ("changed the description"...) are left out.
//
// GitLab creates the labels an issue is given when they do not exist; the
// library checks them first, one request each, so that an unknown label is a
// 404 as on the other forges. Lock takes no reason on GitLab: it is ignored.
type issues struct{ c *Client }

// Issues implements gitoperationslib.Client.
func (c *Client) Issues() gitoperationslib.Issues { return issues{c} }

func (r issues) List(ctx context.Context, owner, repo string, opts gitoperationslib.ListIssuesOptions) (gitoperationslib.Page[gitoperationslib.Issue], error) {
	lo := &gl.ListProjectIssuesOptions{ListOptions: listOpts(opts.ListOptions), State: gl.Ptr("opened")}
	switch opts.State {
	case gitoperationslib.IssueStateClosed:
		lo.State = gl.Ptr("closed")
	case gitoperationslib.IssueStateAll:
		lo.State = nil
	}
	if len(opts.Labels) > 0 {
		lo.Labels = gl.Ptr(gl.LabelOptions(opts.Labels))
	}
	is, resp, err := r.c.gl.Issues.ListProjectIssues(pid(owner, repo), lo, ctxOpt(ctx))
	if err != nil {
		return gitoperationslib.Page[gitoperationslib.Issue]{}, convertError(err)
	}
	out := make([]gitoperationslib.Issue, len(is))
	for i, is := range is {
		out[i] = *convertIssue(is)
	}
	return page(out, resp), nil
}

func (r issues) Get(ctx context.Context, owner, repo string, number int) (*gitoperationslib.Issue, error) {
	is, _, err := r.c.gl.Issues.GetIssue(pid(owner, repo), int64(number), ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	return convertIssue(is), nil
}

func (r issues) Create(ctx context.Context, owner, repo string, opts gitoperationslib.CreateIssueOptions) (*gitoperationslib.Issue, error) {
	co := &gl.CreateIssueOptions{Title: gl.Ptr(opts.Title), Description: optString(opts.Body)}
	if len(opts.Labels) > 0 {
		if err := r.c.checkLabels(ctx, owner, repo, opts.Labels); err != nil {
			return nil, err
		}
		co.Labels = gl.Ptr(gl.LabelOptions(opts.Labels))
	}
	if len(opts.Assignees) > 0 {
		ids, err := r.c.userIDs(ctx, opts.Assignees)
		if err != nil {
			return nil, err
		}
		co.AssigneeIDs = &ids
	}
	if opts.Milestone != 0 {
		co.MilestoneID = gl.Ptr(opts.Milestone)
	}
	is, _, err := r.c.gl.Issues.CreateIssue(pid(owner, repo), co, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	return convertIssue(is), nil
}

func (r issues) Edit(ctx context.Context, owner, repo string, number int, opts gitoperationslib.EditIssueOptions) (*gitoperationslib.Issue, error) {
	uo := &gl.UpdateIssueOptions{Title: opts.Title, Description: opts.Body}
	if opts.State != nil {
		switch *opts.State {
		case gitoperationslib.IssueStateClosed:
			uo.StateEvent = gl.Ptr("close")
		case gitoperationslib.IssueStateOpen:
			uo.StateEvent = gl.Ptr("reopen")
		default:
			return nil, &gitoperationslib.APIError{Backend: b, StatusCode: http.StatusUnprocessableEntity, Message: "state must be open or closed"}
		}
	}
	if opts.Labels != nil {
		if err := r.c.checkLabels(ctx, owner, repo, *opts.Labels); err != nil {
			return nil, err
		}
		// An empty list must still be sent, to clear them
		uo.Labels = gl.Ptr(gl.LabelOptions(append([]string{}, *opts.Labels...)))
	}
	if opts.Assignees != nil {
		ids, err := r.c.userIDs(ctx, *opts.Assignees)
		if err != nil {
			return nil, err
		}
		if len(ids) == 0 {
			ids = []int64{0} // GitLab's way to unassign everyone
		}
		uo.AssigneeIDs = &ids
	}
	if opts.Milestone != nil {
		if *opts.Milestone == 0 {
			uo.ResetMilestoneID = true
		} else {
			uo.MilestoneID = opts.Milestone
		}
	}
	is, _, err := r.c.gl.Issues.UpdateIssue(pid(owner, repo), int64(number), uo, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	return convertIssue(is), nil
}

// Delete deletes an issue; GitLab lets only project owners and administrators.
func (r issues) Delete(ctx context.Context, owner, repo string, number int) error {
	_, err := r.c.gl.Issues.DeleteIssue(pid(owner, repo), int64(number), ctxOpt(ctx))
	return convertError(err)
}

func (r issues) AddLabels(ctx context.Context, owner, repo string, number int, labels []string) error {
	if err := r.c.checkLabels(ctx, owner, repo, labels); err != nil {
		return err
	}
	_, _, err := r.c.gl.Issues.UpdateIssue(pid(owner, repo), int64(number), &gl.UpdateIssueOptions{AddLabels: gl.Ptr(gl.LabelOptions(labels))}, ctxOpt(ctx))
	return convertError(err)
}

func (r issues) RemoveLabel(ctx context.Context, owner, repo string, number int, label string) error {
	_, _, err := r.c.gl.Issues.UpdateIssue(pid(owner, repo), int64(number), &gl.UpdateIssueOptions{RemoveLabels: gl.Ptr(gl.LabelOptions{label})}, ctxOpt(ctx))
	return convertError(err)
}

// ListComments lists the issue's notes, oldest first, without system notes:
// pages can hold fewer items than asked.
func (r issues) ListComments(ctx context.Context, owner, repo string, number int, opts gitoperationslib.ListOptions) (gitoperationslib.Page[gitoperationslib.Comment], error) {
	ns, resp, err := r.c.gl.Notes.ListIssueNotes(pid(owner, repo), int64(number), &gl.ListIssueNotesOptions{
		ListOptions: listOpts(opts), OrderBy: gl.Ptr("created_at"), Sort: gl.Ptr("asc")}, ctxOpt(ctx))
	if err != nil {
		return gitoperationslib.Page[gitoperationslib.Comment]{}, convertError(err)
	}
	out := make([]gitoperationslib.Comment, 0, len(ns))
	for _, n := range ns {
		if !n.System {
			out = append(out, r.c.convertNote(owner, repo, number, n))
		}
	}
	return page(out, resp), nil
}

func (r issues) CreateComment(ctx context.Context, owner, repo string, number int, body string) (*gitoperationslib.Comment, error) {
	n, _, err := r.c.gl.Notes.CreateIssueNote(pid(owner, repo), int64(number), &gl.CreateIssueNoteOptions{Body: gl.Ptr(body)}, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	cm := r.c.convertNote(owner, repo, number, n)
	return &cm, nil
}

// EditComment changes a comment. GitLab addresses notes through their issue,
// which the library finds in the project's events: one request or more.
func (r issues) EditComment(ctx context.Context, owner, repo string, id int64, body string) (*gitoperationslib.Comment, error) {
	number, err := r.c.noteIssue(ctx, owner, repo, id)
	if err != nil {
		return nil, err
	}
	n, _, err := r.c.gl.Notes.UpdateIssueNote(pid(owner, repo), int64(number), id, &gl.UpdateIssueNoteOptions{Body: gl.Ptr(body)}, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	cm := r.c.convertNote(owner, repo, number, n)
	return &cm, nil
}

// DeleteComment deletes a comment, finding its issue as EditComment does.
func (r issues) DeleteComment(ctx context.Context, owner, repo string, id int64) error {
	number, err := r.c.noteIssue(ctx, owner, repo, id)
	if err != nil {
		return err
	}
	_, err = r.c.gl.Notes.DeleteIssueNote(pid(owner, repo), int64(number), id, ctxOpt(ctx))
	return convertError(err)
}

func (r issues) Lock(ctx context.Context, owner, repo string, number int, _ gitoperationslib.LockReason) error {
	_, _, err := r.c.gl.Issues.UpdateIssue(pid(owner, repo), int64(number), &gl.UpdateIssueOptions{DiscussionLocked: gl.Ptr(true)}, ctxOpt(ctx))
	return convertError(err)
}

func (r issues) Unlock(ctx context.Context, owner, repo string, number int) error {
	_, _, err := r.c.gl.Issues.UpdateIssue(pid(owner, repo), int64(number), &gl.UpdateIssueOptions{DiscussionLocked: gl.Ptr(false)}, ctxOpt(ctx))
	return convertError(err)
}

// noteIssue finds the issue a note belongs to, from the project's note events
// (newest first). A note on a merge request is not found.
func (c *Client) noteIssue(ctx context.Context, owner, repo string, noteID int64) (int, error) {
	o := &gl.ListProjectVisibleEventsOptions{ListOptions: gl.ListOptions{PerPage: 100}, TargetType: gl.Ptr(gl.NoteEventTargetType)}
	for {
		evs, resp, err := c.gl.Events.ListProjectVisibleEvents(pid(owner, repo), o, ctxOpt(ctx))
		if err != nil {
			return 0, convertError(err)
		}
		for _, ev := range evs {
			if ev.TargetID == noteID {
				if ev.Note.NoteableType != "Issue" {
					return 0, notFound("comment")
				}
				return int(ev.Note.NoteableIID), nil
			}
		}
		if resp == nil || resp.NextPage == 0 {
			return 0, notFound("comment")
		}
		o.Page = resp.NextPage
	}
}

func (c *Client) convertNote(owner, repo string, number int, n *gl.Note) gitoperationslib.Comment {
	return gitoperationslib.Comment{
		ID: n.ID, Author: n.Author.Username, Body: n.Body,
		HTMLURL:   c.BaseURL() + "/" + pid(owner, repo) + "/-/issues/" + itoa(number) + "#note_" + itoa(int(n.ID)),
		CreatedAt: timeOf(n.CreatedAt), UpdatedAt: timeOf(n.UpdatedAt),
	}
}

// checkLabels makes sure the labels exist, the project's or its groups'.
func (c *Client) checkLabels(ctx context.Context, owner, repo string, names []string) error {
	for _, name := range names {
		if _, _, err := c.gl.Labels.GetLabel(pid(owner, repo), name, ctxOpt(ctx)); err != nil {
			return convertError(err)
		}
	}
	return nil
}

func convertIssue(is *gl.Issue) *gitoperationslib.Issue {
	out := &gitoperationslib.Issue{
		Number: int(is.IID), Title: is.Title, Body: is.Description, Comments: int(is.UserNotesCount),
		Locked: is.DiscussionLocked, HTMLURL: is.WebURL, Labels: sorted(append([]string{}, is.Labels...)), Assignees: []string{},
		CreatedAt: timeOf(is.CreatedAt), UpdatedAt: timeOf(is.UpdatedAt), ClosedAt: timeOf(is.ClosedAt),
		State: gitoperationslib.IssueStateOpen,
	}
	if is.State == "closed" {
		out.State = gitoperationslib.IssueStateClosed
	}
	if is.Author != nil {
		out.Author = is.Author.Username
	}
	for _, a := range is.Assignees {
		out.Assignees = append(out.Assignees, a.Username)
	}
	if is.Milestone != nil {
		out.Milestone = convertMilestone(is.Milestone)
	}
	return out
}

type labels struct{ c *Client }

// Labels implements gitoperationslib.Client: the project's own labels. Those
// it inherits from its groups are Orgs().Labels(); Get, and the labels given
// to issues, find them too.
func (c *Client) Labels() gitoperationslib.Labels { return labels{c} }

func (r labels) List(ctx context.Context, owner, repo string, opts gitoperationslib.ListOptions) (gitoperationslib.Page[gitoperationslib.Label], error) {
	ls, resp, err := r.c.gl.Labels.ListLabels(pid(owner, repo), &gl.ListLabelsOptions{ListOptions: listOpts(opts), IncludeAncestorGroups: gl.Ptr(false)}, ctxOpt(ctx))
	if err != nil {
		return gitoperationslib.Page[gitoperationslib.Label]{}, convertError(err)
	}
	return page(convertLabels(ls), resp), nil
}

func (r labels) Get(ctx context.Context, owner, repo, name string) (*gitoperationslib.Label, error) {
	return r.get(ctx, owner, repo, name)
}

func (r labels) get(ctx context.Context, owner, repo string, id any) (*gitoperationslib.Label, error) {
	l, _, err := r.c.gl.Labels.GetLabel(pid(owner, repo), id, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	return convertLabel(l.ID, l.Name, l.Color, l.Description), nil
}

func (r labels) Create(ctx context.Context, owner, repo string, label gitoperationslib.Label) (*gitoperationslib.Label, error) {
	l, _, err := r.c.gl.Labels.CreateLabel(pid(owner, repo), &gl.CreateLabelOptions{
		Name: gl.Ptr(label.Name), Color: gl.Ptr(hashColor(label.Color)), Description: optString(label.Description)}, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	return convertLabel(l.ID, l.Name, l.Color, l.Description), nil
}

func (r labels) Edit(ctx context.Context, owner, repo, name string, opts gitoperationslib.EditLabelOptions) (*gitoperationslib.Label, error) {
	return r.edit(ctx, owner, repo, name, opts)
}

func (r labels) EditByID(ctx context.Context, owner, repo string, id int64, opts gitoperationslib.EditLabelOptions) (*gitoperationslib.Label, error) {
	return r.edit(ctx, owner, repo, id, opts)
}

func (r labels) edit(ctx context.Context, owner, repo string, id any, opts gitoperationslib.EditLabelOptions) (*gitoperationslib.Label, error) {
	if opts == (gitoperationslib.EditLabelOptions{}) {
		return r.get(ctx, owner, repo, id)
	}
	uo := &gl.UpdateLabelOptions{NewName: opts.Name, Description: opts.Description}
	if opts.Color != nil {
		uo.Color = gl.Ptr(hashColor(*opts.Color))
	}
	l, _, err := r.c.gl.Labels.UpdateLabel(pid(owner, repo), id, uo, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	return convertLabel(l.ID, l.Name, l.Color, l.Description), nil
}

func (r labels) Delete(ctx context.Context, owner, repo, name string) error {
	_, err := r.c.gl.Labels.DeleteLabel(pid(owner, repo), name, nil, ctxOpt(ctx))
	return convertError(err)
}

func (r labels) DeleteByID(ctx context.Context, owner, repo string, id int64) error {
	_, err := r.c.gl.Labels.DeleteLabel(pid(owner, repo), id, nil, ctxOpt(ctx))
	return convertError(err)
}

func convertLabels(ls []*gl.Label) []gitoperationslib.Label {
	out := make([]gitoperationslib.Label, len(ls))
	for i, l := range ls {
		out[i] = *convertLabel(l.ID, l.Name, l.Color, l.Description)
	}
	return out
}

func convertLabel(id int64, name, color, description string) *gitoperationslib.Label {
	return &gitoperationslib.Label{ID: id, Name: name, Color: strings.ToLower(strings.TrimPrefix(color, "#")), Description: description}
}

func hashColor(c string) string {
	if c == "" || strings.HasPrefix(c, "#") {
		return c
	}
	return "#" + c
}

// orgs is a group's side of Orgs(); only its labels are implemented yet.
type orgs struct {
	unsupported.Orgs
	c *Client
}

// Orgs implements gitoperationslib.Client: organisations are GitLab groups.
func (c *Client) Orgs() gitoperationslib.Orgs {
	return orgs{unsupported.Orgs{Backend: b, Reason: notYet}, c}
}

// Labels returns a group's labels, which its projects and subgroups inherit.
func (o orgs) Labels() gitoperationslib.OrgLabels { return groupLabels{o.c} }

type groupLabels struct{ c *Client }

func (r groupLabels) List(ctx context.Context, org string, opts gitoperationslib.ListOptions) (gitoperationslib.Page[gitoperationslib.Label], error) {
	ls, resp, err := r.c.gl.GroupLabels.ListGroupLabels(org, &gl.ListGroupLabelsOptions{ListOptions: listOpts(opts)}, ctxOpt(ctx))
	if err = convertError(err); gitoperationslib.IsNotFound(err) {
		// A user has no labels; anything else is not found
		if _, uerr := r.c.userID(ctx, org); uerr == nil {
			return page([]gitoperationslib.Label{}, nil), nil
		}
		return gitoperationslib.Page[gitoperationslib.Label]{}, err
	} else if err != nil {
		return gitoperationslib.Page[gitoperationslib.Label]{}, err
	}
	out := make([]gitoperationslib.Label, len(ls))
	for i, l := range ls {
		out[i] = *convertLabel(l.ID, l.Name, l.Color, l.Description)
	}
	return page(out, resp), nil
}

func (r groupLabels) Get(ctx context.Context, org string, id int64) (*gitoperationslib.Label, error) {
	l, _, err := r.c.gl.GroupLabels.GetGroupLabel(org, id, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	return convertLabel(l.ID, l.Name, l.Color, l.Description), nil
}

func (r groupLabels) Create(ctx context.Context, org string, label gitoperationslib.Label) (*gitoperationslib.Label, error) {
	l, _, err := r.c.gl.GroupLabels.CreateGroupLabel(org, &gl.CreateGroupLabelOptions{
		Name: gl.Ptr(label.Name), Color: gl.Ptr(hashColor(label.Color)), Description: optString(label.Description)}, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	return convertLabel(l.ID, l.Name, l.Color, l.Description), nil
}

func (r groupLabels) Edit(ctx context.Context, org string, id int64, opts gitoperationslib.EditLabelOptions) (*gitoperationslib.Label, error) {
	if opts == (gitoperationslib.EditLabelOptions{}) {
		return r.Get(ctx, org, id)
	}
	uo := &gl.UpdateGroupLabelOptions{NewName: opts.Name, Description: opts.Description}
	if opts.Color != nil {
		uo.Color = gl.Ptr(hashColor(*opts.Color))
	}
	l, _, err := r.c.gl.GroupLabels.UpdateGroupLabel(org, id, uo, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	return convertLabel(l.ID, l.Name, l.Color, l.Description), nil
}

func (r groupLabels) Delete(ctx context.Context, org string, id int64) error {
	_, err := r.c.gl.GroupLabels.DeleteGroupLabel(org, id, nil, ctxOpt(ctx))
	return convertError(err)
}

type milestones struct{ c *Client }

// Milestones implements gitoperationslib.Client. GitLab reports no issue
// counts with a milestone: OpenIssues and ClosedIssues stay 0. ClearDueOn
// takes one more request.
func (c *Client) Milestones() gitoperationslib.Milestones { return milestones{c} }

func (r milestones) List(ctx context.Context, owner, repo string, state gitoperationslib.MilestoneState, opts gitoperationslib.ListOptions) (gitoperationslib.Page[gitoperationslib.Milestone], error) {
	lo := &gl.ListMilestonesOptions{ListOptions: listOpts(opts)}
	switch state {
	case "", gitoperationslib.MilestoneStateOpen:
		lo.State = gl.Ptr("active")
	case gitoperationslib.MilestoneStateClosed:
		lo.State = gl.Ptr("closed")
	}
	ms, resp, err := r.c.gl.Milestones.ListMilestones(pid(owner, repo), lo, ctxOpt(ctx))
	if err != nil {
		return gitoperationslib.Page[gitoperationslib.Milestone]{}, convertError(err)
	}
	out := make([]gitoperationslib.Milestone, len(ms))
	for i, m := range ms {
		out[i] = *convertMilestone(m)
	}
	return page(out, resp), nil
}

func (r milestones) Get(ctx context.Context, owner, repo string, id int64) (*gitoperationslib.Milestone, error) {
	m, _, err := r.c.gl.Milestones.GetMilestone(pid(owner, repo), id, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	return convertMilestone(m), nil
}

func (r milestones) Create(ctx context.Context, owner, repo string, opts gitoperationslib.CreateMilestoneOptions) (*gitoperationslib.Milestone, error) {
	co := &gl.CreateMilestoneOptions{Title: gl.Ptr(opts.Title), Description: optString(opts.Description)}
	if !opts.DueOn.IsZero() {
		co.DueDate = isoDate(opts.DueOn)
	}
	m, _, err := r.c.gl.Milestones.CreateMilestone(pid(owner, repo), co, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	return convertMilestone(m), nil
}

func (r milestones) Edit(ctx context.Context, owner, repo string, id int64, opts gitoperationslib.EditMilestoneOptions) (*gitoperationslib.Milestone, error) {
	if opts.ClearDueOn {
		if opts.DueOn != nil {
			return nil, &gitoperationslib.APIError{Backend: b, StatusCode: http.StatusUnprocessableEntity, Message: "ClearDueOn and DueOn are exclusive"}
		}
		// The SDK cannot send a null date
		path := "projects/" + url.PathEscape(pid(owner, repo)) + "/milestones/" + strconv.FormatInt(id, 10)
		if _, err := r.c.call(ctx, http.MethodPut, path, map[string]any{"due_date": nil}, nil); err != nil {
			return nil, err
		}
		if opts == (gitoperationslib.EditMilestoneOptions{ClearDueOn: true}) {
			return r.Get(ctx, owner, repo, id)
		}
	}
	uo := &gl.UpdateMilestoneOptions{Title: opts.Title, Description: opts.Description}
	if opts.DueOn != nil {
		uo.DueDate = isoDate(*opts.DueOn)
	}
	if opts.State != nil {
		switch *opts.State {
		case gitoperationslib.MilestoneStateClosed:
			uo.StateEvent = gl.Ptr("close")
		case gitoperationslib.MilestoneStateOpen:
			uo.StateEvent = gl.Ptr("activate")
		default:
			return nil, &gitoperationslib.APIError{Backend: b, StatusCode: http.StatusUnprocessableEntity, Message: "state must be open or closed"}
		}
	}
	m, _, err := r.c.gl.Milestones.UpdateMilestone(pid(owner, repo), id, uo, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	return convertMilestone(m), nil
}

func (r milestones) Delete(ctx context.Context, owner, repo string, id int64) error {
	_, err := r.c.gl.Milestones.DeleteMilestone(pid(owner, repo), id, ctxOpt(ctx))
	return convertError(err)
}

func isoDate(t time.Time) *gl.ISOTime {
	d := gl.ISOTime(time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC))
	return &d
}

func convertMilestone(m *gl.Milestone) *gitoperationslib.Milestone {
	out := &gitoperationslib.Milestone{ID: m.ID, Title: m.Title, Description: m.Description, State: gitoperationslib.MilestoneStateOpen}
	if m.State == "closed" {
		out.State = gitoperationslib.MilestoneStateClosed
		out.ClosedAt = timeOf(m.UpdatedAt)
	}
	if m.DueDate != nil {
		out.DueOn = time.Time(*m.DueDate)
	}
	return out
}
