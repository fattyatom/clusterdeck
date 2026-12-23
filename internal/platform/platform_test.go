package platform

import (
	"slices"
	"testing"
	"time"
)

func TestEnvFoldsSpellingsIntoOne(t *testing.T) {
	for in, want := range map[string]string{
		"test": "testing", "testing": "testing", "stage": "staging", "staging": "staging",
		"prod": "production", "production": "production", "dev": "dev", "lab": "lab", "": Shared,
	} {
		if got := Env(in); got != want {
			t.Errorf("Env(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSplitReadsTheEnvironmentOffANamespace(t *testing.T) {
	for in, want := range map[string][2]string{
		"photos-testing": {"photos", "testing"},
		"wiki-prod":      {"wiki", "production"},
		"shop-preview":   {"shop", "preview"},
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

func TestPlaceAll(t *testing.T) {
	got := PlaceAll([]Member{
		{Namespace: "shop-testing"},
		{Namespace: "shop"},
		{Namespace: "argocd"},
		{Namespace: "wiki-prod"},
		{Namespace: "demo", PartOf: "gitops-demo"},
		{Namespace: "store-testing", PartOf: "bakery"},
		{Namespace: "bakery"},
		{Namespace: "store"},
	})
	want := []Place{
		{"shop", "testing"},
		{"shop", "production"}, // its twin has an environment, so this is the other one
		{"argocd", Shared},
		{"wiki", "production"},
		{"gitops-demo", Shared},
		{"bakery", "testing"},
		{"bakery", "production"},
		{"store", Shared}, // the twin goes by part-of, not by this name
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
	if got := PlaceAll(nil); len(got) != 0 {
		t.Fatalf("nothing = %v", got)
	}
}

func TestSorting(t *testing.T) {
	apps := []App{
		{Group: "shop", Env: "testing", Platform: Kubernetes, Name: "web"}, {Group: "shop", Env: "testing", Platform: Docker, Name: "z"},
		{Group: "shop", Env: "testing", Platform: Kubernetes, Name: "api"}, {Group: "shop", Env: "production"}, {Group: "blog", Env: "testing"},
	}
	SortApps(apps)
	var order []string
	for _, a := range apps {
		order = append(order, a.Group+"/"+a.Env+"/"+a.Platform+"/"+a.Name)
	}
	if want := []string{"blog/testing//", "shop/production//", "shop/testing/docker/z", "shop/testing/kubernetes/api", "shop/testing/kubernetes/web"}; !slices.Equal(order, want) {
		t.Errorf("apps = %v", order)
	}
	at := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	list := []Release{{ID: "old", At: at}, {ID: "new", At: at.Add(time.Hour)}, {ID: "old2", At: at}}
	SortReleases(list)
	if list[0].ID != "new" || list[1].ID != "old" || list[2].ID != "old2" {
		t.Errorf("releases = %v", list)
	}
}
