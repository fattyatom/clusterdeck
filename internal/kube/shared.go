package kube

import "github.com/fattyatom/clusterdeck/internal/platform"

// place gives every app its group and environment, which takes all of them.
func place(apps []App) {
	members := make([]platform.Member, len(apps))
	for i, a := range apps {
		members[i] = platform.Member{Namespace: a.Namespace, PartOf: a.PartOf}
	}
	for i, p := range platform.PlaceAll(members) {
		apps[i].Group, apps[i].Env = p.Group, p.Env
	}
}

// Shared is the app in the shape it has in common with Docker apps.
func (a App) Shared() platform.App {
	out := platform.App{
		Platform: platform.Kubernetes, Env: a.Env, Group: a.Group, Name: a.Name, Namespace: a.Namespace,
		Health: platform.Healthy, ReleasedAs: []string{}, Containers: []platform.Container{},
	}
	if !a.Healthy {
		out.Health = platform.Degraded
	}
	for _, s := range a.Argo {
		out.ReleasedAs = append(out.ReleasedAs, s.Application)
	}
	if len(a.Argo) == 1 {
		out.Revision = a.Argo[0].Revision
	}
	for _, w := range a.Workloads {
		for _, p := range w.Pods {
			state, health := p.state()
			out.Containers = append(out.Containers, platform.Container{
				Name: p.Name, Workload: w.Name, Role: platform.RoleService, Images: w.Images, Node: p.Node,
				State: state, Health: health, Restarts: p.Restarts, Started: p.Started,
			})
		}
	}
	return out
}

func (p PodInfo) state() (state, health string) {
	switch {
	case p.Reason == "Terminating":
		return p.Reason, platform.Progressing
	case p.Reason != "":
		return p.Reason, platform.Degraded
	case p.Phase == "Failed":
		return p.Phase, platform.Degraded
	case p.Phase == "":
		return "Unknown", platform.Progressing
	case p.Ready:
		return p.Phase, platform.Healthy
	case p.Phase == "Running":
		return "NotReady", platform.Progressing
	}
	return p.Phase, platform.Progressing
}
