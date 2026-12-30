package server

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/fattyatom/clusterdeck/internal/kube"
	"github.com/fattyatom/clusterdeck/internal/metrics"
)

// logs is the backend that keeps the logs of apps, or nil without one.
func (s *Server) logs() metrics.Logs {
	backend, _ := s.metrics.(metrics.Logs)
	return backend
}

type foundLogs struct {
	*metrics.FoundLogs
	Notices []string `json:"notices"`
}

// handleAppLogs answers with the lines of all containers of an app, those that
// are gone included.
func (s *Server) handleAppLogs(w http.ResponseWriter, r *http.Request) error {
	backend := s.logs()
	if backend == nil {
		return ErrNotSupported
	}
	params := r.URL.Query()
	start, end, err := metricsWindow(params, s.opts.Now())
	if err != nil {
		return errors.Join(kube.ErrInvalid, err)
	}
	q := metrics.LogSearch{Level: params.Get("level"), Text: strings.TrimSpace(params.Get("q")), Start: start, End: end}
	if q.Level != "" && q.Level != "warn" && q.Level != "error" {
		return fmt.Errorf("%w: level must be warn or error", kube.ErrInvalid)
	}
	if len(q.Text) > 200 {
		return fmt.Errorf("%w: q must be at most 200 characters", kube.ErrInvalid)
	}
	sources, notices, err := s.appSources(r)
	if err != nil {
		return err
	}
	q.Sources = sources
	found, err := backend.SearchLogs(r.Context(), q)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, foundLogs{found, notices})
	return nil
}

// appSources says where the lines and the warnings of the app in the path come from.
func (s *Server) appSources(r *http.Request) (sources []metrics.LogSource, notices []string, err error) {
	apps, notices, err := s.apps(r)
	if err != nil {
		return nil, nil, err
	}
	env, group := r.PathValue("env"), r.PathValue("group")
	sourceOf := logSources(apps)
	for _, a := range apps {
		if a.Env == env && a.Group == group {
			sources = append(sources, sourceOf(a))
		}
	}
	if len(sources) == 0 {
		return nil, nil, fmt.Errorf("%w: %s", kube.ErrInvalid, strings.Join(append([]string{"no app " + group + " in " + env}, notices...), "; "))
	}
	return sources, notices, nil
}

// logSources says where the lines of every app come from. A namespace that only
// one group uses is its own as a whole, with its jobs and hooks.
func logSources(apps []kube.App) func(kube.App) metrics.LogSource {
	groups := map[string]map[string]bool{}
	for _, a := range apps {
		if a.Stack == nil {
			if groups[a.Namespace] == nil {
				groups[a.Namespace] = map[string]bool{}
			}
			groups[a.Namespace][a.Group] = true
		}
	}
	return func(a kube.App) metrics.LogSource {
		if a.Stack != nil {
			return metrics.LogSource{Service: a.Name, Env: a.Env}
		}
		source := metrics.LogSource{Namespace: a.Namespace}
		if len(groups[a.Namespace]) > 1 {
			for _, w := range a.Workloads {
				source.Workloads = append(source.Workloads, w.Name)
			}
		}
		return source
	}
}
