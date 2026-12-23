package gitlab

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go"

	"github.com/jeanfrancoisgratton/gitoperationslib"
)

// Webhooks are project hooks, or group hooks for an organisation scope. GitLab subscribes by flags, which the library's events map to:
//
//	push          push_events
//	create/delete tag_push_events (tags; branches come with push events)
//	issues        issues_events
//	issue_comment note_events
//	pull_request  merge_requests_events
//	pull_request_review merge_requests_events (approvals come with them)
//	release       releases_events
//	wiki          wiki_page_events
//	workflow_run  pipeline_events
//	workflow_job  job_events
//
// GitLab's own flag names ("deployment_events", "confidential_note_events"…)
// are taken as they are. Forks and repository events have no flag: they
// return ErrNotSupported. A webhook with merge request events reads back with
// both pull_request and pull_request_review.
//
// GitLab does not sign deliveries: the secret is sent back as is, in the
// X-Gitlab-Token header (see the webhook package). Payloads are always JSON,
// there is no type but GitLab's own, and a webhook cannot be turned off (GitLab
// disables failing ones by itself, which Active reports). AuthorizationHeader
// is a custom header; BranchFilter applies to push events, as a wildcard.
type webhooks struct{ c *Client }

// Webhooks implements gitoperationslib.Client.
func (c *Client) Webhooks() gitoperationslib.Webhooks { return webhooks{c} }

// hookFlags are GitLab's subscription flags, project's then group's.
var (
	projectHookFlags = []string{"push_events", "tag_push_events", "issues_events", "confidential_issues_events",
		"merge_requests_events", "note_events", "confidential_note_events", "job_events", "pipeline_events",
		"wiki_page_events", "deployment_events", "releases_events", "milestone_events", "feature_flag_events",
		"emoji_events", "resource_access_token_events", "vulnerability_events"}
	groupHookFlags = append(slices.Clone(projectHookFlags), "member_events", "project_events", "subgroup_events")
)

// eventFlags maps the library's events to GitLab's flags.
var eventFlags = map[gitoperationslib.HookEvent][]string{
	gitoperationslib.HookEventPush:              {"push_events"},
	gitoperationslib.HookEventCreate:            {"tag_push_events"},
	gitoperationslib.HookEventDelete:            {"tag_push_events"},
	gitoperationslib.HookEventIssues:            {"issues_events"},
	gitoperationslib.HookEventIssueComment:      {"note_events"},
	gitoperationslib.HookEventPullRequest:       {"merge_requests_events"},
	gitoperationslib.HookEventPullRequestReview: {"merge_requests_events"},
	gitoperationslib.HookEventRelease:           {"releases_events"},
	gitoperationslib.HookEventWiki:              {"wiki_page_events"},
	gitoperationslib.HookEventWorkflowRun:       {"pipeline_events"},
	gitoperationslib.HookEventWorkflowJob:       {"job_events"},
}

// flagEvents maps GitLab's flags back.
var flagEvents = map[string][]gitoperationslib.HookEvent{
	"push_events":           {gitoperationslib.HookEventPush},
	"tag_push_events":       {gitoperationslib.HookEventCreate, gitoperationslib.HookEventDelete},
	"issues_events":         {gitoperationslib.HookEventIssues},
	"note_events":           {gitoperationslib.HookEventIssueComment},
	"merge_requests_events": {gitoperationslib.HookEventPullRequest, gitoperationslib.HookEventPullRequestReview},
	"releases_events":       {gitoperationslib.HookEventRelease},
	"wiki_page_events":      {gitoperationslib.HookEventWiki},
	"pipeline_events":       {gitoperationslib.HookEventWorkflowRun},
	"job_events":            {gitoperationslib.HookEventWorkflowJob},
}

func hooksPath(scope gitoperationslib.HookScope) string {
	if scope.Repo == "" {
		return "groups/" + url.PathEscape(scope.Owner) + "/hooks"
	}
	return "projects/" + url.PathEscape(pid(scope.Owner, scope.Repo)) + "/hooks"
}

func flagsOf(scope gitoperationslib.HookScope) []string {
	if scope.Repo == "" {
		return groupHookFlags
	}
	return projectHookFlags
}

// call sends a request through the SDK's client to an API path.
func (c *Client) call(ctx context.Context, method, path string, body, out any) (*gl.Response, error) {
	req, err := c.gl.NewRequest(method, path, body, []gl.RequestOptionFunc{ctxOpt(ctx)})
	if err != nil {
		return nil, err
	}
	resp, err := c.gl.Do(req, out)
	return resp, convertError(err)
}

