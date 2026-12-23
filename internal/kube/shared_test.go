package kube

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/fattyatom/clusterdeck/internal/platform"
)

func TestAppsSayWhereTheyBelong(t *testing.T) {
	c, _ := newClient(t, nil,
		deployment("shop", "web", "shop", 1, 1),
		deployment("shop-testing", "web", "shop", 1, 1),
		deployment("argocd", "server", "argocd", 1, 1),
		deployment("kube-system", "coredns", "coredns", 1, 1),
	)
	apps, err := c.Apps(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, a := range apps {
		got[a.Namespace] = a.Group + "/" + a.Env
	}
	if want := map[string]string{"shop": "shop/production", "shop-testing": "shop/testing", "argocd": "argocd/platform"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestPlaceUsesPartOf(t *testing.T) {
	apps := []App{{Namespace: "wiki", PartOf: "store"}, {Namespace: "store-testing"}}
	place(apps)
	if apps[0].Group != "store" || apps[0].Env != "production" || apps[1].Group != "store" || apps[1].Env != "testing" {
		t.Fatalf("placed %+v", apps)
	}
}

func TestSharedApp(t *testing.T) {
	started := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	a := App{
		Name: "web", Namespace: "shop-testing", Env: "testing", Group: "shop", Healthy: false, Restarts: 4,
		Argo: []ArgoStatus{{Application: "shop-testing", Revision: "abc"}},
		Workloads: []Workload{{Kind: "Deployment", Name: "web", Images: []string{"example/shop:2"}, Pods: []PodInfo{
			{Name: "web-1", Phase: "Running", Ready: true, Restarts: 1, Node: "server-1", Started: &started},
			{Name: "web-2", Phase: "Running", Restarts: 3, Reason: "CrashLoopBackOff"},
			{Name: "web-3", Phase: "Running"},
			{Name: "web-4", Phase: "Running", Ready: true, Reason: "Terminating"},
			{Name: "web-5"},
			{Name: "web-6", Phase: "Failed"},
		}}},
	}
	pod := func(name, state, health string) platform.Container {
		return platform.Container{Name: name, Workload: "web", Role: "service", Images: []string{"example/shop:2"}, State: state, Health: health}
	}
	first := pod("web-1", "Running", "healthy")
	first.Node, first.Restarts, first.Started = "server-1", 1, &started
	second := pod("web-2", "CrashLoopBackOff", "degraded")
	second.Restarts = 3
	want := platform.App{
		Platform: "kubernetes", Env: "testing", Group: "shop", Name: "web", Namespace: "shop-testing", Health: "degraded", Revision: "abc", ReleasedAs: []string{"shop-testing"},
		Containers: []platform.Container{first, second, pod("web-3", "NotReady", "progressing"), pod("web-4", "Terminating", "progressing"), pod("web-5", "Unknown", "progressing"), pod("web-6", "Failed", "degraded")},
	}
	if got := a.Shared(); !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}

	a.Healthy = true
	a.Argo = append(a.Argo, ArgoStatus{Application: "shop-tools", Revision: "def"})
	if got := a.Shared(); got.Health != "healthy" || got.Revision != "" || len(got.ReleasedAs) != 2 {
		t.Fatalf("with two applications no revision is the app's: %+v", got)
	}
	if got := (App{}).Shared(); got.ReleasedAs == nil || got.Containers == nil {
		t.Fatalf("lists are never null: %+v", got)
	}
}
