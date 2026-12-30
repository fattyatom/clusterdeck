package server

import (
	"context"
	"errors"
	"io"
	"log/slog"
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
}

func (f *fakeLogs) SearchLogs(_ context.Context, q metrics.LogSearch) (*metrics.FoundLogs, error) {
	f.asked = q
	return &metrics.FoundLogs{Lines: []metrics.FoundLine{{Text: "hello"}}}, f.err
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

func TestContainerLogs(t *testing.T) {
	backend := &fakeLogs{}
	s := New(&fakeCluster{}, backend, Options{Docker: fakeDocker{}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	rec := do(s, "GET", "/api/containers/other/gone-1/logs?level=error", "", nil)
	if want := (metrics.LogSource{Namespace: "other", Pod: "gone-1"}); rec.Code != http.StatusOK || len(backend.asked.Sources) != 1 || !reflect.DeepEqual(backend.asked.Sources[0], want) || backend.asked.Level != "error" {
		t.Errorf("a pod, also one that is gone or of no app = %d, asked for %+v", rec.Code, backend.asked)
	}
	rec = do(s, "GET", "/api/containers/testing-web/testing-web-web-1/logs", "", nil)
	if rec.Code != http.StatusOK || backend.asked.Sources[0].Service != "web" || backend.asked.Sources[0].Env != "testing" || !strings.Contains(rec.Body.String(), "all containers of web") {
		t.Errorf("a Docker container = %d %s, asked for %+v, want the lines of its app and a word about that", rec.Code, rec.Body, backend.asked)
	}
}
