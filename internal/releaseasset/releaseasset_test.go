package releaseasset

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jeanfrancoisgratton/gitoperationslib"
)

// fake answers GetByTag and ListAssets only; any other call panics on the nil
// embedded interface.
type fake struct {
	gitoperationslib.Releases
	release   gitoperationslib.Release
	getErr    error
	all       []gitoperationslib.Asset // what ListAssets pages through
	perPage   int
	listCalls int
	listErr   error
}

func (f *fake) GetByTag(_ context.Context, _, _, _ string) (*gitoperationslib.Release, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	rel := f.release
	return &rel, nil
}

func (f *fake) ListAssets(_ context.Context, _, _ string, releaseID int64, opts gitoperationslib.ListOptions) (gitoperationslib.Page[gitoperationslib.Asset], error) {
	f.listCalls++
	if f.listErr != nil {
		return gitoperationslib.Page[gitoperationslib.Asset]{}, f.listErr
	}
	if releaseID != f.release.ID {
		return gitoperationslib.Page[gitoperationslib.Asset]{}, errors.New("wrong release ID")
	}
	size := f.perPage
	if size == 0 {
		size = len(f.all)
	}
	start := max(opts.Page-1, 0) * size
	end := min(start+size, len(f.all))
	page := gitoperationslib.Page[gitoperationslib.Asset]{Items: f.all[start:end]}
	if end < len(f.all) {
		page.NextPage = max(opts.Page, 1) + 1
	}
	return page, nil
}

func asset(id int64, name string) gitoperationslib.Asset {
	return gitoperationslib.Asset{ID: id, Name: name}
}

func find(f *fake, name string) (*gitoperationslib.Release, *gitoperationslib.Asset, error) {
	return Find(context.Background(), f, gitoperationslib.BackendForgejo, "acme", "widget", "v1", name)
}

func TestFindEmbedded(t *testing.T) {
	f := &fake{release: gitoperationslib.Release{ID: 7, Assets: []gitoperationslib.Asset{asset(1, "a.tar.gz"), asset(2, "SUMS")}}}
	rel, a, err := find(f, "SUMS")
	if err != nil || rel.ID != 7 || a.ID != 2 {
		t.Fatalf("got %+v %+v %v", rel, a, err)
	}
	if f.listCalls != 0 {
		t.Errorf("ListAssets called %d times for an embedded asset", f.listCalls)
	}
	// Exact and case-sensitive.
	if _, _, err := find(f, "sums"); !errors.Is(err, gitoperationslib.ErrAssetNotFound) {
		t.Errorf("case-insensitive match: err = %v", err)
	}
}

func TestFindFallsBackToTheFullList(t *testing.T) {
	f := &fake{
		release: gitoperationslib.Release{ID: 7, Assets: []gitoperationslib.Asset{asset(1, "a")}},
		all:     []gitoperationslib.Asset{asset(1, "a"), asset(2, "b"), asset(3, "c"), asset(4, "late")},
		perPage: 2,
	}
	_, a, err := find(f, "late")
	if err != nil || a.ID != 4 {
		t.Fatalf("got %+v %v", a, err)
	}
	if f.listCalls != 2 {
		t.Errorf("ListAssets called %d times, want 2 pages", f.listCalls)
	}
	f.listCalls = 0
	_, _, err = find(f, "nope")
	if !errors.Is(err, gitoperationslib.ErrAssetNotFound) {
		t.Fatalf("err = %v", err)
	}
	for _, want := range []string{"forgejo", `"nope"`, `"v1"`, "acme/widget"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
	if gitoperationslib.IsNotFound(err) {
		t.Error("a missing asset is not an HTTP 404")
	}
}

func TestFindAmbiguous(t *testing.T) {
	f := &fake{release: gitoperationslib.Release{ID: 7, Assets: []gitoperationslib.Asset{asset(5, "dup"), asset(6, "x"), asset(9, "dup")}}}
	_, _, err := find(f, "dup")
	if !errors.Is(err, gitoperationslib.ErrAmbiguousAsset) || !strings.Contains(err.Error(), "[5 9]") {
		t.Errorf("err = %v", err)
	}
	// Duplicates only visible in the full list.
	f = &fake{release: gitoperationslib.Release{ID: 7}, all: []gitoperationslib.Asset{asset(5, "dup"), asset(9, "dup")}}
	if _, _, err := find(f, "dup"); !errors.Is(err, gitoperationslib.ErrAmbiguousAsset) {
		t.Errorf("full list: err = %v", err)
	}
}

func TestFindPropagatesErrors(t *testing.T) {
	boom := errors.New("boom")
	if _, _, err := find(&fake{getErr: boom}, "x"); !errors.Is(err, boom) {
		t.Errorf("GetByTag error lost: %v", err)
	}
	if _, _, err := find(&fake{release: gitoperationslib.Release{ID: 7}, listErr: boom}, "x"); !errors.Is(err, boom) {
		t.Errorf("ListAssets error lost: %v", err)
	}
}
