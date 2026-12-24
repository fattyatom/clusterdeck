package server

import (
	"net/http"
	"time"

	"github.com/fattyatom/clusterdeck/internal/doco"
	"github.com/fattyatom/clusterdeck/internal/kube"
	"github.com/fattyatom/clusterdeck/internal/netfail"
	"github.com/fattyatom/clusterdeck/internal/platform"
)

// dockerPlatform is what the pages call where the apps of doco-cd run.
const dockerPlatform = "Docker"

// container is a pod, or a container of a Docker app: then Namespace is its
// stack, and what doco-cd does not tell is null or empty.
type container struct {
	Platform   string          `json:"platform"`
	Namespace  string          `json:"namespace"`
	Name       string          `json:"name"`
	Images     []string        `json:"images"`
	Containers []string        `json:"containers"`
	Phase      string          `json:"phase"`
	Status     platform.Status `json:"status"`
	Restarts   *int32          `json:"restarts"`
	Started    *time.Time      `json:"started"`
	Node       string          `json:"node"`
	Owner      *kube.Owner     `json:"owner"`
	CanAct     bool            `json:"canAct"`
}

// containerList still answers when only the pods could be read, and Notices says
// what is missing.
type containerList struct {
	Containers []container `json:"containers"`
	Notices    []string    `json:"notices"`
}

func (s *Server) handleContainers(w http.ResponseWriter, r *http.Request) error {
	pods, err := s.cluster.Pods(r.Context())
	if err != nil {
		return err
	}
	out := containerList{Containers: []container{}, Notices: []string{}}
	missing := func(what string, err error) {
		s.opts.Logger.Error("containers incomplete", "missing", what, "error", err.Error())
		out.Notices = append(out.Notices, what+": "+netfail.Text(err))
	}
	apps, err := s.cluster.Apps(r.Context())
	if err != nil {
		missing("Apps", err)
	}
	owners, may := kube.Owners(apps), s.mayAct(r)
	for _, p := range pods {
		owner := owners[p.Namespace+"/pod/"+p.Name]
		out.Containers = append(out.Containers, container{
			Platform: kube.Platform, Namespace: p.Namespace, Name: p.Name, Images: p.Images, Containers: p.Containers,
			Phase: p.Phase, Status: p.Status, Restarts: &p.Restarts, Started: p.Started, Node: p.Node,
			// A pod of no app may have nothing that would start it again.
			Owner: owner, CanAct: owner != nil && may(p.Namespace),
		})
	}
	if s.opts.Docker != nil {
		stacks, err := s.opts.Docker.Apps(r.Context())
		if err != nil {
			missing(dockerPlatform, err)
		}
		for _, app := range stacks {
			for _, c := range app.Services {
				out.Containers = append(out.Containers, dockerContainer(app.Stack, c))
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

func dockerContainer(stack string, s doco.Service) container {
	c := container{Platform: dockerPlatform, Namespace: stack, Name: s.Container, Images: []string{s.Image}, Containers: []string{}, Status: s.Status}
	if s.State == "running" {
		c.Phase = "Running"
	}
	return c
}
