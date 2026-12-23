package contracttest

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jeanfrancoisgratton/gitoperationslib"
)

// PullRequests runs the pull request checks in a throwaway repository. All
// pull requests are opened by the authenticated user, so approving reviews
// (not allowed on one's own pull request) are left to backend-specific
// tests.
func PullRequests(t *testing.T, env Env) {
	if env.CreateBranch == nil {
		t.Skip("no CreateBranch helper for this backend")
	}
	ctx := testContext(t)
	created, repo := create(t, ctx, env, gitoperationslib.CreateRepoOptions{Owner: env.Org, AutoInit: true})
	owner := env.Org
	prs := env.Client.PullRequests()
	isForgejo := env.Client.Backend() == gitoperationslib.BackendForgejo
	bb := isBitbucket(env)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	base := created.DefaultBranch
	if base == "" {
		got, err := env.Client.Repos().Get(ctx, owner, *repo)
		check(err)
		base = got.DefaultBranch
	}
	branch := func(name string) {
		t.Helper()
		check(retryConflict(ctx, t, func() error {
			return env.CreateBranch(ctx, owner, *repo, name, name+".txt", "content of "+name+"\n")
		}))
	}
	open := func(head string, opts gitoperationslib.CreatePROptions) *gitoperationslib.PullRequest {
		t.Helper()
		branch(head)
		opts.Head, opts.Base = head, base
		pr, err := prs.Create(ctx, owner, *repo, opts)
		check(err)
		return pr
	}

	// Open, read, list, edit.
	pr := open("feature-1", gitoperationslib.CreatePROptions{Title: "Feature 1", Body: "First feature"})
	if pr.Number == 0 || pr.State != gitoperationslib.PRStateOpen || pr.Draft || pr.Merged ||
		pr.Head.Ref != "feature-1" || pr.Base.Ref != base || pr.Head.SHA == "" || !strings.EqualFold(pr.Author, env.Login) {
		t.Errorf("created = %+v", pr)
	}
	got, err := prs.Get(ctx, owner, *repo, pr.Number)
	check(err)
	if got.Title != "Feature 1" || got.Body != "First feature" || got.HTMLURL == "" {
		t.Errorf("Get = %+v", got)
	}
	if !eventually(ctx, func() bool {
		page, err := prs.List(ctx, owner, *repo, gitoperationslib.ListPROptions{})
		check(err)
		return len(page.Items) == 1 && page.Items[0].Number == pr.Number
	}) {
		t.Error("List(open) did not return the pull request")
	}
	// Filters by branch: on Forgejo before 16, they are refused.
	numbers := func(opts gitoperationslib.ListPROptions) []int {
		t.Helper()
		page, err := prs.List(ctx, owner, *repo, opts)
		if errors.Is(err, gitoperationslib.ErrNotSupported) {
			t.Log("filters by branch are not supported here")
			return nil
		}
		check(err)
		out := []int{}
		for _, p := range page.Items {
			out = append(out, p.Number)
		}
		return out
	}
	if got := numbers(gitoperationslib.ListPROptions{Head: "feature-1", Base: base}); got != nil && !slices.Equal(got, []int{pr.Number}) {
		t.Errorf("List(head, base) = %v, want %d", got, pr.Number)
	}
	for _, opts := range []gitoperationslib.ListPROptions{{Head: "no-such-branch"}, {Base: "no-such-branch"}} {
		if got := numbers(opts); len(got) != 0 {
			t.Errorf("List(%+v) = %v, want nothing", opts, got)
		}
	}
	edited, err := prs.Edit(ctx, owner, *repo, pr.Number, gitoperationslib.EditPROptions{
		Title: gitoperationslib.Ptr("Feature 1, edited"), Body: gitoperationslib.Ptr("Edited body"),
	})
	check(err)
	if edited.Title != "Feature 1, edited" || edited.Body != "Edited body" {
		t.Errorf("edited = %+v", edited)
	}
	if merged, err := prs.IsMerged(ctx, owner, *repo, pr.Number); err != nil || merged {
		t.Errorf("IsMerged(open) = %v, %v", merged, err)
	}

	// A comment review by the author is allowed; approving one's own is not.
	review, err := prs.CreateReview(ctx, owner, *repo, pr.Number, gitoperationslib.CreateReviewOptions{Event: gitoperationslib.ReviewEventComment, Body: "Looks fine"})
	check(err)
	if review.State != gitoperationslib.ReviewCommented || !strings.EqualFold(review.Reviewer, env.Login) {
		t.Errorf("review = %+v", review)
	}
	selfApproval, err := prs.CreateReview(ctx, owner, *repo, pr.Number, gitoperationslib.CreateReviewOptions{Event: gitoperationslib.ReviewEventApprove})
	switch {
	case bb && err == nil: // Bitbucket lets authors approve their own pull requests
		if selfApproval.State != gitoperationslib.ReviewApproved {
			t.Errorf("self-approval = %+v", selfApproval)
		}
	case bb:
		t.Errorf("self-approval on Bitbucket: %v", err)
	case isGitLab(env): // a project setting on GitLab, which allows it by default
		t.Logf("self-approval: %+v, %v", selfApproval, err)
	case err == nil:
		t.Error("approving one's own pull request succeeded")
	default:
		t.Logf("self-approval: %v", err)
	}
	// Bitbucket lists verdicts only (no comment reviews).
	reviews, err := prs.ListReviews(ctx, owner, *repo, pr.Number, gitoperationslib.ListOptions{})
	check(err)
	if len(reviews.Items) == 0 {
		t.Error("ListReviews returned nothing")
	}

	// Drafts cannot be merged.
	draft := open("feature-2", gitoperationslib.CreatePROptions{Title: "Feature 2", Draft: true})
	if !draft.Draft {
		t.Errorf("draft = %+v", draft)
	}
	if isForgejo && draft.Title != "WIP: Feature 2" {
		t.Errorf("Forgejo draft title = %q, want the raw prefixed title", draft.Title)
	}
	if err := prs.Merge(ctx, owner, *repo, draft.Number, gitoperationslib.MergeOptions{}); err == nil {
		t.Error("merging a draft succeeded")
	}
	// Draft status changes (Forgejo: title prefix; GitHub: GraphQL).
	ready, err := prs.Edit(ctx, owner, *repo, draft.Number, gitoperationslib.EditPROptions{Draft: gitoperationslib.Ptr(false)})
	check(err)
	if ready.Draft || ready.Title != "Feature 2" {
		t.Errorf("ready = %+v", ready)
	}
	redraft, err := prs.Edit(ctx, owner, *repo, draft.Number, gitoperationslib.EditPROptions{Draft: gitoperationslib.Ptr(true)})
	check(err)
	if !redraft.Draft {
		t.Errorf("back to draft = %+v", redraft)
	}

	// Close and reopen.
	closed, err := prs.Edit(ctx, owner, *repo, draft.Number, gitoperationslib.EditPROptions{State: gitoperationslib.Ptr(gitoperationslib.PRStateClosed)})
	check(err)
	if closed.State != gitoperationslib.PRStateClosed || closed.Merged {
		t.Errorf("closed = %+v", closed)
	}
	reopened, err := prs.Edit(ctx, owner, *repo, draft.Number, gitoperationslib.EditPROptions{State: gitoperationslib.Ptr(gitoperationslib.PRStateOpen)})
	switch {
	case bb: // declined pull requests are final
		if !errors.Is(err, gitoperationslib.ErrNotSupported) {
			t.Errorf("reopen on Bitbucket: err = %v, want ErrNotSupported", err)
		}
	default:
		check(err)
		if reopened.State != gitoperationslib.PRStateOpen {
			t.Errorf("reopened = %+v", reopened)
		}
		_, err = prs.Edit(ctx, owner, *repo, draft.Number, gitoperationslib.EditPROptions{State: gitoperationslib.Ptr(gitoperationslib.PRStateClosed)})
		check(err)
	}

	// Auto-merge. Forgejo schedules it even without status checks. GitHub
	// only accepts it while a required check is pending, which needs branch
	// protection (public repositories on free plans): here only its
	// refusal is checked to be reported cleanly.
	auto := open("auto-merge", gitoperationslib.CreatePROptions{Title: "Auto-merge"})
	err = prs.Merge(ctx, owner, *repo, auto.Number, gitoperationslib.MergeOptions{WhenChecksSucceed: true})
	if bb {
		if !errors.Is(err, gitoperationslib.ErrNotSupported) {
			t.Errorf("auto-merge on Bitbucket: err = %v, want ErrNotSupported", err)
		}
	} else if isGitLab(env) {
		// Without a pipeline, GitLab merges at once; with one running, it schedules
		check(err)
		if cur, err := prs.Get(ctx, owner, *repo, auto.Number); err == nil && !cur.Merged {
			check(prs.CancelAutoMerge(ctx, owner, *repo, auto.Number))
		}
	} else if isForgejo {
		check(err)
		check(prs.CancelAutoMerge(ctx, owner, *repo, auto.Number))
		if err := prs.CancelAutoMerge(ctx, owner, *repo, auto.Number); !gitoperationslib.IsNotFound(err) {
			t.Errorf("second cancel: err = %v, want 404", err)
		}
	} else {
		var apiErr *gitoperationslib.APIError
		if !errors.As(err, &apiErr) || apiErr.Message == "" {
			t.Errorf("GitHub auto-merge without required checks: err = %v, want a clear API error", err)
		}
		t.Logf("GitHub auto-merge refused: %v", err)
	}
	if cur, err := prs.Get(ctx, owner, *repo, auto.Number); err == nil && cur.State == gitoperationslib.PRStateOpen {
		_, err = prs.Edit(ctx, owner, *repo, auto.Number, gitoperationslib.EditPROptions{State: gitoperationslib.Ptr(gitoperationslib.PRStateClosed)})
		check(err)
	}

	// Every merge method the backend supports, each on a fresh branch.
	methods := []gitoperationslib.MergeMethod{gitoperationslib.MergeMethodMerge, gitoperationslib.MergeMethodSquash, gitoperationslib.MergeMethodRebase}
	if isGitLab(env) {
		// The project's merge method decides: only it (merge) and squashing can be asked
		methods = methods[:2]
		for _, m := range []gitoperationslib.MergeMethod{gitoperationslib.MergeMethodRebase, gitoperationslib.MergeMethodFastForwardOnly} {
			if err := prs.Merge(ctx, owner, *repo, pr.Number, gitoperationslib.MergeOptions{Method: m}); !errors.Is(err, gitoperationslib.ErrNotSupported) {
				t.Errorf("%s on GitLab: err = %v, want ErrNotSupported", m, err)
			}
		}
	} else if isForgejo || bb {
		methods = append(methods, gitoperationslib.MergeMethodRebaseMerge, gitoperationslib.MergeMethodFastForwardOnly)
	} else if err := prs.Merge(ctx, owner, *repo, pr.Number, gitoperationslib.MergeOptions{Method: gitoperationslib.MergeMethodFastForwardOnly}); !errors.Is(err, gitoperationslib.ErrNotSupported) {
		t.Errorf("fast-forward-only on %s: err = %v, want ErrNotSupported", env.Client.Backend(), err)
	}
	for i, method := range methods {
		target := pr
		if i > 0 {
			target = open("merge-"+string(method), gitoperationslib.CreatePROptions{Title: "Merge with " + string(method)})
		}
		cur, err := prs.Get(ctx, owner, *repo, target.Number)
		check(err)
		err = retryConflict(ctx, t, func() error {
			return prs.Merge(ctx, owner, *repo, target.Number, gitoperationslib.MergeOptions{
				Method: method, HeadSHA: cur.Head.SHA, DeleteBranch: method == gitoperationslib.MergeMethodSquash,
				Title: "Merged with " + string(method),
			})
		})
		if err != nil {
			t.Errorf("merge #%d with %s: %v", target.Number, method, err)
			continue
		}
		merged, err := prs.Get(ctx, owner, *repo, target.Number)
		check(err)
		if !merged.Merged || merged.State != gitoperationslib.PRStateClosed || merged.MergedAt.IsZero() ||
			!strings.EqualFold(merged.MergedBy, env.Login) {
			t.Errorf("%s: after merge = %+v", method, merged)
		}
		if ok, err := prs.IsMerged(ctx, owner, *repo, target.Number); err != nil || !ok {
			t.Errorf("%s: IsMerged = %v, %v", method, ok, err)
		}
	}

	if !eventually(ctx, func() bool {
		page, err := prs.List(ctx, owner, *repo, gitoperationslib.ListPROptions{State: gitoperationslib.PRStateClosed})
		check(err)
		return len(page.Items) == len(methods)+2
	}) {
		t.Errorf("List(closed) did not return %d pull requests", len(methods)+2)
	}
}
