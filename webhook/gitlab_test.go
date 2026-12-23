package webhook

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jeanfrancoisgratton/gitoperationslib"
)

// GitLab payloads, trimmed from GitLab's webhook documentation: not captured
// from a live server yet.

const gitlabPush = `{"object_kind":"push","event_name":"push","before":"95790bf891e76fee5e1747ab589903a6a1f80f22",
"after":"da1560886d4f094c3e6c9ef40349f7d38b5d27d7","ref":"refs/heads/main","user_username":"jsmith",
"project":{"path_with_namespace":"acme/platform/backend","web_url":"https://gitlab.example.com/acme/platform/backend"},
"commits":[{"id":"b6568db1bc1dcd7f8b4d5a946b0b91f9dacd7327","message":"Update Catalan translation\n","url":"https://gitlab.example.com/c/1",
"timestamp":"2011-12-12T14:27:31+02:00","author":{"name":"Jordi Mallach","email":"jordi@softcatala.org"},"added":["CHANGELOG"],"modified":["app/controller/application.rb"],"removed":[]},
{"id":"da1560886d4f094c3e6c9ef40349f7d38b5d27d7","message":"fixed readme","url":"https://gitlab.example.com/c/2",
"timestamp":"2012-01-03T23:36:29+02:00","author":{"name":"GitLab dev user","email":"gitlabdev@dv6700.(none)"},"added":[],"modified":[],"removed":[]}],
"total_commits_count":2}`

const gitlabMR = `{"object_kind":"merge_request","event_type":"merge_request","user":{"id":1,"username":"root"},
"project":{"path_with_namespace":"acme/backend"},
"object_attributes":{"iid":12,"title":"MS-Viewport","description":"Fixes viewport","state":"opened","action":"open","draft":false,
"source_branch":"ms-viewport","target_branch":"main","url":"https://gitlab.example.com/acme/backend/-/merge_requests/12",
"created_at":"2013-12-03T17:23:34Z","updated_at":"2013-12-03 17:23:34 UTC","last_commit":{"id":"da1560886d4f094c3e6c9ef40349f7d38b5d27d7"},
"source":{"path_with_namespace":"jsmith/backend"},"target":{"path_with_namespace":"acme/backend"}}}`

const gitlabIssue = `{"object_kind":"issue","user":{"username":"root"},"project":{"path_with_namespace":"acme/backend"},
"object_attributes":{"iid":23,"title":"New API: create/update/delete file","description":"Create new API","state":"closed","action":"close",
"url":"https://gitlab.example.com/acme/backend/-/issues/23","created_at":"2013-12-03T17:15:43Z","closed_at":"2013-12-04T17:15:43Z"},
"labels":[{"title":"API"}],"assignees":[{"username":"user1"}]}`

const gitlabNoteOnLine = `{"object_kind":"note","user":{"username":"root"},"project":{"path_with_namespace":"acme/backend"},
"object_attributes":{"id":1244,"note":"This MR needs work.","noteable_type":"MergeRequest","action":"create",
"url":"https://gitlab.example.com/acme/backend/-/merge_requests/1#note_1244","created_at":"2015-05-17T18:21:36Z",
"position":{"new_path":"README.md","old_path":"README.md","new_line":7,"old_line":null,"head_sha":"abc123"}},
"merge_request":{"iid":1,"title":"Tempora et eos debitis quae laborum et.","state":"opened","source_branch":"feature","target_branch":"main"}}`

const gitlabNoteOnIssue = `{"object_kind":"note","user":{"username":"root"},"project":{"path_with_namespace":"acme/backend"},
"object_attributes":{"id":1241,"note":"Hello world","noteable_type":"Issue","url":"https://gitlab.example.com/acme/backend/-/issues/17#note_1241"},
"issue":{"iid":17,"title":"test","state":"opened"}}`

const gitlabApproval = `{"object_kind":"merge_request","user":{"username":"reviewer"},"project":{"path_with_namespace":"acme/backend"},
"object_attributes":{"iid":12,"title":"MS-Viewport","state":"opened","action":"approved","source_branch":"ms-viewport","target_branch":"main",
"last_commit":{"id":"da15608"}}}`

const gitlabRelease = `{"object_kind":"release","id":1,"name":"v1.1","tag":"v1.1","description":"Notes","action":"create",
"url":"https://gitlab.example.com/acme/backend/-/releases/v1.1","created_at":"2020-11-02 12:55:12 UTC","released_at":"2020-11-02 12:55:12 UTC",
"project":{"path_with_namespace":"acme/backend"},"commit":{"id":"ee0a3fb31ac16e11b9dbb596ad16d4af654d08f8"},
"assets":{"sources":[{"format":"zip","url":"https://gitlab.example.com/z.zip"},{"format":"tar.gz","url":"https://gitlab.example.com/t.tar.gz"}]}}`

func gitlabDelivery(t *testing.T, event, body string) *Event {
	t.Helper()
	h := http.Header{"X-Gitlab-Event": {event}, "X-Gitlab-Token": {"s3cret"}, "X-Gitlab-Event-Uuid": {"uuid-1"}}
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewBufferString(body))
	req.Header = h
	ev, err := Parse(req, []byte("s3cret"))
	if err != nil {
		t.Fatalf("%s: %v", event, err)
	}
	if ev.Forge != gitoperationslib.BackendGitLab || ev.Key != event || ev.Delivery != "uuid-1" {
		t.Errorf("%s: event = %+v", event, ev)
	}
	return ev
}