func (r webhooks) List(ctx context.Context, scope gitoperationslib.HookScope, opts gitoperationslib.ListOptions) (gitoperationslib.Page[gitoperationslib.Webhook], error) {
	var hooks []map[string]any
	lo := listOpts(opts) // a GET's options are its query
	resp, err := r.c.call(ctx, http.MethodGet, hooksPath(scope), &lo, &hooks)
	if err != nil {
		return gitoperationslib.Page[gitoperationslib.Webhook]{}, err
	}
	out := make([]gitoperationslib.Webhook, len(hooks))
	for i, h := range hooks {
		out[i] = convertHook(h, flagsOf(scope))
	}
	return page(out, resp), nil
}

func (r webhooks) Get(ctx context.Context, scope gitoperationslib.HookScope, id int64) (*gitoperationslib.Webhook, error) {
	var h map[string]any
	if _, err := r.c.call(ctx, http.MethodGet, hooksPath(scope)+"/"+strconv.FormatInt(id, 10), nil, &h); err != nil {
		return nil, err
	}
	out := convertHook(h, flagsOf(scope))
	return &out, nil
}

func (r webhooks) Create(ctx context.Context, scope gitoperationslib.HookScope, opts gitoperationslib.CreateWebhookOptions) (*gitoperationslib.Webhook, error) {
	switch {
	case opts.Type != "":
		return nil, notSupported("webhooks.create", "GitLab webhooks have no type")
	case opts.ContentType == gitoperationslib.HookContentForm:
		return nil, notSupported("webhooks.create", "GitLab sends JSON only")
	case opts.Active != nil && !*opts.Active:
		return nil, notSupported("webhooks.create", "a GitLab webhook cannot be turned off")
	case opts.Slack != nil:
		return nil, notSupported("webhooks.create", "Slack settings are Forgejo's")
	}
	body := map[string]any{"url": opts.URL, "enable_ssl_verification": !opts.InsecureSSL}
	if err := setHookEvents(body, opts.Events, flagsOf(scope)); err != nil {
		return nil, err
	}
	if opts.Secret != "" {
		body["token"] = opts.Secret
	}
	if opts.BranchFilter != "" {
		body["push_events_branch_filter"] = opts.BranchFilter
		body["branch_filter_strategy"] = "wildcard"
	}
	if opts.AuthorizationHeader != "" {
		body["custom_headers"] = []map[string]string{{"key": "Authorization", "value": opts.AuthorizationHeader}}
	}
	var h map[string]any
	if _, err := r.c.call(ctx, http.MethodPost, hooksPath(scope), body, &h); err != nil {
		return nil, err
	}
	out := convertHook(h, flagsOf(scope))
	return &out, nil
}

// Edit changes a webhook. GitLab replaces it whole, so Edit reads it first and
// sends it back with the changes: a change made in between is overwritten. An
// empty AuthorizationHeader removes it.
func (r webhooks) Edit(ctx context.Context, scope gitoperationslib.HookScope, id int64, opts gitoperationslib.EditWebhookOptions) (*gitoperationslib.Webhook, error) {
	switch {
	case opts.ContentType != nil && *opts.ContentType == gitoperationslib.HookContentForm:
		return nil, notSupported("webhooks.edit", "GitLab sends JSON only")
	case opts.Active != nil && !*opts.Active:
		return nil, notSupported("webhooks.edit", "a GitLab webhook cannot be turned off")
	case opts.Slack != nil:
		return nil, notSupported("webhooks.edit", "Slack settings are Forgejo's")
	}
	path := hooksPath(scope) + "/" + strconv.FormatInt(id, 10)
	var cur map[string]any
	if _, err := r.c.call(ctx, http.MethodGet, path, nil, &cur); err != nil {
		return nil, err
	}
	body := map[string]any{"url": cur["url"]}
	for _, f := range flagsOf(scope) {
		if v, ok := cur[f]; ok {
			body[f] = v
		}
	}
	for _, k := range []string{"enable_ssl_verification", "push_events_branch_filter", "branch_filter_strategy"} {
		if v, ok := cur[k]; ok && v != nil {
			body[k] = v
		}
	}
	if opts.URL != nil {
		body["url"] = *opts.URL
	}
	if opts.Events != nil {
		for _, f := range flagsOf(scope) {
			body[f] = false
		}
		if err := setHookEvents(body, opts.Events, flagsOf(scope)); err != nil {
			return nil, err
		}
	}
	if opts.Secret != nil {
		body["token"] = *opts.Secret
	}
	if opts.BranchFilter != nil {
		body["push_events_branch_filter"] = *opts.BranchFilter
		body["branch_filter_strategy"] = "wildcard"
	}
	if opts.InsecureSSL != nil {
		body["enable_ssl_verification"] = !*opts.InsecureSSL
	}
	var h map[string]any
	if _, err := r.c.call(ctx, http.MethodPut, path, body, &h); err != nil {
		return nil, err
	}
	if opts.AuthorizationHeader != nil {
		hdr := path + "/custom_headers/Authorization"
		var err error
		if *opts.AuthorizationHeader == "" {
			_, err = r.c.call(ctx, http.MethodDelete, hdr, nil, nil)
			if gitoperationslib.IsNotFound(err) {
				err = nil
			}
		} else {
			_, err = r.c.call(ctx, http.MethodPut, hdr, map[string]string{"value": *opts.AuthorizationHeader}, nil)
		}
		if err != nil {
			return nil, err
		}
		return r.Get(ctx, scope, id)
	}
	out := convertHook(h, flagsOf(scope))
	return &out, nil
}

