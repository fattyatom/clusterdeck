package kube

import (
	"strings"

	"github.com/fattyatom/clusterdeck/internal/platform"
)

// Owner is the application an object belongs to, and how that is doing.
type Owner struct {
	Env      string          `json:"env"`
	Group    string          `json:"group"`
	Status   platform.Status `json:"status"`
	Ready    int32           `json:"ready"`
	Desired  int32           `json:"desired"`
	Restarts int32           `json:"restarts"`
}

// SetOwners names the application of every pod and warning that has one.
func (ov *Overview) SetOwners(apps []App) {
	owners := map[string]*Owner{}
	for _, env := range Catalog(apps, nil, nil) {
		for _, g := range env.Groups {
			o := &Owner{Env: env.ID, Group: g.Key, Status: g.Status, Ready: g.Ready, Desired: g.Desired, Restarts: g.Restarts}
			for _, a := range g.Apps {
				for _, w := range a.Workloads {
					owners[a.Namespace+"/"+strings.ToLower(w.Kind)+"/"+w.Name] = o
					for _, p := range w.Pods {
						owners[a.Namespace+"/pod/"+p.Name] = o
					}
				}
			}
		}
	}
	for i := range ov.Pods {
		p := &ov.Pods[i]
		p.Owner = owners[p.Namespace+"/pod/"+p.Name]
	}
	for i := range ov.Warnings {
		w := &ov.Warnings[i]
		w.Owner = owners[w.Namespace+"/"+w.Object]
	}
}
