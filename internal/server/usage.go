package server

import (
	"errors"
	"net/http"

	"github.com/fattyatom/clusterdeck/internal/kube"
	"github.com/fattyatom/clusterdeck/internal/metrics"
)

// handleUsage answers with the CPU and memory of the containers of an app, or of one.
func (s *Server) handleUsage(w http.ResponseWriter, r *http.Request, from sourcesOf) error {
	backend, ok := s.metrics.(metrics.Usages)
	if !ok {
		return ErrNotSupported
	}
	start, end, err := metricsWindow(r.URL.Query(), s.opts.Now())
	if err != nil {
		return errors.Join(kube.ErrInvalid, err)
	}
	sources, _, err := from(r)
	if err != nil {
		return err
	}
	usage, err := backend.Usage(r.Context(), sources, start, end)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, usage)
	return nil
}
