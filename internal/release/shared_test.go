package release

import (
	"reflect"
	"testing"
	"time"

	"github.com/fattyatom/clusterdeck/internal/platform"
)

func TestSharedRelease(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	r := Release{
		ID: "testing-shop-abc", Env: "testing", App: "shop", Application: "shop-testing", Revision: "abc", StartedAt: at,
		State: StateRollingOut, Message: "synced", Images: []string{"example/shop:2"},
		Merged: &Merge{Title: "Update shop", URL: "https://example.com/pull/1", By: "sam", At: at.Add(-time.Minute)},
	}
	want := platform.Release{
		ID: "testing-shop-abc", Platform: "kubernetes", ReleasedAs: "shop-testing", Revision: "abc", At: at,
		State: "rolling-out", Message: "synced", Images: []string{"example/shop:2"},
		Title: "Update shop", URL: "https://example.com/pull/1", By: "sam",
	}
	if got := r.Shared(); !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
	r.Merged = nil
	if got := r.Shared(); got.Title != "" || got.URL != "" || got.ID != r.ID {
		t.Fatalf("before its merge is known = %+v", got)
	}
}
