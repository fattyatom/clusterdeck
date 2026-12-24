package server

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/fattyatom/clusterdeck/internal/doco"
	"github.com/fattyatom/clusterdeck/internal/netfail"
	"github.com/fattyatom/clusterdeck/internal/platform"
	"github.com/fattyatom/clusterdeck/internal/release"
)

// handleActivity still answers when doco-cd does not, and Notices says why.
func (s *Server) handleActivity(w http.ResponseWriter, r *http.Request) error {
	if s.opts.Releases == nil && s.opts.Docker == nil {
		return release.ErrNotConfigured
	}
	out := release.Activity{Lines: []release.Line{}, List: release.List{Notices: []string{}}}
	if s.opts.Releases != nil {
		out = s.opts.Releases.Activity(r.Context())
	}
	if s.opts.Docker != nil {
		s.addRuns(r, &out)
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

func (s *Server) addRuns(r *http.Request, out *release.Activity) {
	ctx, cancel := context.WithTimeout(r.Context(), dockerWait)
	defer cancel()
	rep, err := s.opts.Docker.Report(ctx)
	if err != nil {
		s.opts.Logger.Error("docker runs unavailable", "error", err.Error())
		out.Notices = append(out.Notices, dockerPlatform+": "+netfail.Text(err))
		return
	}
	for _, n := range rep.Notices {
		out.Notices = append(out.Notices, dockerPlatform+": "+n)
	}
	for _, run := range rep.Runs {
		broken := slices.ContainsFunc(rep.Apps, func(a doco.AppReport) bool { return a.FailedRun != nil && a.FailedRun.ID == run.ID })
		out.Add(runLine(run, rep.Apps), broken, time.Now())
	}
}

var runIcons = map[platform.Tone]string{platform.Good: "✓", platform.Bad: "✕", platform.Info: "●"}

// runLine names the app when the run is about one, and else what it covered.
func runLine(run doco.Run, apps []doco.AppReport) release.Line {
	l := release.Line{
		Key: run.ID, Status: release.Mark{Status: run.State, Icon: runIcons[run.State.Tone]}, Env: dockerPlatform,
		Change: "deployment run (" + run.Trigger + ")", Detail: run.Reason, At: &run.CreatedAt,
	}
	if l.Status.Icon == "" {
		l.Status.Icon = "·"
	}
	about := run.FailedStacks
	if len(about) == 0 {
		about = run.Stacks
	}
	i := slices.IndexFunc(apps, func(a doco.AppReport) bool { return len(about) == 1 && a.Stack == about[0] })
	switch {
	case i >= 0:
		l.App, l.Env = apps[i].App.App, apps[i].Env
		l.Group = l.App
	case len(run.FailedStacks) > 0 || len(about) == 1:
		l.App = strings.Join(about, ", ")
	default:
		l.App = fmt.Sprintf("%d stacks", len(about))
	}
	return l
}
