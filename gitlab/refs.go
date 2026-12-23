package gitlab

import (
	"context"
	"net/url"

	gl "gitlab.com/gitlab-org/api/client-go"

	"github.com/jeanfrancoisgratton/gitoperationslib"
)

type branches struct{ c *Client }

// Branches implements gitoperationslib.Client. GitLab cannot rename a branch:
// Rename returns ErrNotSupported.
func (c *Client) Branches() gitoperationslib.Branches { return branches{c} }

func (r branches) List(ctx context.Context, owner, repo string, opts gitoperationslib.ListOptions) (gitoperationslib.Page[gitoperationslib.Branch], error) {
	bs, resp, err := r.c.gl.Branches.ListBranches(pid(owner, repo), &gl.ListBranchesOptions{ListOptions: listOpts(opts)}, ctxOpt(ctx))
	if err != nil {
		return gitoperationslib.Page[gitoperationslib.Branch]{}, convertError(err)
	}
	out := make([]gitoperationslib.Branch, len(bs))
	for i, br := range bs {
		out[i] = convertBranch(br)
	}
	return page(out, resp), nil
}

func (r branches) Get(ctx context.Context, owner, repo, name string) (*gitoperationslib.Branch, error) {
	br, _, err := r.c.gl.Branches.GetBranch(pid(owner, repo), name, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	out := convertBranch(br)
	return &out, nil
}

func (r branches) Create(ctx context.Context, owner, repo string, opts gitoperationslib.CreateBranchOptions) (*gitoperationslib.Branch, error) {
	from := opts.From
	if from == "" {
		p, _, err := r.c.gl.Projects.GetProject(pid(owner, repo), nil, ctxOpt(ctx))
		if err != nil {
			return nil, convertError(err)
		}
		from = p.DefaultBranch
	}
	br, _, err := r.c.gl.Branches.CreateBranch(pid(owner, repo), &gl.CreateBranchOptions{Branch: gl.Ptr(opts.Name), Ref: gl.Ptr(from)}, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	out := convertBranch(br)
	return &out, nil
}

func (r branches) Rename(context.Context, string, string, string, string) (*gitoperationslib.Branch, error) {
	return nil, notSupported("branches.rename", "GitLab cannot rename a branch")
}

// Delete deletes a branch. A protected one is refused with ErrBranchProtected.
func (r branches) Delete(ctx context.Context, owner, repo, name string) error {
	_, err := r.c.gl.Branches.DeleteBranch(pid(owner, repo), name, ctxOpt(ctx))
	return convertError(err)
}

// Compare takes two requests, one each way. GitLab caps the commits a
// comparison lists (verify): counts beyond it are not exact.
func (r branches) Compare(ctx context.Context, owner, repo, base, head string) (*gitoperationslib.Comparison, error) {
	count := func(from, to string) (int, error) {
		cmp, _, err := r.c.gl.Repositories.Compare(pid(owner, repo), &gl.CompareOptions{From: gl.Ptr(from), To: gl.Ptr(to)}, ctxOpt(ctx))
		if err != nil {
			return 0, convertError(err)
		}
		return len(cmp.Commits), nil
	}
	ahead, err := count(base, head)
	if err != nil {
		return nil, err
	}
	behind, err := count(head, base)
	if err != nil {
		return nil, err
	}
	return &gitoperationslib.Comparison{Base: base, Head: head, Ahead: ahead, Behind: behind}, nil
}

func convertBranch(br *gl.Branch) gitoperationslib.Branch {
	out := gitoperationslib.Branch{Name: br.Name, Protected: br.Protected, IsDefault: br.Default}
	if br.Commit != nil {
		out.SHA = br.Commit.ID
		out.LastCommit = &gitoperationslib.CommitSummary{Message: br.Commit.Message, Author: br.Commit.AuthorName, Date: timeOf(br.Commit.AuthoredDate)}
	}
	return out
}

type tags struct{ c *Client }

// Tags implements gitoperationslib.Client.
func (c *Client) Tags() gitoperationslib.Tags { return tags{c} }

func (r tags) List(ctx context.Context, owner, repo string, opts gitoperationslib.ListOptions) (gitoperationslib.Page[gitoperationslib.Tag], error) {
	ts, resp, err := r.c.gl.Tags.ListTags(pid(owner, repo), &gl.ListTagsOptions{ListOptions: listOpts(opts)}, ctxOpt(ctx))
	if err != nil {
		return gitoperationslib.Page[gitoperationslib.Tag]{}, convertError(err)
	}
	out := make([]gitoperationslib.Tag, len(ts))
	for i, t := range ts {
		out[i] = r.c.convertTag(owner, repo, t)
	}
	return page(out, resp), nil
}

func (r tags) Get(ctx context.Context, owner, repo, name string) (*gitoperationslib.Tag, error) {
	t, _, err := r.c.gl.Tags.GetTag(pid(owner, repo), name, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	out := r.c.convertTag(owner, repo, t)
	return &out, nil
}

func (r tags) Create(ctx context.Context, owner, repo string, opts gitoperationslib.CreateTagOptions) (*gitoperationslib.Tag, error) {
	target := opts.Target
	if target == "" {
		p, _, err := r.c.gl.Projects.GetProject(pid(owner, repo), nil, ctxOpt(ctx))
		if err != nil {
			return nil, convertError(err)
		}
		target = p.DefaultBranch
	}
	t, _, err := r.c.gl.Tags.CreateTag(pid(owner, repo), &gl.CreateTagOptions{TagName: gl.Ptr(opts.Name), Ref: gl.Ptr(target), Message: optString(opts.Message)}, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	out := r.c.convertTag(owner, repo, t)
	return &out, nil
}

func (r tags) Delete(ctx context.Context, owner, repo, name string) error {
	_, err := r.c.gl.Tags.DeleteTag(pid(owner, repo), name, ctxOpt(ctx))
	return convertError(err)
}

func (c *Client) convertTag(owner, repo string, t *gl.Tag) gitoperationslib.Tag {
	out := gitoperationslib.Tag{Name: t.Name, Message: t.Message}
	if t.Commit != nil {
		out.SHA = t.Commit.ID
	}
	out.TarballURL, out.ZipballURL = c.archiveURL(owner, repo, t.Name, "tar.gz"), c.archiveURL(owner, repo, t.Name, "zip")
	return out
}

// archiveURL is the web address of a ref's source archive.
func (c *Client) archiveURL(owner, repo, ref, format string) string {
	return c.BaseURL() + "/" + pid(owner, repo) + "/-/archive/" + url.PathEscape(ref) + "/" + repo + "-" + url.PathEscape(ref) + "." + format
}
