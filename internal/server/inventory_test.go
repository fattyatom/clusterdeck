package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fattyatom/clusterdeck/internal/platform"
	"github.com/fattyatom/clusterdeck/internal/release"
)

type inventory struct {
	Apps    []platform.App `json:"apps"`
	Notices []string       `json:"notices"`
}

func readJSON[T any](t *testing.T, s http.Handler, path string) T {
	t.Helper()
	rec := do(s, "GET", path, "", nil)
	var out T
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d %s (%v)", path, rec.Code, rec.Body, err)
	}
	return out
}

func TestInventoryHasTheAppsOfBothPlatforms(t *testing.T) {
	s, _, _, _ := newServer(Options{Docker: fakeDocker{}})
	got := readJSON[inventory](t, s, "/api/inventory")
	if len(got.Apps) != 2 || got.Apps[0].Platform != "kubernetes" || got.Apps[0].Name != "a" || got.Apps[1].Platform != "docker" || got.Apps[1].Name != "testing-web" {
		t.Fatalf("apps = %+v", got.Apps)
	}
	if got.Notices == nil || len(got.Notices) != 0 {
		t.Fatalf("notices = %#v", got.Notices)
	}
	s, _, _, _ = newServer(Options{})
	if got := readJSON[inventory](t, s, "/api/inventory"); len(got.Apps) != 1 || len(got.Notices) != 0 {
		t.Fatalf("without Docker = %+v", got)
	}
}

func TestInventoryOutlivesOnePlatform(t *testing.T) {
	s, _, _, logs := newServer(Options{Docker: fakeDocker{err: errors.New("no route")}})
	got := readJSON[inventory](t, s, "/api/inventory")
	if len(got.Apps) != 1 || got.Apps[0].Platform != "kubernetes" || len(got.Notices) != 1 || got.Notices[0] != "Docker apps could not be read: no route" {
		t.Fatalf("without doco-cd = %+v", got)
	}
	if !strings.Contains(logs.String(), "no route") {
		t.Errorf("the failure is not logged: %s", logs)
	}

	s, cluster, _, _ := newServer(Options{Docker: fakeDocker{}})
	cluster.appsErr = errors.New("no cluster")
	got = readJSON[inventory](t, s, "/api/inventory")
	if len(got.Apps) != 1 || got.Apps[0].Platform != "docker" || len(got.Notices) != 1 || !strings.Contains(got.Notices[0], "Kubernetes apps could not be read") {
		t.Fatalf("without the cluster = %+v", got)
	}

	for name, opts := range map[string]Options{"both down": {Docker: fakeDocker{err: errors.New("no route")}}, "the only one down": {}} {
		s, cluster, _, _ := newServer(opts)
		cluster.appsErr = errors.New("no cluster")
		if rec := do(s, "GET", "/api/inventory", "", nil); rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "no cluster") {
			t.Errorf("%s = %d %s", name, rec.Code, rec.Body)
		}
	}
}

type history struct {
	Releases []platform.Release `json:"releases"`
	Notices  []string           `json:"notices"`
}

func TestHistoryJoinsBothPlatformsNewestFirst(t *testing.T) {
	at := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	recorded := &fakeReleases{list: release.List{Notices: []string{"read from memory"}, Releases: []release.Release{
		{ID: "older", Application: "shop-testing", StartedAt: at.Add(-time.Hour)}, {ID: "newer", Application: "shop-testing", StartedAt: at.Add(time.Hour)},
	}}}
	s, _, _, _ := newServer(Options{Releases: recorded, Stacks: &fakeStacks{}})
	got := readJSON[history](t, s, "/api/history?app=docker/testing-web&app=shop-testing")
	var ids []string
	for _, r := range got.Releases {
		ids = append(ids, r.ID)
	}
	if want := []string{"newer", "abc1234", "older"}; !slices.Equal(ids, want) {
		t.Fatalf("releases = %v, want %v", ids, want)
	}
	if !slices.Equal(recorded.asked, []string{"shop-testing"}) {
		t.Errorf("asked the records for %v", recorded.asked)
	}
	if !slices.Equal(got.Notices, []string{"read from memory"}) {
		t.Errorf("notices = %v", got.Notices)
	}
}

func TestHistorySaysWhatIsMissing(t *testing.T) {
	s, _, _, _ := newServer(Options{Releases: &fakeReleases{}, Stacks: &fakeStacks{err: errors.New("GitHub is down")}})
	got := readJSON[history](t, s, "/api/history?app=docker/testing-web&app=shop-testing")
	if got.Releases == nil || len(got.Notices) != 1 || got.Notices[0] != "docker/testing-web: GitHub is down" {
		t.Fatalf("a failed read = %+v", got)
	}
	s, _, _, _ = newServer(Options{})
	got = readJSON[history](t, s, "/api/history?app=docker/testing-web&app=shop-testing")
	if len(got.Notices) != 2 {
		t.Fatalf("with neither configured = %+v", got)
	}
}

func TestHistoryRefusesABadList(t *testing.T) {
	s, _, _, _ := newServer(Options{Stacks: &fakeStacks{}})
	for _, query := range []string{"", "?app=", "?" + strings.Repeat("app=docker/a&", 21)} {
		if rec := do(s, "GET", "/api/history"+query, "", nil); rec.Code != http.StatusBadRequest {
			t.Errorf("%q = %d %s", query, rec.Code, rec.Body)
		}
	}
}

func TestInventoryAndHistoryNeedAUser(t *testing.T) {
	s, _, _, _ := newServer(Options{AuthHeader: "X-Forwarded-Email"})
	for _, path := range []string{"/api/inventory", "/api/history?app=a"} {
		if rec := do(s, "GET", path, "", nil); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s = %d", path, rec.Code)
		}
	}
}
