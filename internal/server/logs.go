package server

import (
	"cmp"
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
	sourceOf := logSources(apps)
	for _, a := range apps {
		if a.Env == env && a.Group == group {
			q.Sources = append(q.Sources, sourceOf(a))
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

type errorList struct {
	Errors  []*appErrors `json:"errors"`
	Notices []string     `json:"notices"`
}

// appErrors is how many errors an app logged in the past hour, day and week.
// What belongs to no app has no owner, and the name of its namespace or service.
type appErrors struct {
	Name  string      `json:"name"`
	Env   string      `json:"env"`
	Owner *kube.Owner `json:"owner"`
	Hour  int64       `json:"hour"`
	Day   int64       `json:"day"`
	Week  int64       `json:"week"`
	Last  time.Time   `json:"last"`
}

// handleErrors lists what logged errors in the past week, the latest first. It
// is empty when nothing keeps logs.
func (s *Server) handleErrors(w http.ResponseWriter, r *http.Request) error {
	out := errorList{Errors: []*appErrors{}, Notices: []string{}}
	backend := s.logs()
	if backend == nil {
		writeJSON(w, http.StatusOK, out)
		return nil
	}
	apps, notices, err := s.apps(r)
	if err != nil {
		return err
	}
	now := s.opts.Now()
	names := []string{"1h", "24h", "7d"}
	counts, errs := make([][]metrics.ErrorCount, len(names)), make([]error, len(names)+1)
	var lines int64
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Go(func() { counts[i], errs[i] = backend.CountErrors(r.Context(), now.Add(-windows[name]), now) })
	}
	wg.Go(func() { lines, errs[len(names)] = backend.CountLogs(r.Context(), "", now.Add(-time.Hour), now) })
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return err
	}
	out.Notices = append(out.Notices, notices...)
	if lines == 0 {
		out.Notices = append(out.Notices, "Nothing has logged a line in the past hour, so logs may not arrive and errors may be missing here.")
	}
	whose := s.errorOwners(apps)
	rows := map[string]*appErrors{}
	for i := range names {
		for _, c := range counts[i] {
			if c.Namespace != "" && slices.Contains(s.opts.HideNamespaces, c.Namespace) {
				continue
			}
			from := whose(c)
			key := fmt.Sprintf("%t/%s/%s", from.Owner != nil, from.Env, from.Name)
			row := rows[key]
			if row == nil {
				row = &from
				rows[key] = row
				out.Errors = append(out.Errors, row)
			}
			*[]*int64{&row.Hour, &row.Day, &row.Week}[i] += c.Count
			if c.Last.After(row.Last) {
				row.Last = c.Last
			}
		}
	}
	slices.SortFunc(out.Errors, func(a, b *appErrors) int {
		return cmp.Or(b.Last.Compare(a.Last), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Env, b.Env))
	})
	writeJSON(w, http.StatusOK, out)
	return nil
}

// errorOwners says whose errors were counted, as a row without counts.
func (s *Server) errorOwners(apps []kube.App) func(metrics.ErrorCount) appErrors {
	sourceOf, envs := logSources(apps), kube.Catalog(apps, nil, nil)
	return func(c metrics.ErrorCount) appErrors {
		for _, env := range envs {
			for _, g := range env.Groups {
				if slices.ContainsFunc(g.Apps, func(a kube.App) bool { return sourceOf(a).Has(c) }) {
					return appErrors{Name: g.Key, Env: env.ID, Owner: kube.OwnerOf(env.ID, g)}
				}
			}
		}
		return appErrors{Name: cmp.Or(c.Namespace, c.Service, "unknown"), Env: c.Env}
	}
}
