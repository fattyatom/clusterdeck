package kube

import (
	"context"

	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// Usage is what a node or pod uses now, or null when metrics-server does not say.
type Usage struct {
	CPUUsageMilli *int64 `json:"cpuUsageMilli"`
	MemUsageBytes *int64 `json:"memUsageBytes"`
}

// usage asks metrics-server about every node or pod, by "name" or "namespace/name".
// It is nil when that does not answer, which the pages show as unknown.
func (c *Client) usage(ctx context.Context, of schema.GroupVersionResource) map[string]Usage {
	if c.Dynamic == nil {
		return nil
	}
	list, err := c.Dynamic.Resource(of).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil
	}
	out := map[string]Usage{}
	for _, item := range list.Items {
		// A node has its usage itself, a pod that of each container.
		parts, _, _ := unstructured.NestedSlice(item.Object, "containers")
		if parts == nil {
			parts = []any{item.Object}
		}
		var cpu, mem int64
		known := len(parts) > 0
		for _, part := range parts {
			object, _ := part.(map[string]any)
			u, _, _ := unstructured.NestedStringMap(object, "usage")
			c, errC := resource.ParseQuantity(u["cpu"])
			m, errM := resource.ParseQuantity(u["memory"])
			known = known && errC == nil && errM == nil
			cpu, mem = cpu+c.MilliValue(), mem+m.Value()
		}
		if !known {
			continue
		}
		name := item.GetName()
		if ns := item.GetNamespace(); ns != "" {
			name = ns + "/" + name
		}
		out[name] = Usage{CPUUsageMilli: &cpu, MemUsageBytes: &mem}
	}
	return out
}
