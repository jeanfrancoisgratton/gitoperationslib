package webhook

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jeanfrancoisgratton/gitoperationslib"
)

// GitLab deliveries carry X-Gitlab-Event ("Push Hook", "Merge Request Hook",
// …), X-Gitlab-Event-UUID and, when the webhook has a secret token, that
// token itself in X-Gitlab-Token: GitLab does not sign deliveries. Payloads
// differ from the other forges'; the typed accessors handle them.
//
// Names: "Push Hook" and "Tag Push Hook" are "push" (a tag push carries
// refs/tags/), "Merge Request Hook" is "pull_request", or
// "pull_request_review" for an approval; "Issue Hook" is "issues"; "Note
// Hook" is "issue_comment", or "pull_request_review_comment" for a comment on
// a line; "Release Hook" is "release"; "Pipeline Hook" and "Job Hook" are
// "workflow_run" and "workflow_job"; "Wiki Page Hook" is "wiki". The
// confidential variants map like the others. Key keeps GitLab's name.

var gitlabNames = map[string]string{
	"Push Hook":               "push",
	"Tag Push Hook":           "push",
	"Merge Request Hook":      "pull_request",
	"Issue Hook":              "issues",
	"Confidential Issue Hook": "issues",
	"Note Hook":               "issue_comment",
	"Confidential Note Hook":  "issue_comment",
	"Release Hook":            "release",
	"Pipeline Hook":           "workflow_run",
	"Job Hook":                "workflow_job",
	"Wiki Page Hook":          "wiki",
}

// gitlabActions turns GitLab's actions into the other forges' words.
var gitlabActions = map[string]string{
	"open": "opened", "close": "closed", "reopen": "reopened", "update": "edited", "merge": "closed",
	"create": "created", "delete": "deleted",
	"approved": "submitted", "approval": "submitted", "unapproved": "dismissed", "unapproval": "dismissed",
}

// glTime reads GitLab's timestamps: RFC 3339, or "2006-01-02 15:04:05 UTC"
// in older payloads.
type glTime struct{ time.Time }

func (t *glTime) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil || s == "" {
		return nil
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05 MST", "2006-01-02 15:04:05 -0700"} {
		if v, err := time.Parse(layout, s); err == nil {
			t.Time = v
			return nil
		}
	}
	return nil
}

func (t *glTime) value() time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.Time
}

type glUser struct {
	Username string `json:"username"`
}

func (u *glUser) login() string {
	if u == nil {
		return ""
	}
	return u.Username
}

type glProject struct {
	PathWithNamespace string `json:"path_with_namespace"`
	WebURL            string `json:"web_url"`
}

func decodeGitLab(h http.Header, body []byte) (*Event, error) {
	key := h.Get("X-Gitlab-Event")
	ev := &Event{Forge: gitoperationslib.BackendGitLab, Name: key, Key: key, Delivery: h.Get("X-Gitlab-Event-UUID"), Payload: body}
	if name, ok := gitlabNames[key]; ok {
		ev.Name = name
	}
	var env struct {
		UserUsername     string     `json:"user_username"` // push
		User             *glUser    `json:"user"`
		Project          *glProject `json:"project"`
		ObjectAttributes *struct {
			Action       string          `json:"action"`
			NoteableType string          `json:"noteable_type"`
			Position     json.RawMessage `json:"position"`
			Status       string          `json:"status"` // pipeline
		} `json:"object_attributes"`
		Action      string `json:"action"`       // release
		BuildStatus string `json:"build_status"` // job
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, fmt.Errorf("webhook: decode %s payload: %w", key, err)
	}
	if env.Project != nil {
		ev.Repo = env.Project.PathWithNamespace
	}
	ev.Sender = env.UserUsername
	if ev.Sender == "" {
		ev.Sender = env.User.login()
	}
	action := env.Action
	if oa := env.ObjectAttributes; oa != nil {
		if oa.Action != "" {
			action = oa.Action
		}
		if ev.Name == "workflow_run" {
			action = oa.Status
		}
		if ev.Name == "issue_comment" && oa.NoteableType == "MergeRequest" && len(oa.Position) > 0 && string(oa.Position) != "null" {
			ev.Name = "pull_request_review_comment"
		}
	}
	if ev.Name == "workflow_job" {
		action = env.BuildStatus
	}
	if ev.Name == "pull_request" && (strings.HasPrefix(action, "approv") || strings.HasPrefix(action, "unapprov")) {
		ev.Name = "pull_request_review"
	}
	ev.Action = action
	if mapped, ok := gitlabActions[action]; ok {
		ev.Action = mapped
	}
	if ev.Name == "issue_comment" || ev.Name == "pull_request_review_comment" {
		if action == "" { // GitLab before 16 sent no action on notes
			ev.Action = "created"
		}
	}
	return ev, nil
}

