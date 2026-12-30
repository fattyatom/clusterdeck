package server

import (
	"net/http"
	"slices"
	"strings"

	"github.com/fattyatom/clusterdeck/internal/kube"
	"github.com/fattyatom/clusterdeck/internal/metrics"
)

// handleAppWarnings answers with the warning events about anything of an app.
// Docker has no events, so an app there has none.
func (s *Server) handleAppWarnings(w http.ResponseWriter, r *http.Request) error {
	sources, _, err := s.appSources(r)
	if err != nil {
		return err
	}
	all, err := s.cluster.Warnings(r.Context())
	if err != nil {
		return err
	}
	warnings := []kube.EventInfo{}
	for _, e := range all {
		_, name, _ := strings.Cut(e.Object, "/")
		if slices.ContainsFunc(sources, func(l metrics.LogSource) bool { return l.Has(e.Namespace, name) }) {
			warnings = append(warnings, e)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"warnings": warnings})
	return nil
}
