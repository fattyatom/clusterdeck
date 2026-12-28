package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fattyatom/clusterdeck/internal/kube"
	"github.com/fattyatom/clusterdeck/internal/metrics"
)

type fakeLogs struct {
	fakeMetrics
	asked metrics.LogSearch
	err   error
	left  []metrics.ErrorCount // what CountErrors answers instead
	quiet bool
}

func (f *fakeLogs) CountLogs(_ context.Context, filter string, start, end time.Time) (int64, error) {
	if f.quiet || filter != "" || end.Sub(start) != time.Hour {
		return 0, nil
	}
	return 12, nil
}

func (f *fakeLogs) SearchLogs(_ context.Context, q metrics.LogSearch) (*metrics.FoundLogs, error) {
	f.asked = q
	return &metrics.FoundLogs{Lines: []metrics.FoundLine{{Text: "hello"}}}, f.err
}

// CountErrors answers with one more error for each hour asked about.
func (f *fakeLogs) CountErrors(_ context.Context, start, end time.Time) ([]metrics.ErrorCount, error) {
	n := int64(end.Sub(start).Hours())
	if f.left != nil {
		return f.left, f.err
	}
	out := []metrics.ErrorCount{{Namespace: "shop", Pod: "a-gone", Count: n, Last: end.Add(-10 * time.Minute)}, {Namespace: "shop", Pod: "a-1", Count: 1, Last: end.Add(-time.Hour)}, {Namespace: "system", Pod: "a-1", Count: 9, Last: end}}
	if n > 24 {
		out = append(out, metrics.ErrorCount{Service: "web", Env: "testing", Count: 7, Last: end.Add(-48 * time.Hour)})
	}
	return out, f.err
}

func TestErrorsAreThoseOfAppsInThePastHourDayAndWeek(t *testing.T) {
	at := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	answer := func(cluster *fakeCluster, backend metrics.Provider) (int, []*appErrors) {
		s := New(cluster, backend, Options{Docker: fakeDocker{}, HideNamespaces: []string{"system"}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return at }})
		rec := do(s, "GET", "/api/errors", "", nil)
		var got errorList
		json.Unmarshal(rec.Body.Bytes(), &got)
		return rec.Code, got.Errors
	}
	code, got := answer(&fakeCluster{}, &fakeLogs{})
	if code != http.StatusOK || len(got) != 2 {
		t.Fatalf("errors: %d %+v, want the two apps that logged some", code, got)
	}
	shop, web := got[0], got[1]
	if shop.Owner.Group != "shop" || shop.Hour != 2 || shop.Day != 25 || shop.Week != 169 || !shop.Last.Equal(at.Add(-10*time.Minute)) {
		t.Errorf("shop = %+v", shop)
	}
	if web.Owner.Group != "web" || web.Owner.Env != "testing" || web.Hour != 0 || web.Day != 0 || web.Week != 7 {
		t.Errorf("web = %+v", web)
	}
	if code, got := answer(&fakeCluster{}, &fakeMetrics{}); code != http.StatusOK || got == nil || len(got) != 0 {
		t.Errorf("without logs: %d %+v, want an empty list", code, got)
	}
	if code, _ := answer(&fakeCluster{}, &fakeLogs{err: metrics.ErrNoAnswer}); code < 500 {
		t.Errorf("a backend that fails: %d", code)
	}
	if code, _ := answer(&fakeCluster{appsErr: errors.New("no apps")}, &fakeLogs{}); code < 500 {
		t.Errorf("without apps: %d", code)
	}
}

// placed is a cluster with apps of these groups, by namespace.
type placed struct {
	fakeCluster
	groups map[string][]string
}

func (p *placed) Apps(context.Context) ([]kube.App, error, error) {
	var out []kube.App
	for ns, groups := range p.groups {
		for _, g := range groups {
			out = append(out, kube.App{Name: g, Namespace: ns, Env: "production", Group: g, Workloads: []kube.Workload{{Kind: "Deployment", Name: g}}})
		}
	}
	return out, nil, nil
}