func (e *Event) gitlabDecode(names []string, v any) error {
	for _, n := range names {
		if e.Name == n {
			if err := json.Unmarshal(e.Payload, v); err != nil {
				return fmt.Errorf("webhook: decode %s payload: %w", e.Key, err)
			}
			return nil
		}
	}
	return fmt.Errorf("webhook: %s delivery is not a %s event", e.Key, names[0])
}

func (e *Event) gitlabPush() (*PushEvent, error) {
	var p struct {
		Before       string     `json:"before"`
		After        string     `json:"after"`
		Ref          string     `json:"ref"`
		UserUsername string     `json:"user_username"`
		Project      *glProject `json:"project"`
		Commits      []struct {
			ID        string  `json:"id"`
			Message   string  `json:"message"`
			URL       string  `json:"url"`
			Timestamp *glTime `json:"timestamp"`
			Author    struct {
				Name  string `json:"name"`
				Email string `json:"email"`
			} `json:"author"`
			Added    []string `json:"added"`
			Modified []string `json:"modified"`
			Removed  []string `json:"removed"`
		} `json:"commits"`
	}
	if err := e.gitlabDecode([]string{"push"}, &p); err != nil {
		return nil, err
	}
	push := &PushEvent{Ref: p.Ref, Before: p.Before, After: p.After, Pusher: p.UserUsername, Commits: make([]Commit, len(p.Commits))}
	if p.Project != nil && !isZeroSHA(p.Before) && !isZeroSHA(p.After) {
		push.CompareURL = p.Project.WebURL + "/-/compare/" + p.Before + "..." + p.After
	}
	for i, c := range p.Commits {
		push.Commits[i] = Commit{
			ID: c.ID, Message: c.Message, URL: c.URL, Timestamp: c.Timestamp.value(),
			Author: CommitAuthor{Name: c.Author.Name, Email: c.Author.Email},
			Added:  c.Added, Modified: c.Modified, Removed: c.Removed,
		}
		if c.ID == p.After {
			head := push.Commits[i]
			push.HeadCommit = &head
		}
	}
	return push, nil
}

func isZeroSHA(s string) bool { return strings.Trim(s, "0") == "" }

type glMergeRequest struct {
	IID            int     `json:"iid"`
	Title          string  `json:"title"`
	Description    string  `json:"description"`
	State          string  `json:"state"`
	Action         string  `json:"action"`
	Draft          bool    `json:"draft"`
	SourceBranch   string  `json:"source_branch"`
	TargetBranch   string  `json:"target_branch"`
	MergeCommitSHA string  `json:"merge_commit_sha"`
	URL            string  `json:"url"`
	CreatedAt      *glTime `json:"created_at"`
	UpdatedAt      *glTime `json:"updated_at"`
	LastCommit     struct {
		ID string `json:"id"`
	} `json:"last_commit"`
	Source *glProject `json:"source"`
	Target *glProject `json:"target"`
}

func (mr *glMergeRequest) toPullRequest(author string) gitoperationslib.PullRequest {
	pr := gitoperationslib.PullRequest{
		Number: mr.IID, Title: mr.Title, Body: mr.Description, Draft: mr.Draft, Author: author,
		Head:    gitoperationslib.PRBranch{Ref: mr.SourceBranch, SHA: mr.LastCommit.ID},
		Base:    gitoperationslib.PRBranch{Ref: mr.TargetBranch},
		Merged:  mr.State == "merged",
		HTMLURL: mr.URL, CreatedAt: mr.CreatedAt.value(), UpdatedAt: mr.UpdatedAt.value(),
		State: gitoperationslib.PRStateOpen,
	}
	if mr.State == "closed" || mr.State == "merged" {
		pr.State = gitoperationslib.PRStateClosed
	}
	if pr.Merged {
		pr.MergeCommitSHA = mr.MergeCommitSHA
	}
	if mr.Source != nil {
		pr.Head.Repo = mr.Source.PathWithNamespace
	}
	if mr.Target != nil {
		pr.Base.Repo = mr.Target.PathWithNamespace
	}
	return pr
}

