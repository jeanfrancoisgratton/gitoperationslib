// Package gitlab is the GitLab backend, for gitlab.com and self-managed
// instances (REST API v4), built on gitlab.com/gitlab-org/api/client-go.
//
// Repository owners are namespaces: a user, or a group with its subgroups at
// any depth (acme/platform/backend is owned by acme/platform). Repositories
// are GitLab projects, pull requests are merge requests, organisations are
// groups and collaborators are project members.
//
// GitLab has no teams, no branch renaming and no server-side git hooks managed
// through the API: those return ErrNotSupported. Features of the paid tiers
// (approval rules, group webhooks, protected branches restricted to users…)
// are refused by the server when the instance or namespace lacks them; the
// library does not work around them.
//
// Issues and merge requests are numbered separately on GitLab: Issues()
// addresses issues only, and its label and comment methods do not reach merge
// requests.
package gitlab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go"

	"github.com/jeanfrancoisgratton/gitoperationslib"
	"github.com/jeanfrancoisgratton/gitoperationslib/internal/retry"
	"github.com/jeanfrancoisgratton/gitoperationslib/internal/unsupported"
)

// DefaultBaseURL is gitlab.com's.
const DefaultBaseURL = "https://gitlab.com"

// Option configures New.
type Option func(*config)

type config struct {
	httpClient *http.Client
	userAgent  string
	baseURL    string
	sudo       string
	retry      gitoperationslib.RetryPolicy
}

// WithHTTPClient sets the HTTP client (timeouts, proxies).
func WithHTTPClient(c *http.Client) Option { return func(cfg *config) { cfg.httpClient = c } }

// WithUserAgent sets the User-Agent header.
func WithUserAgent(ua string) Option { return func(cfg *config) { cfg.userAgent = ua } }

// WithBaseURL points the client at a self-managed instance: its web address,
// with its relative root if it has one (https://host/gitlab), not the API's.
// The default is DefaultBaseURL.
func WithBaseURL(u string) Option { return func(cfg *config) { cfg.baseURL = u } }

// WithSudo makes every request as another user (a username or a numeric ID).
// It takes an administrator's token with the sudo scope, on a self-managed
// instance.
func WithSudo(user string) Option { return func(cfg *config) { cfg.sudo = user } }

// WithRetry sets the retry policy; the default is
// gitoperationslib.DefaultRetryPolicy, and gitoperationslib.NoRetry disables
// retries.
func WithRetry(p gitoperationslib.RetryPolicy) Option { return func(cfg *config) { cfg.retry = p } }

// Client is a GitLab backend client.
type Client struct {
	gl      *gl.Client
	http    *http.Client // with retries, without credentials
	token   string
	baseURL *url.URL // the instance's web address

	mu sync.Mutex
	me *gl.User // authenticated user, cached by currentUser
}

var _ gitoperationslib.Client = (*Client)(nil)

