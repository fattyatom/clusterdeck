package server

import (
	"net/http"
	"slices"
	"strings"

	"github.com/fattyatom/clusterdeck/internal/kube"
	"github.com/fattyatom/clusterdeck/internal/metrics"
)

// handleWarnings answers with the warning events about anything of an app, or
// about one container. Docker has no events, so there are none for what runs there.
func (s *Server) handleWarnings(w http.ResponseWriter, r *http.Request, from sourcesOf) error {
	sources, _, err := from(r)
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
