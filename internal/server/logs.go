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

// sourcesOf says where the lines and the warnings of what the path names come from.
type sourcesOf func(r *http.Request) (sources []metrics.LogSource, notices []string, err error)

// about makes one handler for apps and for containers.
func about(h func(http.ResponseWriter, *http.Request, sourcesOf) error, from sourcesOf) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error { return h(w, r, from) }
}

// handleFoundLogs answers with the lines of an app or a container, also when it is gone.
func (s *Server) handleFoundLogs(w http.ResponseWriter, r *http.Request, from sourcesOf) error {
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
	sources, notices, err := from(r)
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

// appSources are those of every container of an app.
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

// containerSources are those of one pod. The lines of Docker name only their app.
func (s *Server) containerSources(r *http.Request) ([]metrics.LogSource, []string, error) {
	apps, notices, err := s.apps(r)
	if err != nil {
		return nil, nil, err
	}
	for _, a := range apps {
		if a.Stack != nil && a.Namespace == r.PathValue("ns") {
			source := logSources(apps)(a)
			source.Containers = []string{r.PathValue("name")}
			return []metrics.LogSource{source}, append(notices, "The lines of Docker do not say which container wrote them, so these are of all containers of "+a.Name+"."), nil
		}
	}
	return []metrics.LogSource{{Namespace: r.PathValue("ns"), Pod: r.PathValue("name")}}, notices, nil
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
			source := metrics.LogSource{Service: a.Name, Env: a.Env}
			for _, w := range a.Workloads {
				for _, p := range w.Pods {
					source.Containers = append(source.Containers, p.Name)
				}
			}
			return source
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
