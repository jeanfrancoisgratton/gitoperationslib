// Package gitoperationslib wraps git forge operations behind a common set of
// interfaces. Forgejo is the primary backend; GitHub and Bitbucket Cloud are
// supported where their APIs overlap, and so is GitLab (gitlab.com and
// self-managed). Operations a backend cannot perform return an error matching
// ErrNotSupported.
//
// Create a client with forgejo.New, github.New, bitbucket.New or gitlab.New; the webhook
// sub-package receives and verifies deliveries, local reads a clone without
// the git client, and branchinfo combines both for detailed branch lists. See __docs/USAGE.md in the
// repository for the full guide.
package gitoperationslib
