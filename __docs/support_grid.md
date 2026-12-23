# Support grid

Support level of every feature, per backend, as of 2026-11-05 (GitLab: 2026-12-23). Backed by the integration checks run against Forgejo 15.0.2 (and the disposable 15.0.11 container for the admin, account, token and CI checks), github.com, Bitbucket Cloud and gitlab.com unless marked †.

| Mark | Meaning |
|---|---|
| ✅ | Supported |
| ⚠️ | Supported with a caveat (see the note) |
| ❌ | Not available on this forge: the call returns `ErrNotSupported` |
| — | Does not apply |
| † | Covered by unit tests only (not exercised against the live service) |

Backends: **Forgejo** (≥ 15.0.0, primary), **GitHub** (github.com, GitHub Enterprise Server via `WithEnterpriseURL`), **Bitbucket** (Bitbucket Cloud, REST 2.0), **GitLab** (gitlab.com and self-managed, REST v4; free tier tested). The detailed tables below cover the first three; GitLab's details are in [their own section](#gitlab).

## Summary

| Area | Forgejo | GitHub | Bitbucket | GitLab |
|---|---|---|---|---|
| Repositories | ✅ | ✅ | ✅ owner = workspace | ✅ owner = namespace, nested groups |
| Branches and tags | ✅ | ✅ | ✅ no branch rename | ✅ no branch rename |
| Branch protection | ✅ protection rules | ✅ rulesets (free plans: public repositories) | ✅ branch restrictions | ⚠️ protected branches: who pushes and merges, force push; approvals and checks are elsewhere |
| Tag protection | ✅ | ✅ rulesets | ❌ | ⚠️ nobody or listed users (paid); roles read as an empty allowlist |
| Releases and assets | ✅ plus external assets | ✅ | ❌ | ⚠️ no drafts, no prereleases; assets are links, uploads go to the package registry |
| Pull requests and reviews | ✅ | ✅ drafts and auto-merge via GraphQL | ✅ no reopening, no auto-merge | ⚠️ merge requests; the project's merge method or squash; no "request changes" |
| Issues, labels, milestones, comments | ✅ | ✅ | ❌ issue tracker retired by Atlassian | ⚠️ issues numbered apart from merge requests; group labels |
| Webhooks (repository, organisation/workspace) | ✅ | ✅ | ✅ | ✅ project and group hooks |
| Receiving and verifying deliveries | ✅ | ✅ | ⚠️ from documentation, not yet checked against live deliveries | ⚠️ from documentation (secret token, not a signature) |
| Reading users, organisations, teams (`Users()`, `Orgs()`, `Teams()`) | ✅ | ✅ | ⚠️ the authenticated user (`Me`) only | ⚠️ `Me`, `Get` and group labels only |
| Managing users, organisations, teams (`Admin`) | ✅ | — | — | ❌ not yet (self-managed, Phase 2) |
| CI secrets and variables (`CI`) | ✅ | ✅ | ✅ | ⚠️ secrets are masked and hidden variables (17.4+, maskable values only) |
| CI workflow runs (`WorkflowRuns`, `WorkflowArtifacts`) | ⚠️ grows by version, 15 to 17 | ✅ | ❌ not yet | ❌ not yet (pipelines, Phase 2) |
| CI runners (`Runners`) | ✅ | ✅ single-use registration | ❌ | ❌ not yet |
| A commit's CI state (`CommitStatuses`) | ✅ | ✅ statuses and check runs | ✅ | ✅ external statuses |
| Commit history and changed files (`Commits()`) | ⚠️ no per-file line counts, no renames, no date filter | ✅ | ⚠️ no date filter | ⚠️ no author filter; patch format rebuilt from the API |
| Own account: e-mail addresses, SSH and GPG keys, profile, tokens (`Account`) | ✅ | ✅ no avatar, no tokens | ⚠️ e-mail addresses read-only, no profile, no tokens | ❌ not yet |
| Collaborators (`Collaborators`) | ✅ | ⚠️ new collaborators are usually invited | ✅ | ✅ project members (read = Reporter, write = Developer, admin = Maintainer) |
| Push mirrors and mirror sync (`Mirrors`) | ✅ | ❌ | ❌ | ❌ not yet |

## Connecting

