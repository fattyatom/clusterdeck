package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/fattyatom/clusterdeck/internal/release"
)

func readActivity(t *testing.T, s http.Handler) release.Activity {
	t.Helper()
	rec := do(s, "GET", "/api/activity", "", authed)
	var got release.Activity
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("activity = %d %s (%v)", rec.Code, rec.Body, err)
	}
	return got
}

func TestActivityHoldsTheRunsOfDocker(t *testing.T) {
	s, _, _, _ := newServer(Options{Docker: fakeDocker{}, Releases: &fakeReleases{}, AuthHeader: "X-Forwarded-Email", AllowedUsers: []string{"me@example.com"}})
	if rec := do(s, "GET", "/api/activity", "", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out = %d, want 401", rec.Code)
	}
	got := readActivity(t, s)
	if len(got.Queued) != 1 || !slices.Equal(got.Notices, []string{"careful", "Docker: Runs: no"}) {
		t.Errorf("activity = %+v, want the releases too", got)
	}
	var keys []string
	for _, l := range got.Lines {
		keys = append(keys, l.Key)
	}
	if !slices.Equal(keys, []string{"broke-shop", "all", "mended"}) {
		t.Fatalf("lines = %v, want an app that is still broken first, and then the last day", keys)
	}
	broke, all, mended := got.Lines[0], got.Lines[1], got.Lines[2]
	if broke.App != "shop" || broke.Group != "shop" || broke.Env != "testing" || broke.Detail != "no image" || broke.Status.Icon != "✕" || broke.Status.Text != "failed" {
		t.Errorf("a run that broke one app = %+v", broke)
	}
	if all.App != "2 stacks" || all.Group != "" || all.Env != "Docker" || !strings.Contains(all.Change, "poll") || all.At == nil {
		t.Errorf("a run of every app = %+v", all)
	}
	if mended.App != "testing-gone" || mended.Group != "" {
		t.Errorf("a run of an app that is gone = %+v, want no link", mended)
	}
}

func TestActivityWithoutDockerOrReleases(t *testing.T) {
	s, _, _, _ := newServer(Options{Docker: fakeDocker{}})
	if got := readActivity(t, s); len(got.Lines) != 3 {
		t.Errorf("only doco-cd = %+v", got)
	}
	s, _, _, logs := newServer(Options{Docker: fakeDocker{err: errors.New("no answer")}})
	if got := readActivity(t, s); got.Lines == nil || !slices.Equal(got.Notices, []string{"Docker: no answer"}) {
		t.Errorf("doco-cd is down = %+v", got)
	}
	if !strings.Contains(logs.String(), "no answer") {
		t.Errorf("log = %q, want the reason", logs)
	}
	s, _, _, _ = newServer(Options{Releases: &fakeReleases{}})
	if got := readActivity(t, s); !slices.Equal(got.Notices, []string{"careful"}) {
		t.Errorf("only releases = %+v", got)
	}
}
