package server

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/fattyatom/clusterdeck/internal/doco"
	"github.com/fattyatom/clusterdeck/internal/kube"
	"github.com/fattyatom/clusterdeck/internal/netfail"
	"github.com/fattyatom/clusterdeck/internal/platform"
	"github.com/fattyatom/clusterdeck/internal/release"
	"github.com/fattyatom/clusterdeck/internal/stack"
)

// maxHistory bounds how often one request makes clusterdeck ask GitHub.
const maxHistory = 20

// handleInventory lists the apps of both platforms. One that does not answer
// becomes a notice, unless nothing answers.
func (s *Server) handleInventory(w http.ResponseWriter, r *http.Request) error {
	var (
		docker    []doco.App
		dockerErr error
		read      = make(chan struct{})
	)
	go func() {
		defer close(read)
		if s.opts.Docker != nil {
			docker, dockerErr = s.opts.Docker.Apps(r.Context())
		}
	}()
	cluster, clusterErr := s.cluster.Apps(r.Context())
	<-read
	if clusterErr != nil && (s.opts.Docker == nil || dockerErr != nil) {
		return clusterErr
	}

	apps, notices := []platform.App{}, []string{}
	for _, failed := range []struct {
		of  string
		err error
	}{{"Kubernetes", clusterErr}, {"Docker", dockerErr}} {
		if failed.err != nil {
			s.opts.Logger.Error("apps not read", "platform", failed.of, "error", failed.err.Error())
			notices = append(notices, fmt.Sprintf("%s apps could not be read: %s", failed.of, netfail.Text(failed.err)))
		}
	}
	if clusterErr == nil {
		for _, a := range cluster {
			apps = append(apps, a.Shared())
		}
	}
	if dockerErr == nil {
		for _, a := range docker {
			apps = append(apps, a.Shared())
		}
	}
	platform.SortApps(apps)
	writeJSON(w, http.StatusOK, map[string]any{"apps": apps, "notices": notices})
	return nil
}

// handleHistory lists the releases of the apps it is asked for, by the names an
// app is ReleasedAs, newest first.
func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) error {
	names := r.URL.Query()["app"]
	if len(names) == 0 || len(names) > maxHistory || slices.Contains(names, "") {
		return errors.Join(kube.ErrInvalid, fmt.Errorf("name 1 to %d apps", maxHistory))
	}
	releases, notices := []platform.Release{}, []string{}
	missing := func(name string, err error) {
		s.opts.Logger.Warn("releases not read", "app", name, "error", err.Error())
		notices = append(notices, name+": "+netfail.Text(err))
	}
	var applications []string
	for _, name := range names {
		docker, ok := strings.CutPrefix(name, platform.DockerPrefix)
		switch {
		case !ok && s.opts.Releases == nil:
			missing(name, release.ErrNotConfigured)
		case !ok:
			applications = append(applications, name)
		case s.opts.Stacks == nil:
			missing(name, stack.ErrNotConfigured)
		default:
			list, err := s.opts.Stacks.Releases(r.Context(), docker)
			if err != nil {
				missing(name, err)
			}
			releases = append(releases, list...)
		}
	}
	if len(applications) > 0 {
		list := s.opts.Releases.Releases(applications)
		for _, rel := range list.Releases {
			releases = append(releases, rel.Shared())
		}
		notices = append(notices, list.Notices...)
	}
	platform.SortReleases(releases)
	writeJSON(w, http.StatusOK, map[string]any{"releases": releases, "notices": notices})
	return nil
}
