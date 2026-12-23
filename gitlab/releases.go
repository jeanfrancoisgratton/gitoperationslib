package gitlab

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go"

	"github.com/jeanfrancoisgratton/gitoperationslib"
	"github.com/jeanfrancoisgratton/gitoperationslib/internal/releaseasset"
)

// GitLab addresses releases by their tag, and its REST API reports no release
// ID: the IDs come from its GraphQL API, which takes one more request for
// Get, GetByTag and List, and for the asset methods.
//
// Assets are release links. UploadAsset stores the file in the project's
// generic package registry (package "release-assets", version the tag), then
// links it to the release; DeleteAsset removes both, and Delete the release's
// uploaded files with it. AddExternalAsset links a
// file hosted elsewhere. GitLab reports neither the size nor the download
// count of a link: GetAsset reads the size of an uploaded file from the
// registry (one or two more requests), the other methods leave it 0.
//
// GitLab has no draft releases, no prerelease flag, and a release cannot move
// to another tag: those return ErrNotSupported.
type releases struct{ c *Client }

// assetPackage is the generic package uploaded assets are stored in.
const assetPackage = "release-assets"

// Releases implements gitoperationslib.Client.
func (c *Client) Releases() gitoperationslib.Releases { return releases{c} }

func (r releases) List(ctx context.Context, owner, repo string, opts gitoperationslib.ListOptions) (gitoperationslib.Page[gitoperationslib.Release], error) {
	rs, resp, err := r.c.gl.Releases.ListReleases(pid(owner, repo), &gl.ListReleasesOptions{ListOptions: listOpts(opts)}, ctxOpt(ctx))
	if err != nil {
		return gitoperationslib.Page[gitoperationslib.Release]{}, convertError(err)
	}
	ids, err := r.c.releaseIDs(ctx, owner, repo)
	if err != nil {
		return gitoperationslib.Page[gitoperationslib.Release]{}, err
	}
	out := make([]gitoperationslib.Release, len(rs))
	for i, rel := range rs {
		out[i] = *r.c.convertRelease(owner, repo, ids[rel.TagName], rel)
	}
	return page(out, resp), nil
}