// New returns a GitLab client authenticated with a personal, group or project
// access token (scope api); an empty token means anonymous access. No request
// is made.
func New(token string, opts ...Option) (*Client, error) {
	cfg := config{userAgent: "gitoperationslib", baseURL: DefaultBaseURL, retry: gitoperationslib.DefaultRetryPolicy}
	for _, opt := range opts {
		opt(&cfg)
	}
	u, err := url.Parse(strings.TrimRight(cfg.baseURL, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("gitlab: invalid base URL %q", cfg.baseURL)
	}
	plain := retry.Wrap(cfg.httpClient, cfg.retry)
	glOpts := []gl.ClientOptionFunc{
		gl.WithBaseURL(u.String() + "/api/v4/"),
		gl.WithHTTPClient(plain),
		gl.WithoutRetries(), // retries are retry.Wrap's, as on the other backends
		gl.WithUserAgent(cfg.userAgent),
		gl.WithURLWarningLogger(slog.New(slog.DiscardHandler)),
	}
	if cfg.sudo != "" {
		glOpts = append(glOpts, gl.WithRequestOptions(gl.WithSudo(cfg.sudo)))
	}
	c, err := gl.NewClient(token, glOpts...)
	if err != nil {
		return nil, fmt.Errorf("gitlab: %w", err)
	}
	return &Client{gl: c, http: plain, token: token, baseURL: u}, nil
}

// Backend implements gitoperationslib.Client.
func (c *Client) Backend() gitoperationslib.Backend { return gitoperationslib.BackendGitLab }

// Capabilities implements gitoperationslib.Client.
func (c *Client) Capabilities() gitoperationslib.Capability {
	return gitoperationslib.CapRepos | gitoperationslib.CapBranches | gitoperationslib.CapTags |
		gitoperationslib.CapBranchProtection | gitoperationslib.CapTagProtection |
		gitoperationslib.CapPullRequests | gitoperationslib.CapPRContents | gitoperationslib.CapReviewComments |
		gitoperationslib.CapIssues | gitoperationslib.CapLabelsByID | gitoperationslib.CapIssueLocks |
		gitoperationslib.CapOrgLabels | gitoperationslib.CapReleases | gitoperationslib.CapWebhooks |
		gitoperationslib.CapCollaborators | gitoperationslib.CapSecrets | gitoperationslib.CapCIEnvironments |
		gitoperationslib.CapCommits | gitoperationslib.CapCommitDiffs | gitoperationslib.CapCommitStatuses |
		gitoperationslib.CapExternalAssets
}

// BaseURL is the instance's web address the client was given, without a
// trailing slash.
func (c *Client) BaseURL() string { return c.baseURL.String() }

// Version returns the server's GitLab version, such as "18.7.0-ee".
func (c *Client) Version(ctx context.Context) (string, error) {
	v, _, err := c.gl.Version.GetVersion(ctxOpt(ctx))
	if err != nil {
		return "", convertError(err)
	}
	return v.Version, nil
}

const b = gitoperationslib.BackendGitLab

// Why some areas answer ErrNotSupported.
const (
	noTeams    = "GitLab has no teams (subgroups are not emulated as teams)"
	noGitHooks = "GitLab's API manages no server-side git hooks"
	notYet     = "not implemented for GitLab yet"
)

func (c *Client) Mirrors() gitoperationslib.Mirrors {
	return unsupported.Mirrors{Backend: b, Reason: notYet}
}
func (c *Client) GitHooks() gitoperationslib.GitHooks {
	return unsupported.GitHooks{Backend: b, Reason: noGitHooks}
}
func (c *Client) Account() gitoperationslib.Account {
	return unsupported.Account{Backend: b, Reason: notYet}
}
func (c *Client) Teams() gitoperationslib.Teams {
	return unsupported.Teams{Backend: b, Reason: noTeams}
}
func (c *Client) Site() gitoperationslib.Site { return unsupported.Site{Backend: b, Reason: notYet} }

// pid is a project's path, which the API takes in place of its ID.
func pid(owner, repo string) string { return owner + "/" + repo }

// splitPath splits a project's full path into its namespace and name.
func splitPath(full string) (owner, name string) {
	if i := strings.LastIndex(full, "/"); i >= 0 {
		return full[:i], full[i+1:]
	}
	return "", full
}

func listOpts(o gitoperationslib.ListOptions) gl.ListOptions {
	return gl.ListOptions{Page: int64(o.Page), PerPage: int64(o.PerPage)}
}

func page[T any](items []T, resp *gl.Response) gitoperationslib.Page[T] {
	if items == nil {
		items = []T{}
	}
	next := 0
	if resp != nil {
		next = int(resp.NextPage)
	}
	return gitoperationslib.Page[T]{Items: items, NextPage: next}
}

// all fetches every page of a list.
func all[T any](fetch func(gl.ListOptions) ([]T, *gl.Response, error)) ([]T, error) {
	var out []T
	o := gl.ListOptions{PerPage: 100}
	for {
		items, resp, err := fetch(o)
		if err != nil {
			return nil, convertError(err)
		}
		out = append(out, items...)
		if resp == nil || resp.NextPage == 0 {
			return out, nil
		}
		o.Page = resp.NextPage
	}
}

func ctxOpt(ctx context.Context) gl.RequestOptionFunc { return gl.WithContext(ctx) }

func notSupported(op, reason string) error { return gitoperationslib.NotSupported(b, op, reason) }

func timeOf(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}

func login(u *gl.BasicUser) string {
	if u == nil {
		return ""
	}
	return u.Username
}

func sorted(s []string) []string {
	if s == nil {
		return []string{}
	}
	sort.Strings(s)
	return s
}

// currentUser returns the authenticated user, fetching it once.
func (c *Client) currentUser(ctx context.Context) (*gl.User, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.me != nil {
		return c.me, nil
	}
	u, _, err := c.gl.Users.CurrentUser(ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	c.me = u
	return u, nil
}

// userID finds a user's numeric ID from their username.
func (c *Client) userID(ctx context.Context, username string) (int64, error) {
	users, _, err := c.gl.Users.ListUsers(&gl.ListUsersOptions{Username: gl.Ptr(username)}, ctxOpt(ctx))
	if err != nil {
		return 0, convertError(err)
	}
	for _, u := range users {
		if strings.EqualFold(u.Username, username) {
			return u.ID, nil
		}
	}
	return 0, notFound("user " + username)
}

func (c *Client) userIDs(ctx context.Context, usernames []string) ([]int64, error) {
	ids := make([]int64, 0, len(usernames))
	for _, u := range usernames {
		id, err := c.userID(ctx, u)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func notFound(what string) error {
	return &gitoperationslib.APIError{Backend: b, StatusCode: http.StatusNotFound, Message: what + " not found"}
}

// convertError turns the SDK's error responses into *gitoperationslib.APIError,
// recognising the refusals the root package names. Other errors (network,
// context) are returned unchanged.
func convertError(err error) error {
	if err == nil {
		return nil
	}
	var respErr *gl.ErrorResponse
	if !errors.As(err, &respErr) || respErr.Response == nil {
		if errors.Is(err, gl.ErrNotFound) {
			// The SDK drops the body of a 404, and GitLab's message with it
			return &gitoperationslib.APIError{Backend: b, StatusCode: http.StatusNotFound, Message: "404 Not Found"}
		}
		return err
	}
	apiErr := &gitoperationslib.APIError{Backend: b, StatusCode: respErr.Response.StatusCode}
	apiErr.Message, apiErr.Details = errorMessage(respErr.Body)
	apiErr.RetryAt, _ = retry.RetryAt(respErr.Response.Header, time.Now())
	apiErr.Err = refusal(apiErr)
	return apiErr
}

// errorMessage reads GitLab's error bodies: {"message": "..."}, {"message":
// {"field": ["..."]}}, {"message": ["..."]} or {"error": "..."}.
func errorMessage(body []byte) (string, []string) {
	var e struct {
		Message any    `json:"message"`
		Error   string `json:"error"`
		Desc    string `json:"error_description"`
	}
	if json.Unmarshal(body, &e) != nil {
		return strings.TrimSpace(string(body)), nil
	}
	switch m := e.Message.(type) {
	case string:
		return m, nil
	case []any:
		parts := make([]string, len(m))
		for i, v := range m {
			parts[i] = fmt.Sprint(v)
		}
		return strings.Join(parts, "; "), nil
	case map[string]any:
		var details []string
		for k, v := range m {
			if vv, ok := v.([]any); ok {
				for _, x := range vv {
					details = append(details, k+" "+fmt.Sprint(x))
				}
				continue
			}
			details = append(details, k+" "+fmt.Sprint(v))
		}
		sort.Strings(details)
		return "validation failed", details
	}
	if e.Desc != "" {
		return e.Error + ": " + e.Desc, nil
	}
	return e.Error, nil
}

// refusal recognises the errors the root package names.
func refusal(e *gitoperationslib.APIError) error {
	text := strings.ToLower(e.Message + " " + strings.Join(e.Details, " "))
	switch {
	case (e.StatusCode == http.StatusConflict || e.StatusCode == http.StatusBadRequest) &&
		(strings.Contains(text, "already exists") || strings.Contains(text, "has already been taken") ||
			strings.Contains(text, "already being used")):
		return gitoperationslib.ErrNameTaken
	case strings.Contains(text, "protected branch"):
		return gitoperationslib.ErrBranchProtected
	}
	return nil
}

func itoa(n int) string { return strconv.Itoa(n) }
