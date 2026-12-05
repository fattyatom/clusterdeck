package kube

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
)

type PodInfo struct {
	Name       string     `json:"name"`
	Phase      string     `json:"phase"`
	Ready      bool       `json:"ready"`
	Restarts   int32      `json:"restarts"`
	Node       string     `json:"node"`
	Containers []string   `json:"containers"`
	Started    *time.Time `json:"started,omitempty"`
	Reason     string     `json:"reason,omitempty"`
}

type Workload struct {
	Kind    string    `json:"kind"`
	Name    string    `json:"name"`
	Ready   int32     `json:"ready"`
	Desired int32     `json:"desired"`
	Images  []string  `json:"images"`
	Pods    []PodInfo `json:"pods"`
}

type ArgoStatus struct {
	Application    string `json:"application"`
	Namespace      string `json:"namespace"`
	Sync           string `json:"sync"`
	Health         string `json:"health"`
	Revision       string `json:"revision"`
	OperationPhase string `json:"operationPhase,omitempty"`
}

type App struct {
	Name      string       `json:"name"`
	Namespace string       `json:"namespace"`
	PartOf    string       `json:"partOf,omitempty"`
	Healthy   bool         `json:"healthy"`
	Restarts  int32        `json:"restarts"`
	Workloads []Workload   `json:"workloads"`
	Argo      []ArgoStatus `json:"argo"`
}

type workloadSource struct {
	kind     string
	meta     metav1.ObjectMeta
	template corev1.PodTemplateSpec
	selector *metav1.LabelSelector
	ready    int32
	desired  int32
}

func replicas(r *int32) int32 {
	if r == nil {
		return 1
	}
	return *r
}

