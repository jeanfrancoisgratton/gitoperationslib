// Package gitlab is the GitLab backend, for gitlab.com and self-managed
// instances (REST API v4).
//
// Repository owners are namespaces: a user, or a group with its subgroups at
// any depth (acme/platform/backend is owned by acme/platform).
//
// Not implemented yet: every area answers ErrNotSupported and Capabilities is
// empty. The client exists so that callers can be wired to it ahead of the
// implementation.
package gitlab

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/jeanfrancoisgratton/gitoperationslib"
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

// WithRetry sets the retry policy; the default is
// gitoperationslib.DefaultRetryPolicy, and gitoperationslib.NoRetry disables
// retries.
func WithRetry(p gitoperationslib.RetryPolicy) Option { return func(cfg *config) { cfg.retry = p } }

// Client is a GitLab backend client.
type Client struct {
	token   string
	baseURL *url.URL
	cfg     config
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
	return &Client{token: token, baseURL: u, cfg: cfg}, nil
}

// Backend implements gitoperationslib.Client.
func (c *Client) Backend() gitoperationslib.Backend { return gitoperationslib.BackendGitLab }

// Capabilities implements gitoperationslib.Client: none yet.
func (c *Client) Capabilities() gitoperationslib.Capability { return 0 }

// BaseURL is the instance's web address the client was given, without a
// trailing slash.
func (c *Client) BaseURL() string { return c.baseURL.String() }

const notYet = "the GitLab backend is not implemented yet"

const b = gitoperationslib.BackendGitLab

func (c *Client) Repos() gitoperationslib.Repos { return unsupported.Repos{Backend: b, Reason: notYet} }
func (c *Client) Branches() gitoperationslib.Branches {
	return unsupported.Branches{Backend: b, Reason: notYet}
}
func (c *Client) Tags() gitoperationslib.Tags { return unsupported.Tags{Backend: b, Reason: notYet} }
func (c *Client) BranchProtections() gitoperationslib.BranchProtections {
	return unsupported.BranchProtections{Backend: b, Reason: notYet}
}
func (c *Client) TagProtections() gitoperationslib.TagProtections {
	return unsupported.TagProtections{Backend: b, Reason: notYet}
}
func (c *Client) Commits() gitoperationslib.Commits {
	return unsupported.Commits{Backend: b, Reason: notYet}
}
func (c *Client) Collaborators() gitoperationslib.Collaborators {
	return unsupported.Collaborators{Backend: b, Reason: notYet}
}
func (c *Client) Mirrors() gitoperationslib.Mirrors {
	return unsupported.Mirrors{Backend: b, Reason: notYet}
}
func (c *Client) GitHooks() gitoperationslib.GitHooks {
	return unsupported.GitHooks{Backend: b, Reason: "GitLab's API manages no server-side git hooks"}
}
func (c *Client) Webhooks() gitoperationslib.Webhooks {
	return unsupported.Webhooks{Backend: b, Reason: notYet}
}
func (c *Client) Releases() gitoperationslib.Releases {
	return unsupported.Releases{Backend: b, Reason: notYet}
}
func (c *Client) PullRequests() gitoperationslib.PullRequests {
	return unsupported.PullRequests{Backend: b, Reason: notYet}
}
func (c *Client) Issues() gitoperationslib.Issues {
	return unsupported.Issues{Backend: b, Reason: notYet}
}
func (c *Client) Labels() gitoperationslib.Labels {
	return unsupported.Labels{Backend: b, Reason: notYet}
}
func (c *Client) Milestones() gitoperationslib.Milestones {
	return unsupported.Milestones{Backend: b, Reason: notYet}
}
func (c *Client) CI() gitoperationslib.CI { return unsupported.CI{Backend: b, Reason: notYet} }
func (c *Client) Account() gitoperationslib.Account {
	return unsupported.Account{Backend: b, Reason: notYet}
}
func (c *Client) Users() gitoperationslib.Users { return unsupported.Users{Backend: b, Reason: notYet} }
func (c *Client) Orgs() gitoperationslib.Orgs   { return unsupported.Orgs{Backend: b, Reason: notYet} }
func (c *Client) Teams() gitoperationslib.Teams {
	return unsupported.Teams{Backend: b, Reason: "GitLab has no teams (groups and subgroups are not emulated as teams)"}
}
func (c *Client) Site() gitoperationslib.Site { return unsupported.Site{Backend: b, Reason: notYet} }
