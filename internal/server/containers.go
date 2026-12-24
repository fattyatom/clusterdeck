package server

import (
	"net/http"
	"time"

	"github.com/fattyatom/clusterdeck/internal/kube"
	"github.com/fattyatom/clusterdeck/internal/netfail"
	"github.com/fattyatom/clusterdeck/internal/platform"
)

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
	kube.Usage
	Owner  *kube.Owner `json:"owner"`
	CanAct bool        `json:"canAct"`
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
	apps, notices, err := s.apps(r)
	if err != nil {
		s.opts.Logger.Error("containers without their apps", "error", err.Error())
		out.Notices = append(out.Notices, "Apps: "+netfail.Text(err))
	}
	out.Notices = append(out.Notices, notices...)
	owners, may := kube.Owners(apps), s.mayAct(r)
	for _, p := range pods {
		owner := owners[p.Namespace+"/pod/"+p.Name]
		out.Containers = append(out.Containers, container{
			Platform: kube.Platform, Namespace: p.Namespace, Name: p.Name, Images: p.Images, Containers: p.Containers,
			Phase: p.Phase, Status: p.Status, Restarts: p.Restarts, Started: p.Started, Node: p.Node, Usage: p.Usage,
			// A pod of no app may have nothing that would start it again.
			Owner: owner, CanAct: owner != nil && may(p.Namespace),
		})
	}
	for _, a := range apps {
		if a.Stack == nil {
			continue
		}
		for _, w := range a.Workloads {
			for _, p := range w.Pods {
				out.Containers = append(out.Containers, container{
					Platform: dockerPlatform, Namespace: a.Namespace, Name: p.Name, Images: w.Images, Containers: p.Containers,
					Phase: p.Phase, Status: p.Status, Owner: owners[a.Namespace+"/pod/"+p.Name],
				})
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}
