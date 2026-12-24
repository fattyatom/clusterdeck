package platform

import "testing"

func TestSplitReadsTheEnvironmentOffANamespace(t *testing.T) {
	for in, want := range map[string][2]string{
		"photos-testing": {"photos", "testing"},
		"wiki-prod":      {"wiki", "production"},
		"shop-preview":   {"shop", "preview"},
		"shop-test":      {"shop", "testing"},
		"shop-stage":     {"shop", "staging"},
		"shop-staging":   {"shop", "staging"},
		"photos":         {"photos", ""},
		"cert-manager":   {"cert-manager", ""},
		"testing":        {"testing", ""},
		"-testing":       {"-testing", ""},
		"shop-latest":    {"shop-latest", ""},
	} {
		if app, env := Split(in); app != want[0] || env != want[1] {
			t.Errorf("Split(%q) = %q, %q, want %q", in, app, env, want)
		}
	}
}

func TestFromFolder(t *testing.T) {
	for p, want := range map[string][2]string{
		"apps/shop/production/kustomization.yaml":  {"shop", "production"},
		"compose/login/testing/docker-compose.yml": {"login", "testing"},
		"/apps/shop/testing/":                      {"shop", "testing"},
		"testing/shop":                             {"", ""},
		"README.md":                                {"", ""},
	} {
		if app, env := FromFolder(p); app != want[0] || env != want[1] {
			t.Errorf("FromFolder(%q) = %q, %q, want %q", p, app, env, want)
		}
	}
}

func TestFromApplication(t *testing.T) {
	for _, tc := range []struct {
		name, application, destination, folder string
		app, env                               string
	}{
		{"from the folder", "x", "", "manifests/shop/testing", "shop", "testing"},
		{"name suffix", "blog-testing", "", "", "blog", "testing"},
		{"namespace suffix", "deck-actions", "deck-testing", "", "deck-actions", "testing"},
		{"folder beside the app's", "deck-testing-actions", "argocd", "manifests/deck/testing-actions", "deck-testing-actions", "testing"},
		{"app named like such a folder", "testing-tools", "testing-tools", "manifests/testing-tools", "testing-tools", "production"},
		{"without either", "cert-manager", "cert-manager", "", "cert-manager", "production"},
		{"other suffixes are part of the name", "shop-staging", "shop-staging", "", "shop-staging", "production"},
	} {
		if app, env := FromApplication(tc.application, tc.destination, tc.folder); app != tc.app || env != tc.env {
			t.Errorf("%s: %s/%s, want %s/%s", tc.name, env, app, tc.env, tc.app)
		}
	}
}