func TestEveryErrorIsCountedSomewhere(t *testing.T) {
	cluster := &placed{groups: map[string][]string{"shop": {"shop"}, "shared": {"blog", "search"}}}
	counts := []metrics.ErrorCount{
		{Namespace: "shop", Pod: "nightly-copy-1", Count: 2},
		{Namespace: "shared", Pod: "blog-1", Count: 3},
		{Namespace: "shared", Pod: "nightly-copy-1", Env: "production", Count: 4},
		{Namespace: "shared", Pod: "nightly-copy-2", Env: "production", Count: 1},
		{Service: "nas", Env: "production", Count: 5},
		{Count: 6},
	}
	s := New(cluster, &fakeLogs{left: counts}, Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	var got errorList
	json.Unmarshal(do(s, "GET", "/api/errors", "", nil).Body.Bytes(), &got)
	weeks := map[string]int64{}
	for _, e := range got.Errors {
		name := e.Name
		if e.Owner == nil {
			name += " alone"
		}
		weeks[name] += e.Week
	}
	want := map[string]int64{"shop": 2, "blog": 3, "shared alone": 5, "nas alone": 5, "unknown alone": 6}
	if !maps.Equal(weeks, want) || len(got.Errors) != len(want) {
		t.Errorf("counted %v, want %v, each in a row of its own", weeks, want)
	}
	if len(got.Notices) != 0 {
		t.Errorf("notices = %q", got.Notices)
	}
}

func TestErrorsSayWhenTheyMayBeIncomplete(t *testing.T) {
	s := New(&fakeCluster{}, &fakeLogs{quiet: true}, Options{Docker: fakeDocker{err: errors.New("no answer")}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	var got errorList
	json.Unmarshal(do(s, "GET", "/api/errors", "", nil).Body.Bytes(), &got)
	if len(got.Notices) != 2 || got.Notices[0] != "Docker: no answer" || !strings.Contains(got.Notices[1], "Nothing has logged a line in the past hour") {
		t.Errorf("notices = %q, want that Docker did not answer and that no logs arrive", got.Notices)
	}
}

func TestTheLogsOfAnAppAloneInItsNamespaceAreAllOfIt(t *testing.T) {
	backend := &fakeLogs{}
	s := New(&placed{groups: map[string][]string{"shop": {"shop"}, "shared": {"blog", "search"}}}, backend, Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	for path, want := range map[string]metrics.LogSource{
		"/api/apps/production/shop/logs": {Namespace: "shop"},
		"/api/apps/production/blog/logs": {Namespace: "shared", Workloads: []string{"blog"}},
	} {
		if do(s, "GET", path, "", nil); !reflect.DeepEqual(backend.asked.Sources, []metrics.LogSource{want}) {
			t.Errorf("%s asked for %+v, want %+v", path, backend.asked.Sources, want)
		}
	}
}

func TestAppLogs(t *testing.T) {
	at := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	backend := &fakeLogs{}
	s := New(&fakeCluster{}, backend, Options{Docker: fakeDocker{}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return at }})
	get := func(path string) (int, string) {
		rec := do(s, "GET", path, "", nil)
		return rec.Code, rec.Body.String()
	}

	if code, body := get("/api/apps/production/shop/logs?range=1h&level=error&q=+timeout+"); code != http.StatusOK || !strings.Contains(body, `"text":"hello"`) {
		t.Fatalf("logs: %d %s", code, body)
	}
	q := backend.asked
	if len(q.Sources) != 1 || q.Sources[0].Namespace != "shop" || q.Sources[0].Workloads != nil || q.Level != "error" || q.Text != "timeout" || !q.End.Equal(at) || !q.Start.Equal(at.Add(-time.Hour)) {
		t.Errorf("asked for %+v", q)
	}
	if code, _ := get("/api/apps/testing/web/logs"); code != http.StatusOK || len(backend.asked.Sources) != 1 || backend.asked.Sources[0].Service != "web" || backend.asked.Sources[0].Env != "testing" {
		t.Errorf("a Docker app: %d, asked for %+v", code, backend.asked)
	}
	for _, path := range []string{"/api/apps/production/nothing/logs", "/api/apps/staging/shop/logs", "/api/apps/production/shop/logs?range=1y", "/api/apps/production/shop/logs?level=loud", "/api/apps/production/shop/logs?q=" + strings.Repeat("x", 201)} {
		backend.asked = metrics.LogSearch{}
		if code, _ := get(path); code != http.StatusBadRequest || backend.asked.Sources != nil {
			t.Errorf("%.60s = %d, want 400 and nothing asked", path, code)
		}
	}
	backend.err = metrics.ErrNoAnswer
	if code, _ := get("/api/apps/production/shop/logs"); code < 500 {
		t.Errorf("a backend that fails: %d", code)
	}
}

func TestAppLogsSayWhatCouldNotBeRead(t *testing.T) {
	s := New(&fakeCluster{}, &fakeLogs{}, Options{Docker: fakeDocker{err: errors.New("no answer")}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if rec := do(s, "GET", "/api/apps/testing/web/logs", "", nil); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Docker: no answer") {
		t.Errorf("an app that may be on Docker = %d %s, want that Docker gave no answer", rec.Code, rec.Body)
	}
	if rec := do(s, "GET", "/api/apps/production/shop/logs", "", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"notices":["Docker: no answer"]`) {
		t.Errorf("an app of the cluster = %d %s, want its lines and the notice", rec.Code, rec.Body)
	}
}

func TestAppLogsNeedABackendThatHasThem(t *testing.T) {
	for want, backend := range map[bool]metrics.Provider{true: &fakeLogs{}, false: &fakeMetrics{}} {
		s := New(&fakeCluster{}, backend, Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
		if body := do(s, "GET", "/api/config", "", nil).Body.String(); strings.Contains(body, `"appLogs":true`) != want {
			t.Errorf("config = %s, want appLogs %v", body, want)
		}
		if code := do(s, "GET", "/api/apps/production/shop/logs", "", nil).Code; (code == http.StatusOK) != want {
			t.Errorf("logs = %d", code)
		}
	}
}