func (c *Client) Apps(ctx context.Context) ([]App, error) {
	deps, err := c.Core.AppsV1().Deployments("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list deployments: %w", err)
	}
	sts, err := c.Core.AppsV1().StatefulSets("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list statefulsets: %w", err)
	}
	dss, err := c.Core.AppsV1().DaemonSets("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list daemonsets: %w", err)
	}
	pods, err := c.Core.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list pods: %w", err)
	}

	var sources []workloadSource
	for _, d := range deps.Items {
		sources = append(sources, workloadSource{"Deployment", d.ObjectMeta, d.Spec.Template, d.Spec.Selector, d.Status.ReadyReplicas, replicas(d.Spec.Replicas)})
	}
	for _, s := range sts.Items {
		sources = append(sources, workloadSource{"StatefulSet", s.ObjectMeta, s.Spec.Template, s.Spec.Selector, s.Status.ReadyReplicas, replicas(s.Spec.Replicas)})
	}
	for _, d := range dss.Items {
		sources = append(sources, workloadSource{"DaemonSet", d.ObjectMeta, d.Spec.Template, d.Spec.Selector, d.Status.NumberReady, d.Status.DesiredNumberScheduled})
	}

	podsByNS := map[string][]corev1.Pod{}
	for _, p := range pods.Items {
		podsByNS[p.Namespace] = append(podsByNS[p.Namespace], p)
	}
	argo := c.argoByNamespace(ctx)

	apps := map[types.NamespacedName]*App{}
	for _, src := range sources {
		if !c.visible(src.meta.Namespace) {
			continue
		}
		name := src.template.Labels[AppLabel]
		if name == "" {
			name = src.meta.Labels[AppLabel]
		}
		if name == "" {
			name = src.meta.Name
		}
		key := types.NamespacedName{Namespace: src.meta.Namespace, Name: name}
		app, ok := apps[key]
		if !ok {
			app = &App{Name: name, Namespace: src.meta.Namespace, Healthy: true, Argo: argo[src.meta.Namespace]}
			if app.Argo == nil {
				app.Argo = []ArgoStatus{}
			}
			apps[key] = app
		}
		if app.PartOf == "" {
			app.PartOf = src.template.Labels[PartOfLabel]
			if app.PartOf == "" {
				app.PartOf = src.meta.Labels[PartOfLabel]
			}
		}
		w := Workload{Kind: src.kind, Name: src.meta.Name, Ready: src.ready, Desired: src.desired, Images: []string{}, Pods: []PodInfo{}}
		for _, ctr := range src.template.Spec.Containers {
			w.Images = append(w.Images, ctr.Image)
		}
		if sel, err := metav1.LabelSelectorAsSelector(src.selector); err == nil && !sel.Empty() {
			for _, p := range podsByNS[src.meta.Namespace] {
				if sel.Matches(labels.Set(p.Labels)) {
					info := podInfo(p)
					app.Restarts += info.Restarts
					w.Pods = append(w.Pods, info)
				}
			}
		}
		if w.Ready < w.Desired {
			app.Healthy = false
		}
		app.Workloads = append(app.Workloads, w)
	}

	out := make([]App, 0, len(apps))
	for _, a := range apps {
		sort.Slice(a.Workloads, func(i, j int) bool { return a.Workloads[i].Name < a.Workloads[j].Name })
		out = append(out, *a)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Namespace != out[j].Namespace {
			return out[i].Namespace < out[j].Namespace
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func podInfo(p corev1.Pod) PodInfo {
	info := PodInfo{Name: p.Name, Phase: string(p.Status.Phase), Node: p.Spec.NodeName, Containers: []string{}}
	for _, ctr := range p.Spec.Containers {
		info.Containers = append(info.Containers, ctr.Name)
	}
	if p.Status.StartTime != nil {
		t := p.Status.StartTime.Time
		info.Started = &t
	}
	if p.DeletionTimestamp != nil {
		info.Reason = "Terminating"
	}
	for _, cs := range p.Status.ContainerStatuses {
		info.Restarts += cs.RestartCount
		if info.Reason != "" {
			continue
		}
		if w := cs.State.Waiting; w != nil && w.Reason != "" {
			info.Reason = w.Reason
		} else if t := cs.State.Terminated; t != nil && t.Reason != "" && t.Reason != "Completed" {
			info.Reason = t.Reason
		}
	}
	for _, cond := range p.Status.Conditions {
		if cond.Type == corev1.PodReady {
			info.Ready = cond.Status == corev1.ConditionTrue
		}
	}
	return info
}

func (c *Client) argoByNamespace(ctx context.Context) map[string][]ArgoStatus {
	out := map[string][]ArgoStatus{}
	if c.Dynamic == nil {
		return out
	}
	list, err := c.Dynamic.Resource(argoAppGVR).List(ctx, metav1.ListOptions{})
	if err != nil {
		return out
	}
	for _, item := range list.Items {
		ns, _, _ := unstructured.NestedString(item.Object, "spec", "destination", "namespace")
		if ns == "" {
			continue
		}
		sync, _, _ := unstructured.NestedString(item.Object, "status", "sync", "status")
		health, _, _ := unstructured.NestedString(item.Object, "status", "health", "status")
		rev, _, _ := unstructured.NestedString(item.Object, "status", "sync", "revision")
		phase, _, _ := unstructured.NestedString(item.Object, "status", "operationState", "phase")
		out[ns] = append(out[ns], ArgoStatus{Application: item.GetName(), Namespace: item.GetNamespace(), Sync: sync, Health: health, Revision: rev, OperationPhase: phase})
	}
	return out
}

func (c *Client) RestartWorkload(ctx context.Context, ns, kind, name string) error {
	if !c.actionAllowed(ns) {
		return fmt.Errorf("%w: actions are not enabled in namespace %s", ErrForbidden, ns)
	}
	patch := []byte(fmt.Sprintf(`{"spec":{"template":{"metadata":{"annotations":{"kubectl.kubernetes.io/restartedAt":%q}}}}}`, c.Now().UTC().Format(time.RFC3339)))
	var err error
	switch kind {
	case "deployment":
		_, err = c.Core.AppsV1().Deployments(ns).Patch(ctx, name, types.StrategicMergePatchType, patch, metav1.PatchOptions{})
	case "statefulset":
		_, err = c.Core.AppsV1().StatefulSets(ns).Patch(ctx, name, types.StrategicMergePatchType, patch, metav1.PatchOptions{})
	case "daemonset":
		_, err = c.Core.AppsV1().DaemonSets(ns).Patch(ctx, name, types.StrategicMergePatchType, patch, metav1.PatchOptions{})
	default:
		return fmt.Errorf("%w: cannot restart kind %q", ErrInvalid, kind)
	}
	return err
}

// RestartPod deletes one pod so its controller replaces it. A pod without a
// controller would not come back, so it is refused.
func (c *Client) RestartPod(ctx context.Context, ns, name string) error {
	if !c.actionAllowed(ns) {
		return fmt.Errorf("%w: actions are not enabled in namespace %s", ErrForbidden, ns)
	}
	p, err := c.Core.CoreV1().Pods(ns).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if metav1.GetControllerOf(p) == nil {
		return fmt.Errorf("%w: pod %s/%s has no controller, so nothing would replace it", ErrForbidden, ns, name)
	}
	return c.Core.CoreV1().Pods(ns).Delete(ctx, name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &p.UID}})
}

