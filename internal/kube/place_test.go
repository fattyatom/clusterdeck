package kube

import (
	"context"
	"errors"
	"reflect"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/fattyatom/clusterdeck/internal/platform"
)

func TestAppsSayWhereTheyBelong(t *testing.T) {
	c, _ := newClient(t, nil,
		deployment("shop", "web", "shop", 1, 1),
		deployment("shop-testing", "web", "shop", 1, 1),
		deployment("argocd", "server", "argocd", 1, 1),
		deployment("kube-system", "coredns", "coredns", 1, 1),
	)
	apps, noArgo, err := c.Apps(context.Background())
	if err != nil || noArgo != nil {
		t.Fatal(err, noArgo)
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

func TestAppsWithoutTheirArgoCDApplications(t *testing.T) {
	apps := schema.GroupResource{Group: argoAppGVR.Group, Resource: argoAppGVR.Resource}
	for name, tc := range map[string]struct {
		err  error
		want bool
	}{
		"a right that is missing":   {apierrors.NewForbidden(apps, "", errors.New("no")), true},
		"a cluster without Argo CD": {apierrors.NewNotFound(apps, ""), false},
	} {
		dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{argoAppGVR: "ApplicationList", podMetricsGVR: "PodMetricsList"})
		dyn.PrependReactor("list", argoAppGVR.Resource, func(k8stesting.Action) (bool, runtime.Object, error) { return true, nil, tc.err })
		c, _ := newClient(t, dyn, deployment("shop", "web", "shop", 1, 1))
		got, noArgo, err := c.Apps(context.Background())
		if err != nil || len(got) != 1 || (noArgo != nil) != tc.want {
			t.Errorf("%s: %d apps, %v, %v", name, len(got), noArgo, err)
		}
	}
}