| Feature | Forgejo | GitHub | Bitbucket | GitLab |
|---|---|---|---|---|
| Token authentication | ✅ `Authorization: token` | ✅ bearer | ✅ bearer (access tokens); Atlassian API tokens through basic auth with the account e-mail (`APIToken`) | ✅ personal, group or project access token (scope `api`) |
| Username + password / app password | ✅ | ❌ (GitHub removed it) | ✅ | ❌ |
| Two-factor code with basic auth (`BasicAuthOTP`, `BasicAuthOTPFunc`) | ✅ | — | — | — |
| Acting as another user (`WithSudo`, site admins) | ✅ | ❌ | ❌ | ✅† `WithSudo` (administrator token with the sudo scope) |
| Anonymous access | ✅ | ✅ | ✅ | ✅ |
| Self-hosted instances | ✅ any base URL | ✅ GitHub Enterprise Server | ❌ Cloud only (Data Center is a different API) | ✅ any base URL, relative root included |
| Server version check | ✅ refuses < 15.0.0 | — | — | ❌ not yet |
| Custom HTTP client, user agent | ✅ | ✅ | ✅ | ✅ |
| Retries on transient errors (`WithRetry`) | ✅ also the 405 on a merge during checks | ✅† also the 409 after `AutoInit` | ✅† | ✅ |
| Rate-limit reset as data (`APIError.RetryAt`) | ✅ `Retry-After` (Forgejo sends no rate-limit headers) | ✅† | ✅† `Retry-After` | ✅† `Retry-After` |

## Repositories

