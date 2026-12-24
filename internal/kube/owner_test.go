package kube

import (
	"reflect"
	"testing"

	"github.com/fattyatom/clusterdeck/internal/platform"
)

func TestOwnersNameTheApplicationOfPodsAndWarnings(t *testing.T) {
	web, worker := placed("production", "shop", "shop", "web"), placed("production", "shop", "shop", "worker")
	web.Workloads[0].Kind, web.Workloads[0].Name = "Deployment", "web"
	worker.Healthy, worker.Restarts, worker.Workloads[0].Ready = false, 3, 0
	twin := placed("testing", "shop", "shop-testing", "web")
	ov := &Overview{
		Warnings: []EventInfo{
			{Namespace: "shop", Object: "pod/worker-1"}, {Namespace: "shop", Object: "deployment/web"},
			{Namespace: "shop", Object: "job/web"}, {Namespace: "shop", Object: "pod/gone"},
		},
	}
	ov.SetOwners([]App{web, worker, twin})

	shop := &Owner{Env: "production", Group: "shop", Status: platform.Status{Text: "unhealthy", Tone: platform.Bad}, Ready: 1, Desired: 2, Restarts: 3}
	testing := &Owner{Env: "testing", Group: "shop", Status: platform.Status{Text: "healthy", Tone: platform.Good}, Ready: 1, Desired: 1}
	owners := Owners([]App{web, worker, twin})
	for key, want := range map[string]*Owner{"shop/pod/web-1": shop, "shop-testing/pod/web-1": testing, "shop/pod/one-off": nil, "blog/pod/web-1": nil} {
		if got := owners[key]; !reflect.DeepEqual(got, want) {
			t.Errorf("owner of %s = %+v, want %+v", key, got, want)
		}
	}
	for i, want := range []*Owner{shop, shop, nil, nil} {
		if got := ov.Warnings[i].Owner; !reflect.DeepEqual(got, want) {
			t.Errorf("owner of %s = %+v, want %+v", ov.Warnings[i].Object, got, want)
		}
	}
}
