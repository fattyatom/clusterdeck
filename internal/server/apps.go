package server

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/fattyatom/clusterdeck/internal/doco"
	"github.com/fattyatom/clusterdeck/internal/kube"
	"github.com/fattyatom/clusterdeck/internal/netfail"
	"github.com/fattyatom/clusterdeck/internal/platform"
)

// dockerPlatform is what the pages call where the apps of doco-cd run.
const dockerPlatform = "Docker"

// dockerWait keeps a doco-cd that does not answer from holding up the cluster's part of a page.
const dockerWait = 3 * time.Second

// apps lists those of both platforms. The error is about the cluster's: the
// others are listed all the same. The notices are about doco-cd.
func (s *Server) apps(r *http.Request) ([]kube.App, []string, error) {
	var (
		wg      sync.WaitGroup
		stacks  []kube.App
		notices = []string{}
	)
	if s.opts.Docker != nil {
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(r.Context(), dockerWait)
			defer cancel()
			rep, err := s.opts.Docker.Report(ctx)
			if err != nil {
				s.logError(r, "docker apps unavailable", err)
				notices = append(notices, dockerPlatform+": "+netfail.Text(err))
				return
			}
			for _, n := range rep.Notices {
				notices = append(notices, dockerPlatform+": "+n)
			}
			for _, a := range rep.Apps {
				stacks = append(stacks, stackApp(a))
			}
		})
	}
	apps, noArgo, err := s.cluster.Apps(r.Context())
	wg.Wait()
	if noArgo != nil {
		s.logError(r, "apps without Argo CD", noArgo)
		notices = append(notices, "Argo CD: "+netfail.Text(noArgo))
	}
	apps = append(apps, stacks...)
	kube.Settle(apps)
	return apps, notices, err
}

func stackApp(a doco.AppReport) kube.App {
	out := kube.App{
		Name: a.App.App, Namespace: a.Stack, Group: a.App.App, Env: a.Env, Healthy: a.Status.Tone != platform.Bad, Argo: []kube.ArgoStatus{},
		Stack: &kube.Stack{Status: a.Status, Revision: a.Revision, DeployedAt: a.DeployedAt},
	}
	if f := a.FailedRun; f != nil {
		out.Stack.Failed = &kube.StackNote{At: &f.CreatedAt, Text: f.Reason}
	}
	for _, s := range a.Services {
		i := slices.IndexFunc(out.Workloads, func(w kube.Workload) bool { return w.Name == s.Name })
		if i < 0 {
			i = len(out.Workloads)
			out.Workloads = append(out.Workloads, kube.Workload{Kind: "Service", Name: s.Name, Status: s.Status, Images: []string{s.Image}})
		}
		w := &out.Workloads[i]
		if s.Status.Tone == platform.Bad {
			w.Status = s.Status
		}
		// What is meant to end, or to be started by hand, is not waited for.
		if s.Role == doco.RoleService && !s.Manual {
			w.Desired++
			if s.Status.Tone == platform.Good {
				w.Ready++
			}
		}
		pod := kube.PodInfo{Name: s.Container, Status: s.Status, Containers: []string{}}
		if s.State == "running" {
			pod.Phase = "Running"
		}
		w.Pods = append(w.Pods, pod)
	}
	return out
}

// appList still answers when only the cluster's apps could be read, and says
// what is missing.
type appList struct {
	Environments []kube.Environment `json:"environments"`
	BackupError  string             `json:"backupError,omitempty"`
	Notices      []string           `json:"notices"`
}

func (s *Server) handleApps(w http.ResponseWriter, r *http.Request) error {
	apps, notices, err := s.apps(r)
	if err != nil {
		return err
	}
	may := s.mayAct(r)
	for i := range apps {
		apps[i].CanAct = apps[i].Stack == nil && may(apps[i].Namespace)
	}
	if n := s.offerRollbacks(r, apps); n != "" {
		notices = append(notices, n)
	}
	jobs, jobNotices, jobsErr := s.tasks(r)
	for _, n := range jobNotices {
		if !slices.Contains(notices, n) {
			notices = append(notices, n)
		}
	}
	templates, templatesErr := s.templates(r)
	out := appList{Environments: kube.Catalog(apps, jobs, templates), Notices: notices}
	if err := cmp.Or(jobsErr, templatesErr); err != nil {
		s.logError(r, "backups unavailable", err)
		out.BackupError = netfail.Text(err)
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

// offerRollbacks says of each Docker app how its checks stand, and whether it can
// be rolled back, by the user asking and by itself. It returns a notice when git did not tell.
func (s *Server) offerRollbacks(r *http.Request, apps []kube.App) string {
	var auto map[string]*kube.StackNote
	if s.opts.AutoStacks != nil {
		auto = map[string]*kube.StackNote{}
		for name, note := range s.opts.AutoStacks() {
			auto[name] = &kube.StackNote{Text: "Rolled back automatically when a new version stops running well."}
			if note != nil {
				auto[name] = &kube.StackNote{At: &note.At, Text: note.Text}
			}
		}
	}
	var names []string
	var notice string
	if s.opts.Stacks != nil {
		var err error
		if names, err = s.opts.Stacks.Names(r.Context()); err != nil {
			s.logError(r, "stacks not read from git", err)
			names, notice = nil, "Rollbacks: which Docker apps can be rolled back could not be read from git"
		}
	}
	on := s.actionsOn(userFrom(r))
	for _, a := range apps {
		if a.Stack != nil {
			a.Stack.Auto = auto[a.Namespace]
			if s.opts.StackChecks != nil {
				a.Stack.Check = s.opts.StackChecks(a.Namespace, a.Stack.Revision)
			}
			a.Stack.CanRollBack = on && slices.Contains(names, a.Namespace)
		}
	}
	return notice
}
