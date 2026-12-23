package stack

import (
	"errors"
	"reflect"
	"testing"

	"github.com/fattyatom/clusterdeck/internal/gitops"
	"github.com/fattyatom/clusterdeck/internal/platform"
)

func TestVersionsAreReleasesToo(t *testing.T) {
	r, git := newRollbacks()
	git.versions = []gitops.StackVersion{
		{Revision: "3333333", Title: "Update shop to 3", At: taken, Images: []string{"example/shop:3"}},
		{Revision: "2222222", Title: "Update shop to 2", At: taken, Running: true},
		{Revision: "1111111", Title: "Add shop", At: taken},
	}
	got, err := r.Releases(ctx, "testing-shop")
	if err != nil {
		t.Fatal(err)
	}
	rel := func(rev, title, state string, images ...string) platform.Release {
		return platform.Release{ID: rev, Platform: "docker", ReleasedAs: "docker/testing-shop", Revision: rev, Title: title, At: taken, State: state,
			URL: "https://github.com/acme/infra/commit/" + rev, Images: images}
	}
	want := []platform.Release{
		rel("3333333", "Update shop to 3", "merged", "example/shop:3"),
		rel("2222222", "Update shop to 2", "applied"),
		rel("1111111", "Add shop", "superseded"),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func TestWithoutKnowingWhatRunsNoReleaseIsSaidToHaveRun(t *testing.T) {
	r, git := newRollbacks()
	git.versions = []gitops.StackVersion{{Revision: "2222222"}, {Revision: "1111111"}}
	got, err := r.Releases(ctx, "testing-shop")
	if err != nil || len(got) != 2 || got[0].State != "merged" || got[1].State != "merged" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestReleasesThatCannotBeRead(t *testing.T) {
	r, git := newRollbacks()
	if _, err := r.Releases(ctx, "testing-other"); err == nil {
		t.Error("a stack that is not in the deployment file has releases")
	}
	git.err = errors.New("GitHub is down")
	if _, err := r.Releases(ctx, "testing-shop"); err == nil {
		t.Error("a failed read is an empty list")
	}
}
