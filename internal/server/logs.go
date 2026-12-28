package server

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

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
	apps, notices, err := s.apps(r)
	if err != nil {
		return err
	}
	env, group := r.PathValue("env"), r.PathValue("group")
	for _, a := range apps {
		if a.Env == env && a.Group == group {
			q.Sources = append(q.Sources, logSource(a))
		}
	}
	if len(q.Sources) == 0 {
		return fmt.Errorf("%w: %s", kube.ErrInvalid, strings.Join(append([]string{"no app " + group + " in " + env}, notices...), "; "))
	}
	found, err := backend.SearchLogs(r.Context(), q)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, foundLogs{found, notices})
	return nil
}

func logSource(a kube.App) metrics.LogSource {
	if a.Stack != nil {
		return metrics.LogSource{Service: a.Name, Env: a.Env}
	}
	source := metrics.LogSource{Namespace: a.Namespace}
	for _, w := range a.Workloads {
		source.Workloads = append(source.Workloads, w.Name)
	}
	return source
}

// appErrors is how many errors an app logged in the past hour, day and week.
type appErrors struct {
	Owner *kube.Owner `json:"owner"`
	Hour  int64       `json:"hour"`
	Day   int64       `json:"day"`
	Week  int64       `json:"week"`
	Last  time.Time   `json:"last"`
}

// handleErrors lists the apps that logged errors in the past week, the latest
// one first. It is empty when nothing keeps logs.
func (s *Server) handleErrors(w http.ResponseWriter, r *http.Request) error {
	out := []*appErrors{}
	backend := s.logs()
	if backend == nil {
		writeJSON(w, http.StatusOK, out)
		return nil
	}
	apps, _, err := s.apps(r)
	if err != nil {
		return err
	}
	now := s.opts.Now()
	names := []string{"1h", "24h", "7d"}
	counts, errs := make([][]metrics.ErrorCount, len(names)), make([]error, len(names))
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Go(func() { counts[i], errs[i] = backend.CountErrors(r.Context(), now.Add(-windows[name]), now) })
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return err
	}
	for _, env := range kube.Catalog(apps, nil, nil) {
		for _, g := range env.Groups {
			e := &appErrors{Owner: kube.OwnerOf(env.ID, g)}
			for i, sum := range []*int64{&e.Hour, &e.Day, &e.Week} {
				for _, c := range counts[i] {
					if !slices.ContainsFunc(g.Apps, func(a kube.App) bool { return logSource(a).Has(c) }) {
						continue
					}
					*sum += c.Count
					if c.Last.After(e.Last) {
						e.Last = c.Last
					}
				}
			}
			if e.Week > 0 {
				out = append(out, e)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b *appErrors) int { return b.Last.Compare(a.Last) })
	writeJSON(w, http.StatusOK, out)
	return nil
}
