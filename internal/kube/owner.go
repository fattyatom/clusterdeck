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

func OwnerOf(env string, g Group) *Owner {
	return &Owner{Env: env, Group: g.Key, Status: g.Status, Ready: g.Ready, Desired: g.Desired, Restarts: g.Restarts}
}

// Owners gives the application of every workload and pod that has one, by
// namespace, kind and name: "shop/pod/web-1".
func Owners(apps []App) map[string]*Owner {
	owners := map[string]*Owner{}
	for _, env := range Catalog(apps, nil, nil) {
		for _, g := range env.Groups {
			o := OwnerOf(env.ID, g)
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
	return owners
}

// SetOwners names the application of every warning that has one.
func (ov *Overview) SetOwners(apps []App) {
	owners := Owners(apps)
	for i := range ov.Warnings {
		w := &ov.Warnings[i]
		w.Owner = owners[w.Namespace+"/"+w.Object]
	}
}
