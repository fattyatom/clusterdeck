// Package platform holds what Kubernetes and Docker apps have in common: the
// shapes the site shows them in, and how an app and its environment are named.
// Each backend's package fills the shapes in, and this one imports none of them.
package platform

import (
	"cmp"
	"slices"
	"time"
)

const (
	Kubernetes = "kubernetes"
	Docker     = "docker"
	// DockerPrefix sets a Docker app apart from an Argo CD application of the same
	// name, wherever one of either is named.
	DockerPrefix = Docker + "/"

	Healthy     = "healthy"
	Progressing = "progressing"
	Degraded    = "degraded"

	RoleService = "service"
	RoleOneShot = "one-shot"
	RoleJob     = "job"

	// Applied, Superseded and Merged are the states of a release that both
	// platforms know. Merged is in git, and not known to have run.
	Applied    = "applied"
	Superseded = "superseded"
	Merged     = "merged"
)

// App is one app in one environment. Name is its own within the platform and
// environment, and Group the app it belongs to, which has the same name in all of them.
type App struct {
	Platform string `json:"platform"`
	Env      string `json:"env"`
	Group    string `json:"group"`
	Name     string `json:"name"`
	// Namespace is empty for Docker.
	Namespace  string     `json:"namespace,omitempty"`
	Health     string     `json:"health"`
	Revision   string     `json:"revision,omitempty"`
	DeployedAt *time.Time `json:"deployedAt,omitempty"`
	// ReleasedAs names what its releases are recorded under.
	ReleasedAs []string    `json:"releasedAs"`
	Containers []Container `json:"containers"`
}

// Container is one Docker container, or one pod: that is what is restarted and
// scheduled as a whole. Workload is the Compose service or Kubernetes workload it is from.
type Container struct {
	Name     string     `json:"name"`
	Workload string     `json:"workload"`
	Role     string     `json:"role"`
	Images   []string   `json:"images"`
	Node     string     `json:"node,omitempty"`
	State    string     `json:"state"`
	Health   string     `json:"health"`
	Restarts int32      `json:"restarts"`
	Started  *time.Time `json:"started,omitempty"`
}

// Release is one version of an app that was merged. For Kubernetes State can also
// be one that only a followed release has, such as "rolling-out".
type Release struct {
	ID         string    `json:"id"`
	Platform   string    `json:"platform"`
	ReleasedAs string    `json:"releasedAs"`
	Revision   string    `json:"revision"`
	Title      string    `json:"title,omitempty"`
	URL        string    `json:"url,omitempty"`
	By         string    `json:"by,omitempty"`
	At         time.Time `json:"at"`
	State      string    `json:"state"`
	Message    string    `json:"message,omitempty"`
	Images     []string  `json:"images,omitempty"`
}

// SortApps orders apps by group, then environment, platform and name.
func SortApps(apps []App) {
	slices.SortStableFunc(apps, func(a, b App) int {
		return cmp.Or(cmp.Compare(a.Group, b.Group), cmp.Compare(a.Env, b.Env), cmp.Compare(a.Platform, b.Platform), cmp.Compare(a.Name, b.Name))
	})
}

// SortReleases puts the newest first.
func SortReleases(list []Release) {
	slices.SortStableFunc(list, func(a, b Release) int { return b.At.Compare(a.At) })
}
