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

	"github.com/fattyatom/clusterdeck/internal/metrics"
)

type fakeUsage struct {
	fakeMetrics
	sources []metrics.LogSource
	window  time.Duration
	err     error
}

func (f *fakeUsage) Usage(_ context.Context, sources []metrics.LogSource, start, end time.Time) (*metrics.Usage, error) {
	f.sources, f.window = sources, end.Sub(start)
	return &metrics.Usage{CPU: []metrics.Series{{Label: "a-1"}}, Memory: []metrics.Series{}}, f.err
}

func TestUsageOfAppsAndContainers(t *testing.T) {
	backend := &fakeUsage{}
	s := New(&fakeCluster{}, backend, Options{Docker: fakeDocker{}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	for path, want := range map[string]metrics.LogSource{
		"/api/apps/production/shop/usage?range=1h":                     {Namespace: "shop"},
		"/api/containers/shop/a-1/usage?range=1h":                      {Namespace: "shop", Pod: "a-1"},
		"/api/containers/testing-web/testing-web-web-1/usage?range=1h": {Service: "web", Env: "testing", Containers: []string{"testing-web-web-1"}},
	} {
		rec := do(s, "GET", path, "", nil)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"cpu":[{"label":"a-1"`) || len(backend.sources) != 1 || !reflect.DeepEqual(backend.sources[0], want) || backend.window != time.Hour {
			t.Errorf("%s = %d %s, asked for %+v over %s", path, rec.Code, rec.Body, backend.sources, backend.window)
		}
	}
	if do(s, "GET", "/api/apps/testing/web/usage", "", nil); len(backend.sources) != 1 || len(backend.sources[0].Containers) < 2 {
		t.Errorf("a Docker app asked for %+v, want all of its containers", backend.sources)
	}
	if rec := do(s, "GET", "/api/apps/production/shop/usage?range=1y", "", nil); rec.Code != http.StatusBadRequest {
		t.Errorf("an unknown range = %d", rec.Code)
	}
	backend.err = errors.New("away")
	if rec := do(s, "GET", "/api/apps/production/shop/usage", "", nil); rec.Code < 500 {
		t.Errorf("a backend that fails = %d", rec.Code)
	}
}

func TestUsageNeedsABackendThatHasIt(t *testing.T) {
	for want, backend := range map[bool]metrics.Provider{true: &fakeUsage{}, false: metrics.None{}} {
		s := New(&fakeCluster{}, backend, Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
		if body := do(s, "GET", "/api/config", "", nil).Body.String(); strings.Contains(body, `"usage":true`) != want {
			t.Errorf("config = %s, want usage %v", body, want)
		}
		if code := do(s, "GET", "/api/apps/production/shop/usage", "", nil).Code; (code == http.StatusOK) != want {
			t.Errorf("usage = %d", code)
		}
	}
}