func TestGitLabToken(t *testing.T) {
	h := http.Header{"X-Gitlab-Event": {"Push Hook"}}
	if err := Verify([]byte("{}"), h, []byte("s3cret")); !errors.Is(err, ErrMissingSignature) {
		t.Errorf("no token: %v", err)
	}
	h.Set("X-Gitlab-Token", "wrong")
	if err := Verify([]byte("{}"), h, []byte("s3cret")); !errors.Is(err, ErrInvalidSignature) {
		t.Errorf("wrong token: %v", err)
	}
	h.Set("X-Gitlab-Token", "s3cret")
	if err := Verify([]byte("{}"), h, []byte("s3cret")); err != nil {
		t.Errorf("right token: %v", err)
	}
}

func TestGitLabPush(t *testing.T) {
	ev := gitlabDelivery(t, "Push Hook", gitlabPush)
	if ev.Name != "push" || ev.Repo != "acme/platform/backend" || ev.Sender != "jsmith" {
		t.Errorf("event = %+v", ev)
	}
	push, err := ev.Push()
	if err != nil {
		t.Fatal(err)
	}
	if push.Branch() != "main" || len(push.Commits) != 2 || push.HeadCommit == nil || push.HeadCommit.Message != "fixed readme" ||
		push.CompareURL != "https://gitlab.example.com/acme/platform/backend/-/compare/95790bf891e76fee5e1747ab589903a6a1f80f22...da1560886d4f094c3e6c9ef40349f7d38b5d27d7" ||
		push.Commits[0].Timestamp.IsZero() || push.Commits[0].Added[0] != "CHANGELOG" {
		t.Errorf("push = %+v", push)
	}
	if _, err := ev.Create(); err == nil {
		t.Error("Create on GitLab accepted")
	}
	tag := gitlabDelivery(t, "Tag Push Hook", `{"ref":"refs/tags/v1","before":"0000000000000000000000000000000000000000","after":"abc","commits":[]}`)
	if p, err := tag.Push(); err != nil || p.Tag() != "v1" || p.HeadCommit != nil || p.CompareURL != "" {
		t.Errorf("tag push = %+v, %v", p, err)
	}
}

func TestGitLabMergeRequest(t *testing.T) {
	ev := gitlabDelivery(t, "Merge Request Hook", gitlabMR)
	if ev.Name != "pull_request" || ev.Action != "opened" || ev.Sender != "root" {
		t.Errorf("event = %+v", ev)
	}
	pr, err := ev.PullRequest()
	if err != nil {
		t.Fatal(err)
	}
	p := pr.PullRequest
	if pr.Number != 12 || p.Head.Ref != "ms-viewport" || p.Head.Repo != "jsmith/backend" || p.Base.Repo != "acme/backend" ||
		p.State != gitoperationslib.PRStateOpen || p.CreatedAt.IsZero() || !p.UpdatedAt.Equal(time.Date(2013, 12, 3, 17, 23, 34, 0, time.UTC)) {
		t.Errorf("pull request = %+v", pr)
	}

	approval := gitlabDelivery(t, "Merge Request Hook", gitlabApproval)
	if approval.Name != "pull_request_review" || approval.Action != "submitted" {
		t.Errorf("approval = %+v", approval)
	}
	rv, err := approval.Review()
	if err != nil || rv.Review.Reviewer != "reviewer" || rv.Review.State != gitoperationslib.ReviewApproved || rv.Number != 12 {
		t.Errorf("review = %+v, %v", rv, err)
	}
}

func TestGitLabIssueAndNotes(t *testing.T) {
	ev := gitlabDelivery(t, "Issue Hook", gitlabIssue)
	is, err := ev.Issues()
	if err != nil || ev.Action != "closed" || is.Issue.Number != 23 || is.Issue.State != gitoperationslib.IssueStateClosed ||
		is.Issue.Labels[0] != "API" || is.Issue.Assignees[0] != "user1" || is.Issue.ClosedAt.IsZero() {
		t.Errorf("issue = %+v, %v", is, err)
	}

	line := gitlabDelivery(t, "Note Hook", gitlabNoteOnLine)
	if line.Name != "pull_request_review_comment" || line.Action != "created" {
		t.Errorf("note on a line = %+v", line)
	}
	rc, err := line.ReviewComment()
	if err != nil || rc.Number != 1 || rc.Comment.Path != "README.md" || rc.Comment.Line != 7 || rc.Comment.CommitID != "abc123" {
		t.Errorf("review comment = %+v, %v", rc, err)
	}

	note := gitlabDelivery(t, "Note Hook", gitlabNoteOnIssue)
	if note.Name != "issue_comment" || note.Action != "created" {
		t.Errorf("note on an issue = %+v", note)
	}
	ic, err := note.IssueComment()
	if err != nil || ic.IsPullRequest || ic.Issue.Number != 17 || ic.Comment.ID != 1241 || ic.Comment.Body != "Hello world" {
		t.Errorf("issue comment = %+v, %v", ic, err)
	}
}

func TestGitLabRelease(t *testing.T) {
	ev := gitlabDelivery(t, "Release Hook", gitlabRelease)
	if ev.Name != "release" || ev.Repo != "acme/backend" {
		t.Errorf("event = %+v", ev)
	}
	rel, err := ev.Release()
	if err != nil || rel.Action != "published" || rel.Release.TagName != "v1.1" || rel.Release.TarballURL != "https://gitlab.example.com/t.tar.gz" ||
		rel.Release.PublishedAt.IsZero() {
		t.Errorf("release = %+v, %v", rel, err)
	}
	if _, err := ev.WorkflowRun(); err == nil {
		t.Error("WorkflowRun of a release accepted")
	}
}
