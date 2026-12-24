package kube

import (
	"reflect"
	"testing"

	"github.com/fattyatom/clusterdeck/internal/platform"
)

func TestSetOwnersNamesTheApplicationOfPodsAndWarnings(t *testing.T) {
	web, worker := placed("production", "shop", "shop", "web"), placed("production", "shop", "shop", "worker")
	web.Workloads[0].Kind, web.Workloads[0].Name = "Deployment", "web"
	worker.Healthy, worker.Restarts, worker.Workloads[0].Ready = false, 3, 0
	twin := placed("testing", "shop", "shop-testing", "web")
	ov := &Overview{
		Pods: []PodBrief{{Namespace: "shop", Name: "web-1"}, {Namespace: "shop-testing", Name: "web-1"}, {Namespace: "shop", Name: "one-off"}, {Namespace: "blog", Name: "web-1"}},
		Warnings: []EventInfo{
			{Namespace: "shop", Object: "pod/worker-1"}, {Namespace: "shop", Object: "deployment/web"},
			{Namespace: "shop", Object: "job/web"}, {Namespace: "shop", Object: "pod/gone"},
		},
	}
	ov.SetOwners([]App{web, worker, twin})

	shop := &Owner{Env: "production", Group: "shop", Status: platform.Status{Text: "unhealthy", Tone: platform.Bad}, Ready: 1, Desired: 2, Restarts: 3}
	testing := &Owner{Env: "testing", Group: "shop", Status: platform.Status{Text: "healthy", Tone: platform.Good}, Ready: 1, Desired: 1}
	for i, want := range []*Owner{shop, testing, nil, nil} {
		if got := ov.Pods[i].Owner; !reflect.DeepEqual(got, want) {
			t.Errorf("owner of pod %s/%s = %+v, want %+v", ov.Pods[i].Namespace, ov.Pods[i].Name, got, want)
		}
	}
	for i, want := range []*Owner{shop, shop, nil, nil} {
		if got := ov.Warnings[i].Owner; !reflect.DeepEqual(got, want) {
			t.Errorf("owner of %s = %+v, want %+v", ov.Warnings[i].Object, got, want)
		}
	}
}
