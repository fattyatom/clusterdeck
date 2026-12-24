package kube

import "github.com/fattyatom/clusterdeck/internal/platform"

// place gives every app its group and environment. A suffix of the namespace
// names the environment. Without one it is production when the same group also
// has an environment elsewhere, and platform.Shared otherwise.
func place(apps []App) {
	twins := map[string]bool{}
	for i := range apps {
		a := &apps[i]
		a.Group, a.Env = platform.Split(a.Namespace)
		if a.PartOf != "" {
			a.Group = a.PartOf
		}
		if a.Env != "" {
			twins[a.Group] = true
		}
	}
	for i := range apps {
		switch a := &apps[i]; {
		case a.Env != "":
		case twins[a.Group]:
			a.Env = platform.Production
		default:
			a.Env = platform.Shared
		}
	}
}