func (r releases) Get(ctx context.Context, owner, repo string, id int64) (*gitoperationslib.Release, error) {
	tag, err := r.c.releaseTag(ctx, owner, repo, id)
	if err != nil {
		return nil, err
	}
	rel, _, err := r.c.gl.Releases.GetRelease(pid(owner, repo), tag, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	return r.c.convertRelease(owner, repo, id, rel), nil
}

func (r releases) GetByTag(ctx context.Context, owner, repo, tag string) (*gitoperationslib.Release, error) {
	rel, _, err := r.c.gl.Releases.GetRelease(pid(owner, repo), tag, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	return r.withID(ctx, owner, repo, rel)
}

func (r releases) Latest(ctx context.Context, owner, repo string) (*gitoperationslib.Release, error) {
	rel, _, err := r.c.gl.Releases.GetLatestRelease(pid(owner, repo), ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	return r.withID(ctx, owner, repo, rel)
}

// withID adds the release's ID. GitLab's GraphQL API can lag a moment behind
// its REST API, just after a release was created: a release it does not know
// yet is looked for again, a few seconds at most.
func (r releases) withID(ctx context.Context, owner, repo string, rel *gl.Release) (*gitoperationslib.Release, error) {
	for delay := 500 * time.Millisecond; ; delay *= 2 {
		id, err := r.c.releaseID(ctx, owner, repo, rel.TagName)
		if err == nil {
			return r.c.convertRelease(owner, repo, id, rel), nil
		}
		if !gitoperationslib.IsNotFound(err) || delay > 8*time.Second {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(delay):
		}
	}
}

// Create creates a release, and its tag from TargetCommitish (default: the
// default branch) when the tag does not exist.
func (r releases) Create(ctx context.Context, owner, repo string, opts gitoperationslib.CreateReleaseOptions) (*gitoperationslib.Release, error) {
	if err := unsupportedRelease(opts.Draft, opts.Prerelease, opts.GenerateReleaseNotes, opts.MakeLatest, opts.HideArchiveLinks); err != nil {
		return nil, err
	}
	co := &gl.CreateReleaseOptions{TagName: gl.Ptr(opts.TagName), Name: optString(opts.Name), Description: optString(opts.Body)}
	if _, _, err := r.c.gl.Tags.GetTag(pid(owner, repo), opts.TagName, ctxOpt(ctx)); err != nil {
		if err = convertError(err); !gitoperationslib.IsNotFound(err) {
			return nil, err
		}
		ref := opts.TargetCommitish
		if ref == "" {
			p, _, err := r.c.gl.Projects.GetProject(pid(owner, repo), nil, ctxOpt(ctx))
			if err != nil {
				return nil, convertError(err)
			}
			ref = p.DefaultBranch
		}
		co.Ref = gl.Ptr(ref)
	}
	rel, _, err := r.c.gl.Releases.CreateRelease(pid(owner, repo), co, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	return r.withID(ctx, owner, repo, rel)
}

func (r releases) Edit(ctx context.Context, owner, repo string, id int64, opts gitoperationslib.EditReleaseOptions) (*gitoperationslib.Release, error) {
	if opts.TagName != nil || opts.TargetCommitish != nil {
		return nil, notSupported("releases.edit", "a GitLab release cannot move to another tag")
	}
	if err := unsupportedRelease(opts.Draft != nil && *opts.Draft, opts.Prerelease != nil && *opts.Prerelease, false, opts.MakeLatest, opts.HideArchiveLinks); err != nil {
		return nil, err
	}
	tag, err := r.c.releaseTag(ctx, owner, repo, id)
	if err != nil {
		return nil, err
	}
	var rel *gl.Release
	if opts.Name == nil && opts.Body == nil {
		rel, _, err = r.c.gl.Releases.GetRelease(pid(owner, repo), tag, ctxOpt(ctx))
	} else {
		rel, _, err = r.c.gl.Releases.UpdateRelease(pid(owner, repo), tag, &gl.UpdateReleaseOptions{Name: opts.Name, Description: opts.Body}, ctxOpt(ctx))
	}
	if err != nil {
		return nil, convertError(err)
	}
	return r.c.convertRelease(owner, repo, id, rel), nil
}

func unsupportedRelease(draft, prerelease, notes bool, latest, hideArchives *bool) error {
	const op = "releases.set"
	switch {
	case draft:
		return notSupported(op, "GitLab has no draft releases")
	case prerelease:
		return notSupported(op, "GitLab has no prerelease flag")
	case notes:
		return notSupported(op, "GitLab writes changelogs through its changelog API, not with a release")
	case latest != nil:
		return notSupported(op, "GitLab's latest release is the one released last")
	case hideArchives != nil:
		return notSupported(op, "GitLab always offers source archives")
	}
	return nil
}

// Delete deletes the release, keeping its tag, and the files UploadAsset
// stored for it (the package version of its tag), as its assets go with it on
// the other forges.
func (r releases) Delete(ctx context.Context, owner, repo string, id int64) error {
	tag, err := r.c.releaseTag(ctx, owner, repo, id)
	if err != nil {
		return err
	}
	if _, _, err = r.c.gl.Releases.DeleteRelease(pid(owner, repo), tag, ctxOpt(ctx)); err != nil {
		return convertError(err)
	}
	pkgs, _, err := r.c.gl.Packages.ListProjectPackages(pid(owner, repo), &gl.ListProjectPackagesOptions{
		PackageType: gl.Ptr("generic"), PackageName: gl.Ptr(assetPackage), PackageVersion: gl.Ptr(tag)}, ctxOpt(ctx))
	if err != nil {
		return fmt.Errorf("gitlab: release %s deleted, its uploaded files not: %w", tag, convertError(err))
	}
	for _, pkg := range pkgs {
		if pkg.Name == assetPackage && pkg.Version == tag {
			if _, err := r.c.gl.Packages.DeleteProjectPackage(pid(owner, repo), pkg.ID, ctxOpt(ctx)); err != nil {
				return fmt.Errorf("gitlab: release %s deleted, its uploaded files not: %w", tag, convertError(err))
			}
		}
	}
	return nil
}

// ListAssets returns every link at once, ignoring opts, with the sizes of the
// uploaded files (read from the registry: one or two more requests).
func (r releases) ListAssets(ctx context.Context, owner, repo string, releaseID int64, _ gitoperationslib.ListOptions) (gitoperationslib.Page[gitoperationslib.Asset], error) {
	rel, err := r.Get(ctx, owner, repo, releaseID)
	if err != nil {
		return gitoperationslib.Page[gitoperationslib.Asset]{}, err
	}
	files, err := r.c.packageFiles(ctx, owner, repo, rel.TagName)
	if err != nil {
		return gitoperationslib.Page[gitoperationslib.Asset]{}, err
	}
	for i, a := range rel.Assets {
		if a.External {
			continue
		}
		name, _ := url.PathUnescape(path.Base(a.DownloadURL))
		f, ok := files[name]
		if !ok {
			f, ok = files[a.Name]
		}
		if ok {
			rel.Assets[i].Size, rel.Assets[i].CreatedAt = f.Size, timeOf(f.CreatedAt)
		}
	}
	return page(rel.Assets, nil), nil
}

func (r releases) GetAsset(ctx context.Context, owner, repo string, releaseID, assetID int64) (*gitoperationslib.Asset, error) {
	tag, err := r.c.releaseTag(ctx, owner, repo, releaseID)
	if err != nil {
		return nil, err
	}
	l, _, err := r.c.gl.ReleaseLinks.GetReleaseLink(pid(owner, repo), tag, assetID, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	a := r.c.convertLink(l)
	if l.URL == r.c.packageFileURL(owner, repo, tag, path.Base(l.URL)) {
		// A file UploadAsset stored: its size is the package file's
		name, _ := url.PathUnescape(path.Base(l.URL))
		if f, err := r.c.packageFile(ctx, owner, repo, tag, name); err != nil {
			return nil, err
		} else if f != nil {
			a.Size, a.CreatedAt = f.Size, timeOf(f.CreatedAt)
		}
	}
	return &a, nil
}

// UploadAsset streams the file to the generic package registry, then links it
// to the release. If the link fails, the uploaded file is removed again.
func (r releases) UploadAsset(ctx context.Context, owner, repo string, releaseID int64, name string, body io.Reader, size int64, contentType string) (*gitoperationslib.Asset, error) {
	tag, err := r.c.releaseTag(ctx, owner, repo, releaseID)
	if err != nil {
		return nil, err
	}
	if contentType == "" {
		if contentType = mime.TypeByExtension(path.Ext(name)); contentType == "" {
			contentType = "application/octet-stream"
		}
	}
	fileURL := r.c.packageFileURL(owner, repo, tag, name)
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, fileURL, body)
	if err != nil {
		return nil, err
	}
	req.ContentLength = size
	req.Header.Set("Content-Type", contentType)
	resp, err := r.c.do(req)
	if err != nil {
		return nil, err
	}
	_ = resp.Body.Close()

	l, _, err := r.c.gl.ReleaseLinks.CreateReleaseLink(pid(owner, repo), tag, &gl.CreateReleaseLinkOptions{
		Name: gl.Ptr(name), URL: gl.Ptr(fileURL), LinkType: gl.Ptr(gl.PackageLinkType)}, ctxOpt(ctx))
	if err != nil {
		err = convertError(err)
		if derr := r.c.deletePackageFile(ctx, owner, repo, tag, name); derr != nil {
			err = errors.Join(err, fmt.Errorf("gitlab: the uploaded file is left in package %s %s: %w", assetPackage, tag, derr))
		}
		return nil, err
	}
	a := r.c.convertLink(l)
	a.Size, a.ContentType = size, contentType
	return &a, nil
}

func (r releases) EditAsset(ctx context.Context, owner, repo string, releaseID, assetID int64, opts gitoperationslib.EditAssetOptions) (*gitoperationslib.Asset, error) {
	if opts.Name == nil {
		return r.GetAsset(ctx, owner, repo, releaseID, assetID)
	}
	tag, err := r.c.releaseTag(ctx, owner, repo, releaseID)
	if err != nil {
		return nil, err
	}
	l, _, err := r.c.gl.ReleaseLinks.UpdateReleaseLink(pid(owner, repo), tag, assetID, &gl.UpdateReleaseLinkOptions{Name: opts.Name}, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	a := r.c.convertLink(l)
	return &a, nil
}

// DeleteAsset removes the link and, for a file UploadAsset stored, the file.
func (r releases) DeleteAsset(ctx context.Context, owner, repo string, releaseID, assetID int64) error {
	tag, err := r.c.releaseTag(ctx, owner, repo, releaseID)
	if err != nil {
		return err
	}
	l, _, err := r.c.gl.ReleaseLinks.GetReleaseLink(pid(owner, repo), tag, assetID, ctxOpt(ctx))
	if err != nil {
		return convertError(err)
	}
	if _, _, err = r.c.gl.ReleaseLinks.DeleteReleaseLink(pid(owner, repo), tag, assetID, ctxOpt(ctx)); err != nil {
		return convertError(err)
	}
	if l.URL == r.c.packageFileURL(owner, repo, tag, path.Base(l.URL)) {
		name, _ := url.PathUnescape(path.Base(l.URL))
		return r.c.deletePackageFile(ctx, owner, repo, tag, name)
	}
	return nil
}

// DownloadAsset streams a file UploadAsset stored, or any link to this GitLab
// instance. A link elsewhere (Asset.External) is not downloaded.
func (r releases) DownloadAsset(ctx context.Context, owner, repo string, releaseID, assetID int64) (io.ReadCloser, error) {
	tag, err := r.c.releaseTag(ctx, owner, repo, releaseID)
	if err != nil {
		return nil, err
	}
	l, _, err := r.c.gl.ReleaseLinks.GetReleaseLink(pid(owner, repo), tag, assetID, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	if r.c.convertLink(l).External {
		return nil, notSupported("releases.download_asset", "the asset links to a file hosted elsewhere: fetch its DownloadURL")
	}
	// The API's address takes the token; the web one (direct asset URL) may not
	target := l.URL
	if !strings.HasPrefix(target, r.c.BaseURL()+"/api/") && l.DirectAssetURL != "" {
		target = l.DirectAssetURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	resp, err := r.c.do(req)
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

func (r releases) DownloadAssetByName(ctx context.Context, owner, repo, tag, assetName string) (io.ReadCloser, error) {
	if tag == "" || assetName == "" {
		return nil, errors.New("gitlab: releases.download_asset_by_name: tag and asset name are required")
	}
	rel, asset, err := releaseasset.Find(ctx, r, b, owner, repo, tag, assetName)
	if err != nil {
		return nil, err
	}
	return r.DownloadAsset(ctx, owner, repo, rel.ID, asset.ID)
}

func (r releases) AddExternalAsset(ctx context.Context, owner, repo string, releaseID int64, name, link string) (*gitoperationslib.Asset, error) {
	tag, err := r.c.releaseTag(ctx, owner, repo, releaseID)
	if err != nil {
		return nil, err
	}
	l, _, err := r.c.gl.ReleaseLinks.CreateReleaseLink(pid(owner, repo), tag, &gl.CreateReleaseLinkOptions{Name: gl.Ptr(name), URL: gl.Ptr(link)}, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	a := r.c.convertLink(l)
	return &a, nil
}

// packageFileURL is where UploadAsset stores a release's file.
func (c *Client) packageFileURL(owner, repo, tag, name string) string {
	return c.BaseURL() + "/api/v4/projects/" + url.PathEscape(pid(owner, repo)) + "/packages/generic/" + assetPackage + "/" +
		url.PathEscape(tag) + "/" + url.PathEscape(name)
}

// packageFiles maps the files UploadAsset stored for a release by their name.
func (c *Client) packageFiles(ctx context.Context, owner, repo, tag string) (map[string]*gl.PackageFile, error) {
	pkgs, _, err := c.gl.Packages.ListProjectPackages(pid(owner, repo), &gl.ListProjectPackagesOptions{
		PackageType: gl.Ptr("generic"), PackageName: gl.Ptr(assetPackage), PackageVersion: gl.Ptr(tag)}, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	out := map[string]*gl.PackageFile{}
	for _, pkg := range pkgs {
		if pkg.Name != assetPackage || pkg.Version != tag {
			continue
		}
		files, err := all(func(o gl.ListOptions) ([]*gl.PackageFile, *gl.Response, error) {
			return c.gl.Packages.ListPackageFiles(pid(owner, repo), pkg.ID, &gl.ListPackageFilesOptions{ListOptions: o}, ctxOpt(ctx))
		})
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			out[f.FileName] = f
		}
	}
	return out, nil
}

// packageFile finds a file UploadAsset stored; nil if there is none.
func (c *Client) packageFile(ctx context.Context, owner, repo, tag, name string) (*gl.PackageFile, error) {
	pkgs, _, err := c.gl.Packages.ListProjectPackages(pid(owner, repo), &gl.ListProjectPackagesOptions{
		PackageType: gl.Ptr("generic"), PackageName: gl.Ptr(assetPackage), PackageVersion: gl.Ptr(tag)}, ctxOpt(ctx))
	if err != nil {
		return nil, convertError(err)
	}
	for _, pkg := range pkgs {
		if pkg.Name != assetPackage || pkg.Version != tag {
			continue
		}
		files, err := all(func(o gl.ListOptions) ([]*gl.PackageFile, *gl.Response, error) {
			return c.gl.Packages.ListPackageFiles(pid(owner, repo), pkg.ID, &gl.ListPackageFilesOptions{ListOptions: o}, ctxOpt(ctx))
		})
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			if f.FileName == name {
				return f, nil
			}
		}
	}
	return nil, nil
}

// deletePackageFile removes a file UploadAsset stored, and the package version
// once it is empty.
func (c *Client) deletePackageFile(ctx context.Context, owner, repo, tag, name string) error {
	pkgs, _, err := c.gl.Packages.ListProjectPackages(pid(owner, repo), &gl.ListProjectPackagesOptions{
		PackageType: gl.Ptr("generic"), PackageName: gl.Ptr(assetPackage), PackageVersion: gl.Ptr(tag)}, ctxOpt(ctx))
	if err != nil {
		return convertError(err)
	}
	for _, pkg := range pkgs {
		if pkg.Name != assetPackage || pkg.Version != tag {
			continue
		}
		files, err := all(func(o gl.ListOptions) ([]*gl.PackageFile, *gl.Response, error) {
			return c.gl.Packages.ListPackageFiles(pid(owner, repo), pkg.ID, &gl.ListPackageFilesOptions{ListOptions: o}, ctxOpt(ctx))
		})
		if err != nil {
			return err
		}
		left := 0
		for _, f := range files {
			if f.FileName != name {
				left++
				continue
			}
			if _, err := c.gl.Packages.DeletePackageFile(pid(owner, repo), pkg.ID, f.ID, ctxOpt(ctx)); err != nil {
				return convertError(err)
			}
		}
		if left == 0 {
			_, err := c.gl.Packages.DeleteProjectPackage(pid(owner, repo), pkg.ID, ctxOpt(ctx))
			return convertError(err)
		}
	}
	return nil
}

// do sends a request outside the SDK (streamed transfers), with the token as a
// bearer token, which net/http drops on a redirect to another host. A status
// above 299 becomes an *APIError.
func (c *Client) do(req *http.Request) (*http.Response, error) {
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 300 {
		return resp, nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	_ = resp.Body.Close()
	e := &gitoperationslib.APIError{Backend: b, StatusCode: resp.StatusCode}
	e.Message, e.Details = errorMessage(body)
	e.Err = refusal(e)
	return nil, e
}

// graphql runs a GraphQL query at the instance's endpoint (relative root
// included, which the SDK's own GraphQL client drops).
func (c *Client) graphql(ctx context.Context, query string, vars map[string]any, out any) error {
	payload, err := json.Marshal(map[string]any{"query": query, "variables": vars})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL()+"/api/graphql", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var res struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return fmt.Errorf("gitlab: graphql: %w", err)
	}
	if len(res.Errors) > 0 {
		msgs := make([]string, len(res.Errors))
		for i, e := range res.Errors {
			msgs[i] = e.Message
		}
		return &gitoperationslib.APIError{Backend: b, StatusCode: http.StatusUnprocessableEntity, Message: strings.Join(msgs, "; ")}
	}
	return json.Unmarshal(res.Data, out)
}

// releaseID is the GraphQL ID of a project's release.
func (c *Client) releaseID(ctx context.Context, owner, repo, tag string) (int64, error) {
	var out struct {
		Project *struct {
			Release *struct {
				ID string `json:"id"`
			} `json:"release"`
		} `json:"project"`
	}
	err := c.graphql(ctx, `query($p: ID!, $t: String!) { project(fullPath: $p) { release(tagName: $t) { id } } }`,
		map[string]any{"p": pid(owner, repo), "t": tag}, &out)
	if err != nil {
		return 0, err
	}
	if out.Project == nil || out.Project.Release == nil {
		return 0, notFound("release " + tag)
	}
	return gidNumber(out.Project.Release.ID)
}

// releaseIDs maps every release's tag to its ID.
func (c *Client) releaseIDs(ctx context.Context, owner, repo string) (map[string]int64, error) {
	ids := map[string]int64{}
	cursor := ""
	for {
		var out struct {
			Project *struct {
				Releases struct {
					PageInfo struct {
						HasNextPage bool   `json:"hasNextPage"`
						EndCursor   string `json:"endCursor"`
					} `json:"pageInfo"`
					Nodes []struct {
						ID      string `json:"id"`
						TagName string `json:"tagName"`
					} `json:"nodes"`
				} `json:"releases"`
			} `json:"project"`
		}
		vars := map[string]any{"p": pid(owner, repo)}
		if cursor != "" {
			vars["c"] = cursor
		}
		err := c.graphql(ctx, `query($p: ID!, $c: String) { project(fullPath: $p) { releases(first: 100, after: $c) {
			pageInfo { hasNextPage endCursor } nodes { id tagName } } } }`, vars, &out)
		if err != nil {
			return nil, err
		}
		if out.Project == nil {
			return nil, notFound("project " + pid(owner, repo))
		}
		for _, n := range out.Project.Releases.Nodes {
			id, err := gidNumber(n.ID)
			if err != nil {
				return nil, err
			}
			ids[n.TagName] = id
		}
		if !out.Project.Releases.PageInfo.HasNextPage {
			return ids, nil
		}
		cursor = out.Project.Releases.PageInfo.EndCursor
	}
}

// releaseTag finds the tag of the release of this ID.
func (c *Client) releaseTag(ctx context.Context, owner, repo string, id int64) (string, error) {
	ids, err := c.releaseIDs(ctx, owner, repo)
	if err != nil {
		return "", err
	}
	for tag, rid := range ids {
		if rid == id {
			return tag, nil
		}
	}
	return "", notFound("release " + strconv.FormatInt(id, 10))
}

// gidNumber reads the number of a GraphQL global ID (gid://gitlab/Release/42).
func gidNumber(gid string) (int64, error) {
	n, err := strconv.ParseInt(gid[strings.LastIndex(gid, "/")+1:], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("gitlab: unexpected global ID %q", gid)
	}
	return n, nil
}

func (c *Client) convertRelease(owner, repo string, id int64, rel *gl.Release) *gitoperationslib.Release {
	out := &gitoperationslib.Release{
		ID: id, TagName: rel.TagName, TargetCommitish: rel.Commit.ID, Name: rel.Name, Body: rel.Description,
		Author:     rel.Author.Username,
		HTMLURL:    c.BaseURL() + "/" + pid(owner, repo) + "/-/releases/" + url.PathEscape(rel.TagName),
		TarballURL: c.archiveURL(owner, repo, rel.TagName, "tar.gz"), ZipballURL: c.archiveURL(owner, repo, rel.TagName, "zip"),
		CreatedAt: timeOf(rel.CreatedAt), PublishedAt: timeOf(rel.ReleasedAt),
		Assets: []gitoperationslib.Asset{},
	}
	for _, l := range rel.Assets.Links {
		out.Assets = append(out.Assets, c.convertLink(l))
	}
	return out
}

// convertLink describes a release link. External is decided here: GitLab's own
// flag stays false for links to other hosts.
func (c *Client) convertLink(l *gl.ReleaseLink) gitoperationslib.Asset {
	a := gitoperationslib.Asset{ID: l.ID, Name: l.Name, DownloadURL: l.URL, External: !strings.HasPrefix(l.URL, c.BaseURL()+"/")}
	if l.DirectAssetURL != "" {
		a.DownloadURL = l.DirectAssetURL
	}
	return a
}
