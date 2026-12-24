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
	apps, _, err := s.apps(r)
	if err != nil {
		return err
	}
	env, group := r.PathValue("env"), r.PathValue("group")
	for _, a := range apps {
		if a.Env != env || a.Group != group {
			continue
		}
		if a.Stack != nil {
			q.Sources = append(q.Sources, metrics.LogSource{Service: a.Name, Env: a.Env})
			continue
		}
		source := metrics.LogSource{Namespace: a.Namespace}
		for _, wl := range a.Workloads {
			source.Workloads = append(source.Workloads, wl.Name)
		}
		q.Sources = append(q.Sources, source)
	}
	if len(q.Sources) == 0 {
		return fmt.Errorf("%w: no app %s in %s", kube.ErrInvalid, group, env)
	}
	found, err := backend.SearchLogs(r.Context(), q)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, found)
	return nil
}