func (r webhooks) Delete(ctx context.Context, scope gitoperationslib.HookScope, id int64) error {
	_, err := r.c.call(ctx, http.MethodDelete, hooksPath(scope)+"/"+strconv.FormatInt(id, 10), nil, nil)
	return err
}

// Ping asks GitLab for a test push event. GitLab sends it at once, and answers
// HTTP 422 with the target's response when the target answered an error: that
// is a delivery, and no error here. GitLab's own refusals (a blocked URL, a
// webhook it disabled, a project without commits) are errors.
func (r webhooks) Ping(ctx context.Context, scope gitoperationslib.HookScope, id int64) error {
	_, err := r.c.call(ctx, http.MethodPost, hooksPath(scope)+"/"+strconv.FormatInt(id, 10)+"/test/push_events", nil, nil)
	var apiErr *gitoperationslib.APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusUnprocessableEntity && !gitlabRefusal(apiErr.Message) {
		return nil
	}
	return err
}

// gitlabRefusal tells GitLab's own reasons not to deliver a test event from a
// target's answer it relays.
func gitlabRefusal(msg string) bool {
	msg = strings.ToLower(msg)
	for _, s := range []string{"url is blocked", "hook execution failed", "not executable", "at least one commit", "too many requests"} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

func (r webhooks) ListDeliveries(context.Context, gitoperationslib.HookScope, int64, gitoperationslib.ListHookDeliveriesOptions) (gitoperationslib.HookDeliveryPage, error) {
	return gitoperationslib.HookDeliveryPage{}, notSupported("webhooks.list_deliveries", "the delivery history is GitHub's")
}

func (r webhooks) GetDelivery(context.Context, gitoperationslib.HookScope, int64, int64) (*gitoperationslib.HookDelivery, error) {
	return nil, notSupported("webhooks.get_delivery", "the delivery history is GitHub's")
}

func (r webhooks) Redeliver(context.Context, gitoperationslib.HookScope, int64, int64) error {
	return notSupported("webhooks.redeliver", "the delivery history is GitHub's")
}

// setHookEvents turns the events on in a hook's body.
func setHookEvents(body map[string]any, events []gitoperationslib.HookEvent, flags []string) error {
	if len(events) == 0 {
		return &gitoperationslib.APIError{Backend: b, StatusCode: http.StatusUnprocessableEntity, Message: "at least one event is required"}
	}
	for _, ev := range events {
		switch fs, ok := eventFlags[ev]; {
		case ev == gitoperationslib.HookEventAll:
			for _, f := range flags {
				body[f] = true
			}
		case ok:
			for _, f := range fs {
				body[f] = true
			}
		case slices.Contains(flags, string(ev)):
			body[string(ev)] = true
		default:
			return notSupported("webhooks.events", "GitLab has no webhook event "+string(ev))
		}
	}
	return nil
}

func convertHook(h map[string]any, flags []string) gitoperationslib.Webhook {
	str := func(k string) string { s, _ := h[k].(string); return s }
	boolean := func(k string) bool { v, _ := h[k].(bool); return v }
	w := gitoperationslib.Webhook{
		URL: str("url"), ContentType: gitoperationslib.HookContentJSON, Events: []gitoperationslib.HookEvent{},
		BranchFilter: str("push_events_branch_filter"), InsecureSSL: !boolean("enable_ssl_verification"),
		Active: str("alert_status") == "" || str("alert_status") == "executable",
	}
	if id, ok := h["id"].(float64); ok {
		w.ID = int64(id)
	}
	if t, err := time.Parse(time.RFC3339, str("created_at")); err == nil {
		w.CreatedAt = t
	}
	if hdrs, ok := h["custom_headers"].([]any); ok {
		for _, hd := range hdrs {
			if m, ok := hd.(map[string]any); ok && m["key"] == "Authorization" {
				w.HasAuthorizationHeader = true
			}
		}
	}
	for _, f := range flags {
		if !boolean(f) {
			continue
		}
		if evs, ok := flagEvents[f]; ok {
			for _, ev := range evs {
				if !slices.Contains(w.Events, ev) {
					w.Events = append(w.Events, ev)
				}
			}
		} else {
			w.Events = append(w.Events, gitoperationslib.HookEvent(f))
		}
	}
	return w
}
