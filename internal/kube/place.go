package kube

import "github.com/fattyatom/clusterdeck/internal/platform"

// place gives every app its group and environment, which a suffix of the
// namespace names.
func place(apps []App) {
	for i := range apps {
		a := &apps[i]
		a.Group, a.Env = platform.Split(a.Namespace)
		if a.PartOf != "" {
			a.Group = a.PartOf
		}
	}
	Settle(apps)
}

// Settle gives an app without an environment one: production when the same group
// also has an environment elsewhere, and platform.Shared otherwise. Settle again
// when apps of another platform join the list, since a twin may run there.
func Settle(apps []App) {
	none := func(a App) bool { return a.Env == "" || a.Env == platform.Shared }
	twins := map[string]bool{}
	for _, a := range apps {
		if !none(a) {
			twins[a.Group] = true
		}
	}
	for i := range apps {
		switch a := &apps[i]; {
		case !none(*a):
		case twins[a.Group]:
			a.Env = platform.Production
		default:
			a.Env = platform.Shared
		}
	}
}
