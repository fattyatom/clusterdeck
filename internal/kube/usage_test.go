package kube

import (
	"context"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

func TestUsageIsUnknownWhenItCannotBeRead(t *testing.T) {
	good := map[string]any{"name": "a", "usage": map[string]any{"cpu": "1", "memory": "1Gi"}}
	for name, parts := range map[string][]any{
		"no containers yet":        {},
		"a container without use":  {good, map[string]any{"name": "b"}, good},
		"a figure nobody can read": {good, map[string]any{"name": "b", "usage": map[string]any{"cpu": "much", "memory": "1Gi"}}, good},
	} {
		t.Run(name, func(t *testing.T) {
			dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{podMetricsGVR: "PodMetricsList"})
			m := &unstructured.Unstructured{Object: map[string]any{
				"apiVersion": "metrics.k8s.io/v1beta1", "kind": "PodMetrics",
				"metadata": map[string]any{"name": "web", "namespace": "shop"}, "containers": parts,
			}}
			if err := dyn.Tracker().Create(podMetricsGVR, m, "shop"); err != nil {
				t.Fatal(err)
			}
			c, _ := newClient(t, dyn)
			if got := c.usage(context.Background(), podMetricsGVR); len(got) != 0 {
				t.Errorf("usage = %+v, want none rather than a figure that is too low", got)
			}
		})
	}
}