// SyncArgo asks Argo CD to sync an Application to its target revision, the
// same request "argocd app sync" makes, without pruning.
func (c *Client) SyncArgo(ctx context.Context, ns, name, user string) (string, error) {
	if c.Dynamic == nil {
		return "", fmt.Errorf("%w: Argo CD is not reachable", ErrInvalid)
	}
	res := c.Dynamic.Resource(argoAppGVR).Namespace(ns)
	app, err := res.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return "", err
	}
	dest, _, _ := unstructured.NestedString(app.Object, "spec", "destination", "namespace")
	if dest == "" || !c.actionAllowed(dest) {
		return "", fmt.Errorf("%w: actions are not enabled in %s's destination namespace %q", ErrForbidden, name, dest)
	}
	if op, found, _ := unstructured.NestedMap(app.Object, "operation"); found && op != nil {
		return "", fmt.Errorf("%w: %s already has an operation queued", ErrInvalid, name)
	}
	if phase, _, _ := unstructured.NestedString(app.Object, "status", "operationState", "phase"); phase == "Running" {
		return "", fmt.Errorf("%w: %s is already syncing", ErrInvalid, name)
	}
	patch, err := json.Marshal(map[string]any{
		"metadata": map[string]any{"annotations": map[string]string{"argocd.argoproj.io/refresh": "normal"}},
		"operation": map[string]any{
			"initiatedBy": map[string]any{"username": user},
			"info":        []map[string]string{{"name": "Reason", "value": "sync requested in clusterdeck"}},
			"sync":        map[string]any{},
		},
	})
	if err != nil {
		return "", err
	}
	if _, err := res.Patch(ctx, name, types.MergePatchType, patch, metav1.PatchOptions{}); err != nil {
		return "", err
	}
	target, _, _ := unstructured.NestedString(app.Object, "spec", "source", "targetRevision")
	if target == "" {
		target = "HEAD"
	}
	return fmt.Sprintf("sync of %s to %s requested", name, target), nil
}

func ptr[T any](v T) *T { return &v }

type ArgoApplication struct {
	Name           string     `json:"name"`
	Namespace      string     `json:"namespace"`
	Destination    string     `json:"destination"`
	Sync           string     `json:"sync"`
	Health         string     `json:"health"`
	Revision       string     `json:"revision"`
	OperationPhase string     `json:"operationPhase,omitempty"`
	Changed        *time.Time `json:"changed,omitempty"`
}

func (c *Client) ArgoApplications(ctx context.Context) ([]ArgoApplication, error) {
	if c.Dynamic == nil {
		return nil, nil
	}
	list, err := c.Dynamic.Resource(argoAppGVR).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	out := make([]ArgoApplication, 0, len(list.Items))
	for _, item := range list.Items {
		a := ArgoApplication{Name: item.GetName(), Namespace: item.GetNamespace()}
		a.Destination, _, _ = unstructured.NestedString(item.Object, "spec", "destination", "namespace")
		a.Sync, _, _ = unstructured.NestedString(item.Object, "status", "sync", "status")
		a.Health, _, _ = unstructured.NestedString(item.Object, "status", "health", "status")
		a.Revision, _, _ = unstructured.NestedString(item.Object, "status", "sync", "revision")
		a.OperationPhase, _, _ = unstructured.NestedString(item.Object, "status", "operationState", "phase")
		for _, f := range [][]string{
			{"status", "operationState", "finishedAt"},
			{"status", "operationState", "startedAt"},
			{"status", "reconciledAt"},
		} {
			if s, _, _ := unstructured.NestedString(item.Object, f...); s != "" {
				if t, err := time.Parse(time.RFC3339, s); err == nil {
					a.Changed = &t
					break
				}
			}
		}
		out = append(out, a)
	}
	return out, nil
}
