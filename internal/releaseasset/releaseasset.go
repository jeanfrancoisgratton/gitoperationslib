// Package releaseasset finds a release asset by its file name, for the
// backends' Releases.DownloadAssetByName.
package releaseasset

import (
	"context"
	"fmt"

	"github.com/jeanfrancoisgratton/gitoperationslib"
	"github.com/jeanfrancoisgratton/gitoperationslib/internal/partial"
)

// Find returns the release of tag and its asset called name, matched exactly
// and case-sensitively.
//
// The assets embedded in the release are tried first. When none matches, the
// release's asset list is read page by page and tried again, in case the
// embedded list is shorter than the full one. Several assets of the name are
// ErrAmbiguousAsset, never a pick of the first: they may be different files.
// No asset of the name is ErrAssetNotFound.
func Find(ctx context.Context, rels gitoperationslib.Releases, backend gitoperationslib.Backend, owner, repo, tag, name string) (*gitoperationslib.Release, *gitoperationslib.Asset, error) {
	rel, err := rels.GetByTag(ctx, owner, repo, tag)
	if err != nil {
		return nil, nil, err
	}
	assets := rel.Assets
	matches := named(assets, name)
	if len(matches) == 0 {
		assets, err = partial.Collect(ctx, func(ctx context.Context, opts gitoperationslib.ListOptions) (gitoperationslib.Page[gitoperationslib.Asset], error) {
			return rels.ListAssets(ctx, owner, repo, rel.ID, opts)
		})
		if err != nil {
			return nil, nil, err
		}
		matches = named(assets, name)
	}
	switch len(matches) {
	case 0:
		return nil, nil, fmt.Errorf("%s: asset %q of release %q in %s/%s: %w", backend, name, tag, owner, repo, gitoperationslib.ErrAssetNotFound)
	case 1:
		return rel, &assets[matches[0]], nil
	}
	ids := make([]int64, len(matches))
	for i, m := range matches {
		ids[i] = assets[m].ID
	}
	return nil, nil, fmt.Errorf("%s: asset %q of release %q in %s/%s, IDs %v: %w", backend, name, tag, owner, repo, ids, gitoperationslib.ErrAmbiguousAsset)
}

// named returns the indexes of the assets called name.
func named(assets []gitoperationslib.Asset, name string) []int {
	var found []int
	for i := range assets {
		if assets[i].Name == name {
			found = append(found, i)
		}
	}
	return found
}
