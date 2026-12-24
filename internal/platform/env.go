// Package platform holds the rules that name an app and its environment. It
// imports no other package of ours, so that all of them can use it.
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

// spellings gives the short forms of an environment its full name.
var spellings = map[string]string{"test": Testing, "stage": "staging", "prod": Production}

// Split reads the environment off the end of a namespace: "shop-testing" is shop
// in testing. A name without one is returned as it is.
func Split(name string) (app, env string) {
	if m := suffix.FindStringSubmatch(name); m != nil {
		app, env = m[1], m[2]
		if full, ok := spellings[env]; ok {
			env = full
		}
		return app, env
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
// It knows two environments only, and calls all else production:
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
