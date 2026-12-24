package kube

import (
	"context"
	"reflect"
	"testing"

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

func TestPlace(t *testing.T) {
	want := []App{
		{Namespace: "shop-testing", Group: "shop", Env: "testing"},
		{Namespace: "shop", Group: "shop", Env: "production"}, // its twin has an environment, so this is the other one
		{Namespace: "argocd", Group: "argocd", Env: "platform"},
		{Namespace: "wiki-prod", Group: "wiki", Env: "production"},
		{Namespace: "demo", PartOf: "gitops-demo", Group: "gitops-demo", Env: "platform"},
		{Namespace: "store-testing", PartOf: "bakery", Group: "bakery", Env: "testing"},
		{Namespace: "bakery", Group: "bakery", Env: "production"},
		{Namespace: "store", Group: "store", Env: "platform"}, // the twin goes by part-of, not by this name
	}
	got := make([]App, len(want))
	for i, a := range want {
		got[i] = App{Namespace: a.Namespace, PartOf: a.PartOf}
	}
	place(got)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func TestSettle(t *testing.T) {
	apps := []App{
		{Group: "shop", Env: platform.Shared},
		{Group: "shop", Env: platform.Testing, Stack: &Stack{}}, // the twin that runs on the other platform
		{Group: "blog", Stack: &Stack{}},
		{Group: "wiki", Env: platform.Production},
	}
	for range 2 {
		Settle(apps)
		if apps[0].Env != platform.Production || apps[1].Env != platform.Testing || apps[2].Env != platform.Shared || apps[3].Env != platform.Production {
			t.Fatalf("got %+v", apps)
		}
	}
}