// mrPayload is a merge request delivery; the author is only known by ID, so
// the merge request's author is left to the API.
type mrPayload struct {
	User             *glUser        `json:"user"`
	ObjectAttributes glMergeRequest `json:"object_attributes"`
}

func (e *Event) gitlabPullRequest() (*PullRequestEvent, error) {
	var p mrPayload
	if err := e.gitlabDecode([]string{"pull_request"}, &p); err != nil {
		return nil, err
	}
	return &PullRequestEvent{Action: e.Action, Number: p.ObjectAttributes.IID, PullRequest: p.ObjectAttributes.toPullRequest("")}, nil
}

// gitlabReview decodes an approval: GitLab's reviews are approvals.
func (e *Event) gitlabReview() (*ReviewEvent, error) {
	var p mrPayload
	if err := e.gitlabDecode([]string{"pull_request_review"}, &p); err != nil {
		return nil, err
	}
	state := gitoperationslib.ReviewApproved
	if e.Action == "dismissed" {
		state = gitoperationslib.ReviewDismissed
	}
	return &ReviewEvent{
		Action: e.Action, Number: p.ObjectAttributes.IID, PullRequest: p.ObjectAttributes.toPullRequest(""),
		Review: gitoperationslib.Review{Reviewer: p.User.login(), State: state, CommitID: p.ObjectAttributes.LastCommit.ID, SubmittedAt: p.ObjectAttributes.UpdatedAt.value()},
	}, nil
}

type glIssue struct {
	IID              int     `json:"iid"`
	Title            string  `json:"title"`
	Description      string  `json:"description"`
	State            string  `json:"state"`
	URL              string  `json:"url"`
	DiscussionLocked bool    `json:"discussion_locked"`
	CreatedAt        *glTime `json:"created_at"`
	UpdatedAt        *glTime `json:"updated_at"`
	ClosedAt         *glTime `json:"closed_at"`
}

func (is *glIssue) toIssue() gitoperationslib.Issue {
	out := gitoperationslib.Issue{
		Number: is.IID, Title: is.Title, Body: is.Description, Locked: is.DiscussionLocked, HTMLURL: is.URL,
		Labels: []string{}, Assignees: []string{}, State: gitoperationslib.IssueStateOpen,
		CreatedAt: is.CreatedAt.value(), UpdatedAt: is.UpdatedAt.value(), ClosedAt: is.ClosedAt.value(),
	}
	if is.State == "closed" {
		out.State = gitoperationslib.IssueStateClosed
	}
	return out
}

func (e *Event) gitlabIssues() (*IssuesEvent, error) {
	var p struct {
		User             *glUser `json:"user"`
		ObjectAttributes glIssue `json:"object_attributes"`
		Labels           []struct {
			Title string `json:"title"`
		} `json:"labels"`
		Assignees []glUser `json:"assignees"`
	}
	if err := e.gitlabDecode([]string{"issues"}, &p); err != nil {
		return nil, err
	}
	issue := p.ObjectAttributes.toIssue()
	for _, l := range p.Labels {
		issue.Labels = append(issue.Labels, l.Title)
	}
	for _, a := range p.Assignees {
		issue.Assignees = append(issue.Assignees, a.Username)
	}
	return &IssuesEvent{Action: e.Action, Issue: issue}, nil
}

type notePayload struct {
	User             *glUser `json:"user"`
	ObjectAttributes struct {
		ID        int64   `json:"id"`
		Note      string  `json:"note"`
		URL       string  `json:"url"`
		CreatedAt *glTime `json:"created_at"`
		UpdatedAt *glTime `json:"updated_at"`
		Position  *struct {
			NewPath string `json:"new_path"`
			OldPath string `json:"old_path"`
			NewLine int    `json:"new_line"`
			OldLine int    `json:"old_line"`
			HeadSHA string `json:"head_sha"`
		} `json:"position"`
	} `json:"object_attributes"`
	Issue        *glIssue        `json:"issue"`
	MergeRequest *glMergeRequest `json:"merge_request"`
}

