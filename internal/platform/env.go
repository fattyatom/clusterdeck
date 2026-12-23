package platform

import (
	"path"
	"regexp"
	"strings"
)

const (
	Testing    = "testing"
	Production = "production"
	// Shared is the environment of what has none, such as an ingress controller.
	Shared = "platform"
)

var suffix = regexp.MustCompile(`^(.+)-(testing|test|staging|stage|dev|qa|uat|preview|canary|sandbox|prod|production)$`)

// Env gives the spellings of an environment one name. Without one it is Shared.
func Env(name string) string {
	switch name {
	case "":
		return Shared
	case "test":
		return Testing
	case "stage":
		return "staging"
	case "prod":
		return Production
	}
	return name
}

// Split reads the environment off the end of a namespace: "shop-testing" is shop
// in testing. A name without one is returned as it is.
func Split(name string) (app, env string) {
	if m := suffix.FindStringSubmatch(name); m != nil {
		return m[1], Env(m[2])
	}
	return name, ""
}

// FromFolder reads an app and its environment from a path in git, such as
// apps/shop/testing. Both are empty when the path names no environment.
func FromFolder(p string) (app, env string) {
	parts := strings.Split(strings.Trim(p, "/"), "/")
	for i := len(parts) - 1; i > 0; i-- {
		if parts[i] == Production || parts[i] == Testing {
			return parts[i-1], parts[i]
		}
	}
	return "", ""
}

// FromApplication names the app and environment an Argo CD Application stands
// for: from the folder it applies, or else from a "-testing" suffix. A folder
// beside the app's own, such as testing-actions, names the environment only when
// the Application's name does too: testing-tools may be an app.
//
// Unlike PlaceAll it knows two environments, and calls all else production:
// releases are recorded by the clusterdeck of one or the other.
func FromApplication(name, destination, folder string) (app, env string) {
	if app, env = FromFolder(folder); app != "" {
		return app, env
	}
	const end = "-" + Testing
	beside := strings.HasPrefix(path.Base(folder), Testing+"-") && strings.Contains(name, end+"-")
	if beside || strings.HasSuffix(name, end) || strings.HasSuffix(destination, end) {
		return strings.TrimSuffix(name, end), Testing
	}
	return name, Production
}

// Member is what a workload says about where it belongs.
type Member struct{ Namespace, PartOf string }

type Place struct{ Group, Env string }

// PlaceAll finds the group and environment of each member. A suffix of the
// namespace names the environment. Without one it is production when the same
// group also has an environment elsewhere, and Shared otherwise.
func PlaceAll(members []Member) []Place {
	out := make([]Place, len(members))
	twins := map[string]bool{}
	for i, m := range members {
		app, env := Split(m.Namespace)
		if m.PartOf != "" {
			app = m.PartOf
		}
		out[i] = Place{Group: app, Env: env}
		if env != "" {
			twins[app] = true
		}
	}
	for i := range out {
		switch {
		case out[i].Env != "":
		case twins[out[i].Group]:
			out[i].Env = Production
		default:
			out[i].Env = Shared
		}
	}
	return out
}
