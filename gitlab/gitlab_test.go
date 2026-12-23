package gitlab

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go"

	"github.com/jeanfrancoisgratton/gitoperationslib"
)

// fake serves handler under a relative root, as a self-managed instance at
// https://host/gitlab, and returns a client on it.
func fake(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	c, err := New("tok", WithBaseURL(srv.URL+"/gitlab/"), WithRetry(gitoperationslib.NoRetry))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestNew(t *testing.T) {
	c, err := New("t")
	if err != nil || c.BaseURL() != DefaultBaseURL || c.Backend() != gitoperationslib.BackendGitLab {
		t.Fatalf("%v %+v", err, c)
	}
	for _, bad := range []string{"git.example.org", "ftp://git.example.org", "https://"} {
		if _, err := New("t", WithBaseURL(bad)); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	for _, cp := range []gitoperationslib.Capability{gitoperationslib.CapRepos, gitoperationslib.CapPullRequests, gitoperationslib.CapIssues} {
		if !c.Capabilities().Has(cp) {
			t.Errorf("missing %s", cp)
		}
	}
	if c.Capabilities().Has(gitoperationslib.CapAdmin) || c.Capabilities().Has(gitoperationslib.CapGitHooks) {
		t.Errorf("capabilities = %s", c.Capabilities())
	}
}

// The relative root is kept for the API, the token is sent, project paths are
// escaped, and errors become *APIError.
func TestRequestsAndErrors(t *testing.T) {
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Private-Token") != "tok" {
			t.Errorf("token header = %q", r.Header.Get("Private-Token"))
		}
		if r.URL.EscapedPath() != "/gitlab/api/v4/projects/acme%2Fplatform%2Fbackend" {
			t.Errorf("path = %s", r.URL.EscapedPath())
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		io.WriteString(w, `{"message":"Project already exists"}`)
	})
	_, err := c.Repos().Get(context.Background(), "acme/platform", "backend")
	var taken *gitoperationslib.APIError
	if !errors.As(err, &taken) || taken.StatusCode != http.StatusConflict || taken.Message != "Project already exists" ||
		!errors.Is(err, gitoperationslib.ErrNameTaken) {
		t.Fatalf("409: err = %#v", err)
	}
	c = fake(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNotFound) })
	_, err = c.Repos().Get(context.Background(), "acme/platform", "backend")
	var apiErr *gitoperationslib.APIError
	if !errors.As(err, &apiErr) || !gitoperationslib.IsNotFound(err) || apiErr.Backend != b {
		t.Fatalf("err = %#v", err)
	}
}

