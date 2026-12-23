package doco

import "github.com/fattyatom/clusterdeck/internal/platform"

// Shared is the app in the shape it has in common with Kubernetes apps.
func (a App) Shared() platform.App {
	out := platform.App{
		Platform: platform.Docker, Env: platform.Env(a.Env), Group: a.App, Name: a.Stack, Health: a.Health,
		Revision: a.Revision, DeployedAt: a.DeployedAt, ReleasedAs: []string{platform.DockerPrefix + a.Stack}, Containers: []platform.Container{},
	}
	for _, s := range a.Services {
		out.Containers = append(out.Containers, platform.Container{
			Name: s.Container, Workload: s.Name, Role: s.Role, Images: []string{s.Image}, State: s.State, Health: serviceHealth(s),
		})
	}
	return out
}