// gitlabIssueComment decodes a note on an issue or a merge request; a merge
// request's number is not an issue's on GitLab, which IsPullRequest tells.
func (e *Event) gitlabIssueComment() (*IssueCommentEvent, error) {
	var p notePayload
	if err := e.gitlabDecode([]string{"issue_comment"}, &p); err != nil {
		return nil, err
	}
	n := p.ObjectAttributes
	out := &IssueCommentEvent{
		Action: e.Action,
		Comment: gitoperationslib.Comment{
			ID: n.ID, Author: p.User.login(), Body: n.Note, HTMLURL: n.URL, CreatedAt: n.CreatedAt.value(), UpdatedAt: n.UpdatedAt.value(),
		},
	}
	switch {
	case p.Issue != nil:
		out.Issue = p.Issue.toIssue()
	case p.MergeRequest != nil:
		mr := p.MergeRequest
		out.IsPullRequest = true
		out.Issue = gitoperationslib.Issue{Number: mr.IID, Title: mr.Title, Body: mr.Description, HTMLURL: mr.URL,
			Labels: []string{}, Assignees: []string{}, State: gitoperationslib.IssueStateOpen}
		if mr.State == "closed" || mr.State == "merged" {
			out.Issue.State = gitoperationslib.IssueStateClosed
		}
	default:
		return nil, fmt.Errorf("webhook: %s delivery is a note on neither an issue nor a merge request", e.Key)
	}
	return out, nil
}

func (e *Event) gitlabReviewComment() (*ReviewCommentEvent, error) {
	var p notePayload
	if err := e.gitlabDecode([]string{"pull_request_review_comment"}, &p); err != nil {
		return nil, err
	}
	if p.MergeRequest == nil {
		return nil, fmt.Errorf("webhook: %s delivery has no merge request", e.Key)
	}
	n := p.ObjectAttributes
	c := gitoperationslib.ReviewComment{
		ID: n.ID, Author: p.User.login(), Body: n.Note, HTMLURL: n.URL, CreatedAt: n.CreatedAt.value(), UpdatedAt: n.UpdatedAt.value(),
	}
	if pos := n.Position; pos != nil {
		c.CommitID, c.Path = pos.HeadSHA, pos.NewPath
		if pos.NewLine > 0 {
			c.Line = pos.NewLine
		} else {
			c.OldLine, c.Path = pos.OldLine, pos.OldPath
		}
	}
	return &ReviewCommentEvent{Action: e.Action, Number: p.MergeRequest.IID, PullRequest: p.MergeRequest.toPullRequest(""), Comment: c}, nil
}

// gitlabRelease decodes a release delivery. GitLab's carries no release ID
// (its API has none either) and no author.
func (e *Event) gitlabRelease() (*ReleaseEvent, error) {
	var p struct {
		Name        string  `json:"name"`
		Tag         string  `json:"tag"`
		Description string  `json:"description"`
		URL         string  `json:"url"`
		CreatedAt   *glTime `json:"created_at"`
		ReleasedAt  *glTime `json:"released_at"`
		Commit      struct {
			ID string `json:"id"`
		} `json:"commit"`
		Assets struct {
			Sources []struct {
				Format string `json:"format"`
				URL    string `json:"url"`
			} `json:"sources"`
		} `json:"assets"`
	}
	if err := e.gitlabDecode([]string{"release"}, &p); err != nil {
		return nil, err
	}
	rel := gitoperationslib.Release{
		TagName: p.Tag, TargetCommitish: p.Commit.ID, Name: p.Name, Body: p.Description, HTMLURL: p.URL,
		CreatedAt: p.CreatedAt.value(), PublishedAt: p.ReleasedAt.value(),
	}
	for _, s := range p.Assets.Sources {
		switch s.Format {
		case "tar.gz":
			rel.TarballURL = s.URL
		case "zip":
			rel.ZipballURL = s.URL
		}
	}
	action := e.Action
	if action == "created" {
		action = "published"
	} else if action == "edited" {
		action = "updated"
	}
	return &ReleaseEvent{Action: action, Release: rel}, nil
}