func TestRepoConversion(t *testing.T) {
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":7,"path":"backend","name":"Backend","path_with_namespace":"acme/platform/backend",
			"namespace":{"full_path":"acme/platform"},"visibility":"internal","default_branch":"main",
			"issues_access_level":"disabled","merge_requests_access_level":"enabled","builds_access_level":"private",
			"wiki_access_level":"enabled","releases_access_level":"enabled","merge_method":"ff","squash_option":"default_on",
			"remove_source_branch_after_merge":true,"web_url":"https://g/acme/platform/backend"}`)
	})
	r, err := c.Repos().Get(context.Background(), "acme/platform", "backend")
	if err != nil {
		t.Fatal(err)
	}
	is := func(p *bool, want bool) bool { return p != nil && *p == want }
	if r.Owner != "acme/platform" || r.Name != "backend" || r.FullName != "acme/platform/backend" || r.Visibility != gitoperationslib.VisibilityInternal ||
		!is(r.Features.Issues, false) || !is(r.Features.Actions, true) || !is(r.Merge.FastForwardOnly, true) || !is(r.Merge.MergeCommit, false) ||
		!is(r.Merge.Squash, true) || !is(r.Merge.DeleteBranch, true) {
		t.Errorf("repo = %+v", r)
	}
}

func TestErrorMessages(t *testing.T) {
	for body, want := range map[string]string{
		`{"message":"404 Not found"}`:                       "404 Not found",
		`{"message":["a","b"]}`:                             "a; b",
		`{"error":"invalid_token","error_description":"x"}`: "invalid_token: x",
		`not json`: "not json",
	} {
		if got, _ := errorMessage([]byte(body)); got != want {
			t.Errorf("%s: %q, want %q", body, got, want)
		}
	}
	msg, details := errorMessage([]byte(`{"message":{"name":["has already been taken"],"path":["is invalid"]}}`))
	if msg != "validation failed" || !slices.Equal(details, []string{"name has already been taken", "path is invalid"}) {
		t.Errorf("%q %v", msg, details)
	}
	taken := &gitoperationslib.APIError{StatusCode: 400, Message: "validation failed", Details: details}
	if !errors.Is(refusal(taken), gitoperationslib.ErrNameTaken) {
		t.Error("name taken not recognised")
	}
	ms := &gitoperationslib.APIError{StatusCode: 400, Message: `Failed to create milestone {:title=>["already being used for another group or project milestone."]}`}
	if !errors.Is(refusal(ms), gitoperationslib.ErrNameTaken) {
		t.Error("milestone title in use not recognised")
	}
	if !errors.Is(refusal(&gitoperationslib.APIError{StatusCode: 403, Message: "Protected branch cant be removed"}), gitoperationslib.ErrBranchProtected) {
		t.Error("protected branch not recognised")
	}
}

func TestSetMerge(t *testing.T) {
	on, off := gitoperationslib.Ptr(true), gitoperationslib.Ptr(false)
	var eo gl.EditProjectOptions
	if err := setMerge(gitoperationslib.MergeSettings{RebaseMerge: on, MergeCommit: off, Squash: off, DeleteBranch: on}, &eo); err != nil ||
		*eo.MergeMethod != gl.RebaseMerge || *eo.SquashOption != gl.SquashOptionNever || !*eo.RemoveSourceBranchAfterMerge {
		t.Errorf("%v %+v", err, eo)
	}
	for _, bad := range []gitoperationslib.MergeSettings{
		{MergeCommit: on, FastForwardOnly: on}, // exclusive
		{MergeCommit: off},                     // which one, then?
	} {
		if err := setMerge(bad, &gl.EditProjectOptions{}); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
	if err := setMerge(gitoperationslib.MergeSettings{Rebase: on}, &gl.EditProjectOptions{}); !errors.Is(err, gitoperationslib.ErrNotSupported) {
		t.Errorf("rebase: %v", err)
	}
}

func TestDraftPrefix(t *testing.T) {
	for title, want := range map[string]bool{"Draft: x": true, "draft:x": true, "[Draft] x": true, "(draft) x": true, "Drafting x": false, "x Draft:": false} {
		if got := draftPrefix.MatchString(title); got != want {
			t.Errorf("%q: %v", title, got)
		}
	}
	if got := draftPrefix.ReplaceAllString("Draft: Feature 2", ""); got != "Feature 2" {
		t.Errorf("bare title = %q", got)
	}
}

func TestChangedFile(t *testing.T) {
	f := changedFile("a.txt", "a.txt", "@@ -1,3 +1,4 @@\n one\n-two\n+TWO\n three\n+four\n", false, false, false)
	if f.Status != gitoperationslib.FileModified || f.Additions != 2 || f.Deletions != 1 {
		t.Errorf("%+v", f)
	}
	if f := changedFile("old", "new", "", false, true, false); f.Status != gitoperationslib.FileRenamed || f.PreviousPath != "old" || f.Path != "new" {
		t.Errorf("renamed = %+v", f)
	}
	if f := changedFile("gone", "gone", "-x\n", false, false, true); f.Status != gitoperationslib.FileRemoved || f.Deletions != 1 {
		t.Errorf("removed = %+v", f)
	}
}

func TestHookEvents(t *testing.T) {
	body := map[string]any{}
	if err := setHookEvents(body, []gitoperationslib.HookEvent{gitoperationslib.HookEventPush, gitoperationslib.HookEventPullRequestReview, "deployment_events"}, projectHookFlags); err != nil {
		t.Fatal(err)
	}
	if body["push_events"] != true || body["merge_requests_events"] != true || body["deployment_events"] != true || len(body) != 3 {
		t.Errorf("body = %v", body)
	}
	for _, bad := range []gitoperationslib.HookEvent{gitoperationslib.HookEventFork, "member_events", "nope"} {
		if err := setHookEvents(map[string]any{}, []gitoperationslib.HookEvent{bad}, projectHookFlags); !errors.Is(err, gitoperationslib.ErrNotSupported) {
			t.Errorf("%s on a project: %v", bad, err)
		}
	}
	if err := setHookEvents(map[string]any{}, []gitoperationslib.HookEvent{"member_events"}, groupHookFlags); err != nil {
		t.Errorf("member_events on a group: %v", err)
	}
	all := map[string]any{}
	_ = setHookEvents(all, []gitoperationslib.HookEvent{gitoperationslib.HookEventAll}, projectHookFlags)
	if len(all) != len(projectHookFlags) {
		t.Errorf("all = %v", all)
	}

	h := convertHook(map[string]any{"id": float64(3), "url": "https://x", "push_events": true, "tag_push_events": true,
		"merge_requests_events": true, "deployment_events": true, "enable_ssl_verification": false, "alert_status": "disabled",
		"custom_headers": []any{map[string]any{"key": "Authorization"}}}, projectHookFlags)
	want := []gitoperationslib.HookEvent{"push", "create", "delete", "pull_request", "pull_request_review", "deployment_events"}
	if h.ID != 3 || !h.InsecureSSL || h.Active || !h.HasAuthorizationHeader || !slices.Equal(h.Events, want) {
		t.Errorf("hook = %+v", h)
	}
}

func TestPingRefusals(t *testing.T) {
	for msg, refused := range map[string]bool{"<html>Example</html>": false, "405 Method Not Allowed": false,
		"URL is blocked: Requests to localhost are not allowed": true, "Hook is not executable": true} {
		if gitlabRefusal(msg) != refused {
			t.Errorf("%q: refused = %v", msg, !refused)
		}
	}
}

func TestPermissionChanges(t *testing.T) {
	cur := []*gl.BranchAccessDescription{{ID: 1, AccessLevel: gl.MaintainerPermissions}, {ID: 2, UserID: 9}}
	want := []*gl.BranchPermissionOptions{{AccessLevel: gl.Ptr(gl.MaintainerPermissions)}, {UserID: gl.Ptr(int64(5))}}
	got := permissionChanges(cur, want)
	if len(got) != 2 || *got[0].ID != 2 || !*got[0].Destroy || *got[1].UserID != 5 {
		t.Errorf("changes = %+v %+v", got[0], got[1])
	}
}

func TestAllowlists(t *testing.T) {
	c, _ := New("t")
	ctx := context.Background()
	level := func(ps []*gl.BranchPermissionOptions) []gl.AccessLevelValue {
		var out []gl.AccessLevelValue
		for _, p := range ps {
			out = append(out, *p.AccessLevel)
		}
		return out
	}
	for _, tc := range []struct {
		a      *gitoperationslib.Allowlist
		admins bool
		want   []gl.AccessLevelValue
	}{
		{nil, false, []gl.AccessLevelValue{gl.DeveloperPermissions}},
		{&gitoperationslib.Allowlist{}, false, []gl.AccessLevelValue{gl.MaintainerPermissions}},
		{&gitoperationslib.Allowlist{}, true, []gl.AccessLevelValue{gl.NoPermissions}},
	} {
		ps, err := c.branchPermissions(ctx, tc.a, tc.admins)
		if err != nil || !slices.Equal(level(ps), tc.want) {
			t.Errorf("%+v admins %v: %v, %v", tc.a, tc.admins, level(ps), err)
		}
	}
	rule, err := c.convertBranchProtection(ctx, &gl.ProtectedBranch{Name: "main",
		PushAccessLevels:  []*gl.BranchAccessDescription{{AccessLevel: gl.NoPermissions}},
		MergeAccessLevels: []*gl.BranchAccessDescription{{AccessLevel: gl.DeveloperPermissions}}})
	if err != nil || rule.PushAllowlist == nil || rule.MergeAllowlist != nil || !rule.ApplyToAdmins {
		t.Errorf("rule = %+v, %v", rule, err)
	}
	for _, bad := range []gitoperationslib.BranchProtection{{Pattern: "x", RequiredApprovals: 1}, {Pattern: "x", AllowDeletion: true},
		{Pattern: "x", MergeAllowlist: &gitoperationslib.Allowlist{Teams: []string{"t"}}}} {
		if err := checkBranchRule(bad); !errors.Is(err, gitoperationslib.ErrNotSupported) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}

func TestDiffs(t *testing.T) {
	var buf bytes.Buffer
	when := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	writePatchHeader(&buf, &gl.Commit{ID: "abc", Message: "Title\n\nBody", AuthorName: "A", AuthorEmail: "a@x", AuthoredDate: &when})
	writeUnified(&buf, []*gl.Diff{
		{OldPath: "f", NewPath: "f", AMode: "100644", BMode: "100644", Diff: "@@ -1 +1 @@\n-a\n+b"},
		{OldPath: "n", NewPath: "n", BMode: "100644", NewFile: true, Diff: "@@ -0,0 +1 @@\n+x\n"},
	})
	got := buf.String()
	for _, want := range []string{"From abc Mon Sep 17 00:00:00 2001\n", "Subject: [PATCH] Title\n\nBody\n---\n",
		"diff --git a/f b/f\n--- a/f\n+++ b/f\n@@ -1 +1 @@\n-a\n+b\n", "new file mode 100644\n--- /dev/null\n+++ b/n\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if n, err := gidNumber("gid://gitlab/Release/42"); err != nil || n != 42 {
		t.Errorf("gid = %d, %v", n, err)
	}
	if _, err := gidNumber("gid://gitlab/Release/x"); err == nil {
		t.Error("bad gid accepted")
	}
}

func TestLinks(t *testing.T) {
	c, _ := New("t")
	if a := c.convertLink(&gl.ReleaseLink{ID: 1, URL: "https://example.com/x"}); !a.External {
		t.Errorf("elsewhere = %+v", a)
	}
	inner := c.convertLink(&gl.ReleaseLink{ID: 2, URL: "https://gitlab.com/api/v4/projects/a%2Fb/packages/generic/release-assets/v1/x",
		DirectAssetURL: "https://gitlab.com/a/b/-/releases/v1/downloads/x"})
	if inner.External || inner.DownloadURL != "https://gitlab.com/a/b/-/releases/v1/downloads/x" {
		t.Errorf("uploaded = %+v", inner)
	}
	if got := c.packageFileURL("acme/platform", "backend", "v1/rc", "a b.tgz"); got !=
		"https://gitlab.com/api/v4/projects/acme%2Fplatform%2Fbackend/packages/generic/release-assets/v1%2Frc/a%20b.tgz" {
		t.Errorf("package URL = %s", got)
	}
}

// What GitLab lacks answers ErrNotSupported, without a request.
func TestUnsupported(t *testing.T) {
	c := fake(t, func(w http.ResponseWriter, r *http.Request) { t.Errorf("unexpected request %s", r.URL) })
	ctx := context.Background()
	for name, err := range map[string]error{
		"teams":     func() error { _, err := c.Teams().List(ctx, "acme", gitoperationslib.ListOptions{}); return err }(),
		"git hooks": func() error { _, err := c.GitHooks().List(ctx, "a", "b"); return err }(),
		"rename":    func() error { _, err := c.Branches().Rename(ctx, "a", "b", "x", "y"); return err }(),
		"draft release": func() error {
			_, err := c.Releases().Create(ctx, "a", "b", gitoperationslib.CreateReleaseOptions{TagName: "v1", Draft: true})
			return err
		}(),
		"user CI": c.CI().Secrets().Set(ctx, gitoperationslib.UserCI(), "X", "x"),
		"triage": func() error {
			_, err := c.Collaborators().Add(ctx, "a", "b", "u", gitoperationslib.CollaboratorTriage)
			return err
		}(),
		"deliveries": func() error {
			_, err := c.Webhooks().ListDeliveries(ctx, gitoperationslib.RepoHooks("a", "b"), 1, gitoperationslib.ListHookDeliveriesOptions{})
			return err
		}(),
		"review teams": c.PullRequests().RequestReviewers(ctx, "a", "b", 1, nil, []string{"t"}),
	} {
		if !errors.Is(err, gitoperationslib.ErrNotSupported) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}