| Feature | Forgejo | GitHub | Bitbucket |
|---|---|---|---|
| Get, delete | ✅ | ✅ | ✅ |
| List an owner's repositories | ✅ | ✅ | ✅ |
| List every accessible repository (`owner` empty) | ✅ | ✅ | ⚠️ lists each workspace; one page when there are several |
| Create in the user's namespace | ✅ | ✅ | ⚠️ `Owner` empty = the user's only workspace |
| Create in an organisation / workspace | ✅ | ✅ | ✅ (workspace's default project) |
| Create for another user | ✅ site admins | ❌ | — |
| Public / private | ✅ | ✅ | ✅ |
| `internal` visibility | ❌ | ✅ | ❌ |
| `AutoInit` (initial commit) | ✅ | ✅ | ⚠️ commits a `README.md` |
| Default branch on create | ✅ | ❌ (set it with `Edit`) | ⚠️ with `AutoInit` only |
| Gitignore templates | ✅ several | ⚠️ one | ❌ |
| License template | ✅ | ✅ | ❌ |
| Template repository flag | ✅ | ✅ | ❌ |
| Rename | ✅ | ✅ | ⚠️ the slug (and URLs) change |
| Edit description, website, visibility, default branch | ✅ | ✅ | ✅ |
| Archive | ✅ | ✅ | ❌ |
| `Repo.Empty` | ✅ | ❌ always false | ❌ always false |
| `Repo.ID` | ✅ | ✅ | ❌ always 0 (Bitbucket uses UUIDs) |
| Features: report, set on create and edit (`RepoFeatures`) | ✅ Actions, issues, wiki, pull requests, projects, releases, packages | ✅ Actions, issues, wiki, pull requests, projects, discussions; Actions reported by `Get` only | ❌ |
| Merge settings: allowed methods, delete branch after merge (`MergeSettings`) | ✅ also the default method, rebase-merge, fast-forward only, rebase update | ✅ also auto-merge, update branch; reported by `Get` only | ❌ |
| Issue tracker and wiki settings (`IssueTrackerSettings`, `WikiSettings`) | ✅ time tracking, dependencies, external tracker and wiki, editable by all | ❌ | ❌ |
| Actions settings (`ActionsSettings`) | ❌ | ✅ allowed actions, token permission, approving pull requests; reported by `Get` only | ❌ |

## Branches and tags

| Feature | Forgejo | GitHub | Bitbucket |
|---|---|---|---|
| List branches (default branch flagged) | ✅ | ✅ | ✅ |
| Get, delete a branch | ✅ | ✅ | ✅ |
| Create a branch from a branch, tag or commit | ✅ | ✅ | ✅ |
| Rename a branch | ✅ | ✅ | ❌ |
| `Branch.Protected` reported | ✅ | ✅ | ❌ always false |
| `Branch.LastCommit` (message, author, date) | ✅ | ⚠️ `Get` only | ✅ |
| Compare two refs (ahead / behind) | ✅ two requests | ✅ | ⚠️ counts the commits, 100 per request |
| Lightweight tags | ✅ | ✅ | ⚠️ Bitbucket always annotates; its generated message reads back as empty |
| Annotated tags | ✅ | ✅ | ✅ |
| List, get, delete tags | ✅ | ✅ | ✅ |
| Tag annotation in `List` | ✅ | ⚠️ `Get` only | ✅ |
| Tag archive URLs | ✅ | ✅ | ✅ |
| Change the default branch | ✅ `Repos().Edit` | ✅ `Repos().Edit` | ✅ `Repos().Edit` |
| A commit's CI state (`CommitStatuses`) | ✅ Forgejo Actions reports statuses; warnings | ✅ commit statuses and check runs (Actions) | ✅ build statuses (Pipelines) |
| Set a commit status | ✅ | ✅ not check runs | ✅ target URL required |
| Detailed branch list (`branchinfo`): ahead/behind and merged, last commit, open pull requests, CI state | ✅ | ✅ last commit one request per branch | ✅ |
| Branch it was created from | the clone's reflogs (`local`), or a guess from either side's history | same | same |

The `local` package reads any clone, whatever its forge: branches, upstreams, worktrees, remotes, commits, ahead/behind,
merge bases, and reflogs. Checked against the git client on clones of up to 72,000 commits.

## Branch protection

| Feature | Forgejo | GitHub | Bitbucket |
|---|---|---|---|
| Implemented as | protection rules | repository rulesets | branch restrictions (one per setting) |
| Availability | all plans | public repositories on free plans | free plan (some settings Premium) |
| List, get, create, update, delete by pattern | ✅ | ✅ | ⚠️ `Update` is not atomic (delete, then recreate) |
| Glob patterns (`release/*`) | ✅ | ✅ | ✅ |
| Required approvals | ✅ | ✅ | ✅ |
| Dismiss stale approvals | ✅ | ✅ | ⚠️ Premium plans |
| Named required status checks | ✅ | ✅ | ❌ (Bitbucket only counts passing builds) |
| Require up-to-date branch | ✅ | ⚠️ with status checks only | ❌ |
| Require signed commits | ✅ | ✅ | ❌ |
| Require linear history | ❌ | ✅ | ❌ |
| Require conversation resolution | ❌ | ✅ | ❌ |
| Block deletion and force pushes (default) | ✅ | ✅ | ✅ |
| Allow deletion / force pushes | ❌ | ✅ | ✅ |
| Push allowlist: users | ✅ | ❌ | ✅ |
| Push allowlist: teams | ✅ | ⚠️ organisation teams; they bypass the whole ruleset | ⚠️† groups |
| Merge allowlist | ✅ | ❌ | ✅ |
| Approvals allowlist | ✅ | ❌ | ❌ |
| Block on rejected reviews / official review requests | ✅ | ❌ | ❌ |
| Protected / unprotected file patterns | ✅ | ❌ | ❌ |
| `ApplyToAdmins` | ✅ | ✅ (admin-role bypass when false) | ⚠️ no equivalent: ignored, reported true |
| Deleting a protected branch is refused (`ErrBranchProtected`) | ✅ HTTP 403 | ✅ HTTP 422 | ✅ HTTP 500, confirmed against the branch restrictions |

## Tag protection

| Feature | Forgejo | GitHub | Bitbucket |
|---|---|---|---|
| List, get, create, update, delete by pattern | ✅ | ✅ (tag rulesets) | ❌ |
| Allowlist: users | ✅ | ❌ | — |
| Allowlist: teams | ✅ | ✅ organisation teams | — |
| Empty allowlist | ❌ (at least one entry required) | ✅ blocks everyone, admins included | — |
| Protected tag creation is refused | ⚠️ allowlisted users may | ✅ | — |

## Releases and assets

| Feature | Forgejo | GitHub | Bitbucket |
|---|---|---|---|
| List, get, get by tag, latest | ✅ | ✅ | ❌ |
| Create (tag created on publish), edit, delete (tag kept) | ✅ | ✅ | ❌ |
| Drafts, prereleases | ✅ | ✅ | ❌ |
| Generated release notes | ❌ | ✅ | ❌ |
| "Make latest" flag | ❌ | ✅ | ❌ |
| Hide source archive links | ✅ | ❌ | ❌ |
| Upload assets (streamed, any `io.Reader`) | ✅ | ✅ | ❌ |
| List, get, rename, delete assets | ✅ | ✅ | ❌ |
| Download assets (streamed, private repositories too) | ✅ | ✅ | ❌ |
| Download an asset by tag and file name (`DownloadAssetByName`); duplicate names refused (`ErrAmbiguousAsset`) | ✅ | ✅ | ❌ |
| External (linked) assets | ✅ | ❌ | ❌ |

## Pull requests and reviews

| Feature | Forgejo | GitHub | Bitbucket |
|---|---|---|---|
| List (open / closed / all), get | ✅ | ✅ | ✅ |
| Filter by base and head branch | ⚠️ from 16; plain branch names | ✅ also `user:branch` | ⚠️ plain branch names |
| Create | ✅ | ✅ | ✅ |
| Create from a fork (`user:branch`) | ✅ | ✅ | ❌ |
| Edit title, body, base | ✅ | ✅ | ✅ |
| Allow maintainer edits | ✅ | ✅ | ❌ |
| Create as draft | ⚠️ `WIP: ` title prefix (raw title returned) | ✅ | ✅ |
| Change draft status | ⚠️ title prefix | ✅ GraphQL | ✅ |
| Drafts cannot be merged | ✅ | ✅ | ✅ |
| Close | ✅ | ✅ | ✅ (decline) |
| Reopen | ✅ | ✅ | ❌ declines are final |
| Merge: merge commit | ✅ | ✅ | ✅ |
| Merge: squash | ✅ | ✅ | ✅ |
| Merge: rebase | ✅ | ✅ | ✅ |
| Merge: rebase then merge commit | ✅ | ❌ | ✅ |
| Merge: fast-forward only | ✅ | ❌ | ✅ |
| Mark as manually merged | ✅ | ❌ | ❌ |
| Merge only if the head is still at `HeadSHA` | ✅ | ✅ | ⚠️ checked just before merging |
| Delete the head branch after merging | ✅ | ⚠️ separate call; not for forks | ✅ |
| Auto-merge when checks pass | ✅ | ⚠️ GraphQL; repository must allow it and a required check must be pending | ❌ |
| Cancel auto-merge | ✅ | ✅† | ❌ |
| `IsMerged` | ✅ | ✅ | ✅ |
| `Mergeable` | ✅ | ⚠️ `nil` while GitHub computes it | ❌ always `nil` |
| Request / remove reviewers: users | ✅ | ✅ | ✅ |
| Request / remove reviewers: teams | ✅ | ✅ | ❌ |
| List reviews | ✅ | ✅ | ⚠️ verdicts only (approved / changes requested), no IDs |
| Approve, request changes, comment | ✅ | ✅ | ✅ |
| Review a specific commit | ✅ | ✅ | ❌ |
| Approving one's own pull request | refused by the server | refused by the server | allowed by the server |
| Raw diff and patch (`PRContents`) | ✅ | ⚠️ too large: HTTP 406 | ✅ |
| Changed files (`PRContents`) | ✅ | ✅ at most 3000 | ✅ |
| Commits, newest first (`PRContents`) | ✅ | ✅ at most 250, one more request per page | ⚠️ all at once |
| Comments on lines: list, create, delete (`ReviewComments`) | ⚠️ server checks neither path nor line; list all at once | ✅ | ⚠️ list all at once |
| Comments on several lines (`ExtraLines`) | ⚠️ from 16; at most 50 lines | ✅ | ✅ |
| Comment on a specific commit (`ReviewComments`) | ✅ | ✅ | ❌ |

## Issues, labels, milestones and comments

| Feature | Forgejo | GitHub | Bitbucket |
|---|---|---|---|
| List (pull requests excluded), get, create, edit | ✅ | ✅ | ❌ |
| Close, reopen | ✅ | ✅ | ❌ |
| Delete an issue | ✅ | ✅ GraphQL | ❌ |
| Told apart from a pull request's number (`IsPullRequest`); `Delete` and `Edit` with `State` refuse those | ✅ | ✅ | ❌ |
| Filter by labels: an unknown name selects nothing | ✅ checked by the library | ✅ | ❌ |
| A missing label is refused on an issue | ✅ | ✅ checked by the library, which GitHub would create | ❌ |
| Lock, unlock (`IssueLocks`) | ⚠️ from 17; a reason is required | ✅ | ❌ |
| Labels and assignees on issues | ✅ also the organisation's labels, by name | ✅ | ❌ |
| Labels on pull requests (shared numbering) | ✅ | ✅ | ❌ |
| Comments: list, create, edit, delete | ⚠️ `ListComments` returns all at once | ✅ | ❌ |
| Repository labels: list, get, create, edit, delete | ✅ | ✅ | ❌ |
| A name in use is refused (`ErrNameTaken`), labels and milestones | ⚠️ checked by the library, not atomic | ✅ | ❌ |
| Labels sharing a name: refused by name (`ErrAmbiguousName`), repaired by ID (`LabelsByID`) | ✅ | — no such labels | ❌ |
| Organisation labels: list, get, create, edit, delete (`OrgLabels`) | ✅ | ❌ default labels only seed new repositories | ❌ |
| Milestones: list, get, create, edit, close, delete | ✅ | ✅ | ❌ |
| Removing a milestone's due date (`ClearDueOn`) | ❌ its API cannot | ✅ | ❌ |

## Webhooks

| Feature | Forgejo | GitHub | Bitbucket |
|---|---|---|---|
| Repository webhooks: list, get, create, edit, delete | ✅ | ✅ | ✅ |
| Organisation / workspace webhooks | ✅† | ✅† | ✅† |
| Webhook IDs | ✅ | ✅ | ⚠️ derived from Bitbucket's UUIDs |
| Ping (test delivery) | ⚠️ repositories only; a `push` event | ✅ | ❌ |
| Secret (signed deliveries) | ⚠️ set when creating; its API cannot change it, so `Edit` refuses | ✅ | ✅ |
| JSON payloads | ✅ | ✅ | ✅ |
| Form-encoded payloads | ✅ | ✅ | ❌ |
| Branch filter | ✅ | ❌ | ❌ |
| Authorization header | ⚠️ cannot be removed; reported as present or not | ❌ | ❌ |
| Webhook types (`HookType`) | ⚠️ Slack, Discord, Teams and others; Telegram, Matrix, Packagist and SourceHut can only be read, as its API drops their settings | ❌ | ❌ |
| Editing the events of an existing webhook | ⚠️ not `package`, `action_run_*`, `workflow_*`: its API ignores those, so `Edit` refuses | ✅ | ✅ |
| Unknown event names | ⚠️ dropped by the server, reported as an error | ✅ rejected | ✅ rejected |
| Target URL | any | any | must resolve in DNS |
| User webhooks: list, get, create, edit, delete (`UserHooks`) | ✅ | ❌ | ❌ |
| System webhooks: list, get, create, edit, delete (`SiteHooks`) | ✅ site admins; creating relies on an undocumented flag, and the result is checked | ❌ | ❌ |
| Default webhooks: create, get, edit, delete (`SiteHooks`) | ✅ site admins; no listing in Forgejo's API | ❌ | ❌ |
| Skipping the certificate check (`InsecureSSL`) | ❌ an instance setting | ✅ | ✅ |
| Delivery history and redelivery (`HookDeliveries`) | ❌ not in Forgejo's API | ✅† | ❌ not in Bitbucket's API |
| Git hooks (`GitHooks`) | ⚠️ only with `DISABLE_GIT_HOOKS=false`; site admins | ❌ | ❌ |

Events (`HookEvent`):

| Event | Forgejo | GitHub | Bitbucket |
|---|---|---|---|
| `push` | ✅ | ✅ | ✅ `repo:push` |
| `create`, `delete` (branch or tag) | ✅ | ✅ | ❌ (covered by `repo:push`) |
| `fork` | ✅ | ✅ | ✅ `repo:fork` |
| `release` | ✅ | ✅ | ❌ |
| `issues`, `issue_comment` | ✅ | ✅ | ❌ |
| `pull_request` | ✅ | ✅ | ✅ `pullrequest:created/updated/fulfilled/rejected` |
| `pull_request_review` | ✅ approvals and rejections | ✅ | ✅ approvals and change requests |
| `workflow_run`, `workflow_job` | ⚠️ from 17: seven events each, one per status; `ErrNotSupported` below | ✅ | ❌ |
| `repository` | ✅ | ✅ | ✅ `repo:updated` |
| `wiki` | ✅ | ✅ `gollum` | ❌ |
| Everything (`HookEventAll`) | ⚠️ the events the library knows: `workflow_*` from 17, `action_run_*` below | ✅ wildcard | ⚠️ the events the library knows |
| Backend-specific names | ✅ passed through | ✅ passed through | ✅ keys containing `:` passed through |

## Receiving webhooks (`webhook` package)

| Feature | Forgejo | GitHub | Bitbucket |
|---|---|---|---|
| Signature verification (HMAC-SHA256) | ✅ `X-Hub-Signature-256` / `X-Forgejo-Signature` | ✅ `X-Hub-Signature-256` | ⚠️ `X-Hub-Signature` (from documentation) |
| Forge and event detection | ✅ | ✅ | ⚠️ `X-Event-Key`, mapped to common names (`Event.Key` keeps the raw key) |
| `Push()` | ✅ | ✅ | ⚠️ first change of the push (from documentation) |
| `PullRequest()` | ✅ | ✅ | ⚠️ from documentation |
| `Release()` | ✅ | ✅ | ❌ |
| `Issues()` | ✅ | ✅ | ❌ |
| `IssueComment()` | ✅ | ✅ | ⚠️ pull requests only (from documentation) |
| `Review()` | ✅ | ✅† from documentation | ⚠️ from documentation |
| `ReviewComment()` | ❌ no such event | ✅† from documentation | ⚠️ from documentation |
| `Create()`, `Delete()` | ✅ | ✅† from documentation | ❌ reported as a push |
| `WorkflowRun()`, `WorkflowJob()` | ✅ from 17; real deliveries | ✅ real deliveries | ❌ |
| Form-encoded deliveries | ✅ | ✅ | — |
| Checked against live deliveries | ✅ | ✅ (real signatures) | ❌ synthetic fixtures |

## Reading users, organisations and teams (`Users()`, `Orgs()`, `Teams()`)

Works with any token; the server filters what the caller may see. Forgejo checks run with a non-admin token.

| Feature | Forgejo | GitHub | Bitbucket |
|---|---|---|---|
| Authenticated user (`Me`): private fields, e-mail addresses, memberships, repositories, keys | ✅ plus settings | ✅ plus plan and private counts | ⚠️ workspaces as organisations; no teams, no GPG keys |
| User, organisation, team (by organisation and name) | ✅ | ✅ team = slug | ❌ |
| Authenticated user's organisations, another user's | ✅ | ⚠️ another user's: public memberships only | ❌ |
| Every visible organisation (`ListAllOrgs`) | ✅ | ⚠️ `since` cursor carried in `NextPage` | ❌ |
| Organisation members | ✅ (non-members: public members) | ✅ (non-members: public members) | ❌ |
| Organisation teams | ⚠️ members only | ⚠️ visible teams; 403 without organisation access | ❌ |
| Team members and repositories | ✅ | ✅ | ❌ |
| `UserInfo`, `OrgInfo`, `TeamInfo` (refused parts reported in `Incomplete`) | ✅ | ✅† organisation and team info | ❌ |
| Avatar, followers / following | ✅ | ✅ | — |
| Pronouns, interface language, starred count | ✅ | ❌ | — |
| Company, organisation web URL | ❌ | ✅ | — |

## Administration

| Feature | Forgejo | GitHub | Bitbucket |
|---|---|---|---|
| Users: list, get, create, edit, rename, delete (purge) | ✅ site admins | — | — (not implemented by choice) |
| Switch a user back to public visibility | ⚠️ Forgejo 15 ignores it; reported as `ErrNotSupported` | — | — || Organisations: list, get, create (also for another user), edit, rename, delete | ✅ | — | — |
| Organisation avatar: set, delete (`OrgAvatars`) | ✅ | — | — |
| Organisation members: list, check, remove | ✅ | — | — |
| Teams: list, get, get by name, create, edit, delete | ✅ | — | — |
| Team members and repositories | ✅ | — | — |
| Adding a team member when the instance invites instead (`ErrInvitationPending`) | ✅ from 16 | — | — |
| Listing users by two-factor authentication (`UserFilters`) | ✅ from 16 | — | — |
| Per-unit team access (`TeamAccess`) | ✅ | — | — |
| Owner team protected (`ErrOwnerTeam`) | ✅ | — | — |

See [TODO.md](TODO.md) for open items and the reasons behind each limitation.

## Own account (`Account`)

| Feature | Forgejo | GitHub | Bitbucket |
|---|---|---|---|
| List e-mail addresses | ✅ | ✅ | ✅ |
| Add, delete e-mail addresses | ✅ | ✅ (verification e-mail sent) | ❌ refused with token authentication |
| List, get, add, delete SSH keys | ✅ | ✅ | ✅ `ID` derived from the UUID |
| Read-only SSH keys | ❌ the API has the option but stores a read-write key, so the library refuses it | ❌ | ❌ |
| SSH key `UpdatedAt`, `Verified` | ✅ from 16 | ⚠️ `Verified` only | ❌ |
| List, get, add, delete GPG keys | ✅ | ✅ | ✅ `ID` derived from the fingerprint; key must bear an account address |
| GPG verification by signed token | ⚠️ not for key IDs starting with 0 (Forgejo bug): add the key with the signature instead | ❌ | ❌ |
| Edit profile (name, description, website, location) | ✅ | ✅ | ❌ |
| Forgejo profile fields (pronouns, language, settings) | ✅ | ❌ | ❌ |
| GitHub profile fields (company, public e-mail, hireable, Twitter) | ❌ | ✅ | ❌ |
| Set, delete avatar | ✅ | ❌ | ❌ |
| Access tokens: list (any credentials), create, delete (password only) | ✅ | ❌ | ❌ |
| Access token `CreatedAt` | ✅ from 16 | ❌ | ❌ |
| Other users' access tokens, with an admin token (`AdminTokens`) | ✅ from 16 | ❌ | ❌ |

## CI workflow runs (`WorkflowRuns`, `WorkflowArtifacts`)

Checked against real runs on Forgejo 15.0.11, 16.0.7 and 17.0.1, and on GitHub. Bitbucket Pipelines is not implemented, so its calls answer `ErrNotSupported`: the test token cannot enable pipelines, so nothing could be run.

| Feature | Forgejo | GitHub | Bitbucket |
|---|---|---|---|
| List and get runs, with filters | ✅ | ✅ not by `Number` | ❌ |
| Cancel a run, delete a finished one | ⚠️ from 16 | ✅ | ❌ |
| List a run's jobs, job and run logs | ⚠️ from 16; jobs all at once, without steps | ✅ | ❌ |
| One job with its steps, rerun a run or a job | ⚠️ from 17 | ✅ | ❌ |
| Artifacts: list, get, delete, download (`WorkflowArtifacts`) | ⚠️ from 16 | ✅ | ❌ |

## CI runners (`Runners`) and following a log

Checked live on Forgejo 15.0.11 and 17.0.1, with a runner, and on GitHub.

| Feature | Forgejo | GitHub | Bitbucket |
|---|---|---|---|
| List, get, delete runners' records | ✅ repository, organisation, user, instance | ✅ repository, organisation | ❌ |
| Register a runner | ✅ lasting or ephemeral | ⚠️ single-use only (just-in-time) | ❌ |
| Registration token | ✅ does not expire | ✅ expires within the hour | ❌ |
| Inherited runners in a list | ✅ | ❌ | ❌ |
| Follow a job's log (`WorkflowLogFollower`) | ⚠️ from 17, as it is written | ⚠️ all at once, when the job ends | ❌ |

## CI secrets and variables (`CI`)

| Feature | Forgejo | GitHub | Bitbucket |
|---|---|---|---|
| Repository secrets: list, set, delete | ✅ | ✅ sealed-box encryption | ✅ secured Pipelines variables |
| Repository variables: list, get, set, delete | ✅ | ✅ | ✅ |
| Organisation / workspace secrets and variables | ✅ | ✅† visible to all repositories when created; `Set` keeps later changes | ✅ workspace variables |
| Environment secrets and variables (`EnvCI`) | ❌ no environments | ✅† | ✅ deployment variables |
| Organisation secrets limited to some repositories (`OrgSecrets`) | ❌ | ✅† | ❌ |
| User secrets and variables | ⚠️ secrets can only be listed from 17 | ❌ | ❌ refused with API tokens |

## Commit history (`Commits()`)

| Feature | Forgejo | GitHub | Bitbucket |
|---|---|---|---|
| List commits from a branch, tag or SHA (default branch when empty) | ✅ | ✅ | ✅ |
| Filter by path | ✅ (page size ignored) | ✅ | ✅ |
| Filter by date (`Since`, `Until`) | ❌ | ✅ | ❌ |
| Leave out another ref's commits (`Exclude`, like `git log A..B`) | ✅ | ⚠️ one more request per page; no other filters | ✅ |
| Filter by author (`Author`) | ❌ | ✅ | ❌ |
| Raw diff and patch of a commit (`CommitDiffs`) | ✅ | ✅ | ✅ |
| Get a commit with its changed files and totals | ✅ | ✅ | ✅ |
| Per-file line counts | ❌ | ✅ | ✅ |
| Rename detection (`PreviousPath`) | ❌ removed + added | ✅† | ✅† |
| Committer distinct from author | ✅ | ✅ | ❌ |

## Collaborators (`Collaborators`)

| Feature | Forgejo | GitHub | Bitbucket |
|---|---|---|---|
| List | ⚠️ not the owner; one more request per collaborator; permissions empty unless you are an admin | ⚠️ direct collaborators and the owner of a user's repository | ⚠️ usually includes the workspace owner |
| Get, refused for others with HTTP 404 | ✅ two requests | ✅ two requests; also finds access through the organisation | ✅ |
| Add, change the permission | ✅ | ✅† invitation reported as `invited`; permission ignored on a user's repository | ✅ nickname of a member, account ID or `{UUID}` |
| Remove | ✅ | ✅† also withdraws an invitation | ✅ |
| Permissions read, write, admin | ✅ | ✅† | ✅ |
| Permissions triage, maintain | ❌ | ✅† | ❌ |
| List pending invitations (`CollaboratorInvitations`) | — | ✅ | — |

The GitHub checks marked † need a second account, which would receive a real invitation: set `GITOPSLIB_GITHUB_COLLABORATOR` to run them. Reading and refusals are checked live.

## Mirrors (`Mirrors`)

| Feature | Forgejo | GitHub | Bitbucket |
|---|---|---|---|
| Push mirrors: list, get, delete | ✅ | ❌ | ❌ |
| Create with HTTP credentials, or SSH (`PublicKey`) | ✅ | ❌ | ❌ |
| Branch filter, interval, sync on commit | ✅ | ❌ | ❌ |
| Edit a push mirror | ❌ no such API | ❌ | ❌ |
| Sync push mirrors | ⚠️ all at once; stops at the first failure | ❌ | ❌ |
| Sync a pull mirror | ✅ queued | ❌ | ❌ |
| Create a pull mirror (migration) | ❌ not in the library | ❌ | ❌ |

## GitLab

Checked against gitlab.com (free tier) on 2026-12-23 with the shared integration checks, in a user namespace, a group and a subgroup (nested owner), and with group labels, group variables and group webhooks. Self-managed instances and collaborators (no second user) are not exercised yet (†). Claims marked (verify) come from GitLab's documentation only.

| Area | Support |
|---|---|
| Owners | Users and groups, nested at any depth (`acme/platform/backend` is owned by `acme/platform`). `local.NestedOwners()` reads them from a clone. |
| Repositories | Projects, named by their path. `Edit` with `Name` renames path and display name. No gitignore or license templates, no template flag, no website, no default branch without `AutoInit` (`ErrNotSupported`). Features: issues, wiki, merge requests, CI (Actions), releases, packages. Merge settings: exactly one of `MergeCommit`, `RebaseMerge`, `FastForwardOnly` (GitLab's merge method), plus `Squash` and `DeleteBranch`. `Delete` removes the project for good, also where GitLab only marks it for deletion. |
| Branches and tags | No rename. `Compare` takes two comparisons; GitLab caps the commits a comparison lists (verify). |
| Branch protection | Push and merge allowlists by role: `nil` = Developers, empty = Maintainers (or nobody, with `ApplyToAdmins`), users = those users (paid tier†). Force pushes. Approvals, status checks, signed commits, linear history, file patterns, teams: `ErrNotSupported`. Maintainers can still delete a protected branch through the API. Moving a rule to another pattern creates the new rule, then deletes the old one. |
| Tag protection | Empty allowlist = nobody may create matching tags; users need a paid tier†. `Edit` deletes and recreates the rule. |
| Releases | Addressed by tag on GitLab; IDs come from its GraphQL API (one more request). No drafts, no prereleases, no tag change, no generated notes, no latest flag. Assets are release links: `UploadAsset` stores the file in the generic package registry (package `release-assets`, version the tag) and links it; `DeleteAsset` removes both, and `Delete` the release's uploaded files; `GetAsset` reads the size from the registry. External assets are plain links. |
| Merge requests | Drafts by title prefix (`Draft:`). `Merge`: the project's method (`MergeMethodMerge`) or `MergeMethodSquash`; `WhenChecksSucceed` is auto-merge, which merges at once when no pipeline runs. Reviews are reviewer states and approvals, without IDs of their own or bodies; authors may approve their own (a project setting). "Request changes": `ErrNotSupported`. Patch format built from the commits. Line comments on added or removed lines, at the head or on one commit; multi-line comments: `ErrNotSupported`. Heads from forks: `ErrNotSupported` for now. |
| Issues | Numbered apart from merge requests: `Issues()` never reaches a merge request. Unknown labels are refused (GitLab would create them). `EditComment`, `DeleteComment` find the comment's issue in the project's events. Lock takes no reason. Milestones report no issue counts. |
| Labels | `Labels()` lists the project's own labels; the inherited group labels are `Orgs().Labels()` (a user has none: empty list). `Get`, and the labels given to issues, find both. |
| Webhooks | Flags: push, tag push (create/delete), issues, notes (issue_comment), merge requests (pull_request and pull_request_review), releases, wiki, pipelines (workflow_run), jobs (workflow_job), and GitLab's own flag names. JSON only, no type, no "inactive" (GitLab disables failing hooks itself, which `Active` reports). Secret = GitLab's token; `AuthorizationHeader` is a custom header; `BranchFilter` is a wildcard on push events. `Ping` counts a delivery the target refused as sent. No delivery history. Group hooks with `OrgHooks` (also on gitlab.com's free tier), with the group flags `member_events`, `project_events`, `subgroup_events`. |
| Receiving webhooks | `X-Gitlab-Token` compared to the secret; push, merge request, approval, issue, note, release deliveries decoded from GitLab's documentation; pipelines and jobs left in `Payload`. |
| CI | Variables of a project, an environment scope (the environment must exist, unless the scope holds a wildcard) or a group. Secrets are masked and hidden variables (GitLab 17.4+): values of 8 characters or more from GitLab's maskable alphabet. No user scope, no per-repository access lists. |
| Commits | History with `Since`, `Until`, `Path`, `Exclude` (a comparison, then filtered); no author filter. Statuses: external ones, `error` is GitLab's canceled; no warnings. |
| Collaborators | Direct project members; `Get` also finds inherited ones. Triage and maintain: `ErrNotSupported`. No invitations. |
| Not yet (Phase 2) | Pipelines and jobs as workflow runs, artifacts, logs, runners, tokens and account, push mirrors, users and groups administration (self-managed), system hooks. Teams and server-side git hooks: never. |
