package kube

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"

	"github.com/fattyatom/clusterdeck/internal/gitops"
	"github.com/fattyatom/clusterdeck/internal/platform"
)

type PodInfo struct {
	Name   string          `json:"name"`
	Status platform.Status `json:"status"`
	Phase  string          `json:"-"`
	Ready  bool            `json:"-"`
	Reason string          `json:"-"`
	// Restarts is nil where the platform does not count them.
	Restarts   *int32     `json:"restarts"`
	Node       string     `json:"node"`
	Containers []string   `json:"containers"`
	Started    *time.Time `json:"started,omitempty"`
	Usage
}

type Workload struct {
	Kind    string          `json:"kind"`
	Name    string          `json:"name"`
	Status  platform.Status `json:"status"`
	Ready   int32           `json:"ready"`
	Desired int32           `json:"desired"`
	Images  []string        `json:"images"`
	Pods    []PodInfo       `json:"pods"`
}

type ArgoStatus struct {
	Application string          `json:"application"`
	Namespace   string          `json:"namespace"`
	Sync        platform.Status `json:"sync"`
	Health      platform.Status `json:"health"`
	Revision    string          `json:"revision"`
	// Operation is the last one, or none.
	Operation *platform.Status `json:"operation,omitempty"`
	Syncing   bool             `json:"syncing"`
}

type App struct {
	Name      string       `json:"name"`
	Namespace string       `json:"namespace"`
	PartOf    string       `json:"-"`
	Env       string       `json:"env"`
	Group     string       `json:"group"`
	Healthy   bool         `json:"healthy"`
	Restarts  int32        `json:"restarts"`
	Workloads []Workload   `json:"workloads"`
	Argo      []ArgoStatus `json:"argo"`
	Stack     *Stack       `json:"stack,omitempty"`
	// CanAct says that the user asking may act on it. The server sets it for each request.
	CanAct bool `json:"canAct"`
}

type workloadSource struct {
	kind     string
	meta     metav1.ObjectMeta
	template corev1.PodTemplateSpec
	selector *metav1.LabelSelector
	ready    int32
	desired  int32
	// stuck says that a new version does not start, while the old one may run on.
	stuck bool
}

func replicas(r *int32) int32 {
	if r == nil {
		return 1
	}
	return *r
}

// Apps lists every app. noArgo says why they come without their Argo CD
// applications, which a cluster without Argo CD does not have.
func (c *Client) Apps(ctx context.Context) (apps []App, noArgo, err error) {
	deps, err := c.Core.AppsV1().Deployments("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, nil, fmt.Errorf("list deployments: %w", err)
	}
	sts, err := c.Core.AppsV1().StatefulSets("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, nil, fmt.Errorf("list statefulsets: %w", err)
	}
	dss, err := c.Core.AppsV1().DaemonSets("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, nil, fmt.Errorf("list daemonsets: %w", err)
	}
	pods, err := c.Core.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, nil, fmt.Errorf("list pods: %w", err)
	}

	var sources []workloadSource
	for _, d := range deps.Items {
		sources = append(sources, workloadSource{"Deployment", d.ObjectMeta, d.Spec.Template, d.Spec.Selector, d.Status.ReadyReplicas, replicas(d.Spec.Replicas), slices.ContainsFunc(d.Status.Conditions, deadlineExceeded)})
	}
	for _, s := range sts.Items {
		sources = append(sources, workloadSource{"StatefulSet", s.ObjectMeta, s.Spec.Template, s.Spec.Selector, s.Status.ReadyReplicas, replicas(s.Spec.Replicas), false})
	}
	for _, d := range dss.Items {
		sources = append(sources, workloadSource{"DaemonSet", d.ObjectMeta, d.Spec.Template, d.Spec.Selector, d.Status.NumberReady, d.Status.DesiredNumberScheduled, false})
	}

	podsByNS := map[string][]corev1.Pod{}
	for _, p := range pods.Items {
		podsByNS[p.Namespace] = append(podsByNS[p.Namespace], p)
	}
	argo, noArgo := c.argoByNamespace(ctx)
	usage := c.usage(ctx, podMetricsGVR)

	byName := map[types.NamespacedName]*App{}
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
		app, ok := byName[key]
		if !ok {
			app = &App{Name: name, Namespace: src.meta.Namespace, Healthy: true, Argo: argo[src.meta.Namespace]}
			if app.Argo == nil {
				app.Argo = []ArgoStatus{}
			}
			byName[key] = app
		}
		if app.PartOf == "" {
			app.PartOf = src.template.Labels[PartOfLabel]
			if app.PartOf == "" {
				app.PartOf = src.meta.Labels[PartOfLabel]
			}
		}
		w := Workload{Kind: src.kind, Name: src.meta.Name, Status: workloadStatus(src.ready, src.desired), Ready: src.ready, Desired: src.desired, Images: []string{}, Pods: []PodInfo{}}
		for _, ctr := range src.template.Spec.Containers {
			w.Images = append(w.Images, ctr.Image)
		}
		if sel, err := metav1.LabelSelectorAsSelector(src.selector); err == nil && !sel.Empty() {
			for _, p := range podsByNS[src.meta.Namespace] {
				if sel.Matches(labels.Set(p.Labels)) {
					info := podInfo(p)
					info.Usage = usage[p.Namespace+"/"+p.Name]
					app.Restarts += *info.Restarts
					w.Pods = append(w.Pods, info)
				}
			}
		}
		if src.stuck {
			w.Status = platform.Status{Text: w.Status.Text + ", the new version does not start", Tone: platform.Bad}
		}
		if src.stuck || w.Ready < w.Desired {
			app.Healthy = false
		}
		app.Workloads = append(app.Workloads, w)
	}

	out := make([]App, 0, len(byName))
	for _, a := range byName {
		sort.Slice(a.Workloads, func(i, j int) bool { return a.Workloads[i].Name < a.Workloads[j].Name })
		out = append(out, *a)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Namespace != out[j].Namespace {
			return out[i].Namespace < out[j].Namespace
		}
		return out[i].Name < out[j].Name
	})
	place(out)
	return out, noArgo, nil
}

// Pod is a pod on its own, also one that belongs to no app.
type Pod struct {
	PodInfo
	Namespace string
	Images    []string
}

// Pods lists every pod of the cluster.
func (c *Client) Pods(ctx context.Context) ([]Pod, error) {
	list, err := c.Core.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list pods: %w", err)
	}
	usage := c.usage(ctx, podMetricsGVR)
	out := make([]Pod, 0, len(list.Items))
	for _, p := range list.Items {
		pod := Pod{PodInfo: podInfo(p), Namespace: p.Namespace}
		pod.Usage = usage[p.Namespace+"/"+p.Name]
		for _, ctr := range p.Spec.Containers {
			pod.Images = append(pod.Images, ctr.Image)
		}
		out = append(out, pod)
	}
	return out, nil
}

const terminating = "Terminating"

func podInfo(p corev1.Pod) PodInfo {
	info := PodInfo{Name: p.Name, Phase: string(p.Status.Phase), Node: p.Spec.NodeName, Containers: []string{}, Restarts: new(int32)}
	for _, ctr := range p.Spec.Containers {
		info.Containers = append(info.Containers, ctr.Name)
	}
	if p.Status.StartTime != nil {
		t := p.Status.StartTime.Time
		info.Started = &t
	}
	if p.DeletionTimestamp != nil {
		info.Reason = terminating
	}
	for _, cs := range slices.Concat(p.Status.InitContainerStatuses, p.Status.ContainerStatuses) {
		*info.Restarts += cs.RestartCount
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
	info.Status = podStatus(info)
	return info
}

func (c *Client) argoByNamespace(ctx context.Context) (map[string][]ArgoStatus, error) {
	out := map[string][]ArgoStatus{}
	if c.Dynamic == nil {
		return out, nil
	}
	list, err := c.Dynamic.Resource(argoAppGVR).List(ctx, metav1.ListOptions{})
	if apierrors.IsNotFound(err) {
		return out, nil
	}
	if err != nil {
		return out, err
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
		a := ArgoStatus{Application: item.GetName(), Namespace: item.GetNamespace(), Sync: toned(sync), Health: toned(health), Revision: rev, Syncing: phase == "Running"}
		if phase != "" {
			op := toned(phase)
			a.Operation = &op
		}
		out[ns] = append(out[ns], a)
	}
	return out, nil
}

func (c *Client) RestartWorkload(ctx context.Context, ns, kind, name string) error {
	if err := c.requireAction(ns); err != nil {
		return err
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
	if err := c.requireAction(ns); err != nil {
		return err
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

	Source    *gitops.Source `json:"source,omitempty"`
	History   []SyncRecord   `json:"history,omitempty"`
	Operation *ArgoOperation `json:"operation,omitempty"`
	Images    []string       `json:"images,omitempty"`
	// Kinds are those of the resources it manages, as group/kind.
	Kinds []string `json:"-"`
	// Workloads counts those of the kinds ArgoWorkloads reads, in any namespace.
	Workloads int `json:"-"`
}

// BackupHookJob is the Argo CD hook Job that backs an app up before a release.
// A sync result carries no labels, so it is recognised by name.
const BackupHookJob = "pre-release-backup"

// ArgoOperation is the sync Argo CD is running, or the last one it ran.
type ArgoOperation struct {
	Phase      string     `json:"phase"`
	Message    string     `json:"message,omitempty"`
	Revision   string     `json:"revision"`
	RetryCount int64      `json:"retryCount,omitempty"`
	RetryLimit int64      `json:"retryLimit,omitempty"`
	User       string     `json:"user,omitempty"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	BackingUp  bool       `json:"backingUp,omitempty"`
}

// ArgoApplication reads one application.
func (c *Client) ArgoApplication(ctx context.Context, namespace, name string) (ArgoApplication, error) {
	if c.Dynamic == nil {
		return ArgoApplication{}, fmt.Errorf("%w: Argo CD is not reachable", ErrInvalid)
	}
	item, err := c.Dynamic.Resource(argoAppGVR).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return ArgoApplication{}, err
	}
	return describeApplication(*item), nil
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
		out = append(out, describeApplication(item))
	}
	return out, nil
}

func describeApplication(item unstructured.Unstructured) ArgoApplication {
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
	resources, _, _ := unstructured.NestedSlice(item.Object, "status", "resources")
	for _, entry := range resources {
		r, _ := entry.(map[string]any)
		group, _, _ := unstructured.NestedString(r, "group")
		kind, _, _ := unstructured.NestedString(r, "kind")
		a.Kinds = append(a.Kinds, group+"/"+kind)
		switch group + "/" + kind {
		case "apps/Deployment", "apps/StatefulSet", "batch/CronJob":
			a.Workloads++
		}
	}
	slices.Sort(a.Kinds)
	a.Kinds = slices.Compact(a.Kinds)
	describeSync(&a, item.Object)
	return a
}

// describeSync reads what Argo CD applies from, and its past and current syncs.
// For an application with several sources it follows the first one on github.com.
func describeSync(a *ArgoApplication, obj map[string]any) {
	m := managerFromApp(argoApp{name: a.Name, namespace: a.Namespace, obj: obj})
	a.Source, a.History = m.Source, m.History
	index := -1
	sources, _, _ := unstructured.NestedSlice(obj, "spec", "sources")
	for i, item := range sources {
		src, _ := item.(map[string]any)
		g := gitops.Source{}
		g.RepoURL, _, _ = unstructured.NestedString(src, "repoURL")
		g.Path, _, _ = unstructured.NestedString(src, "path")
		g.TargetRevision, _, _ = unstructured.NestedString(src, "targetRevision")
		if gitops.Supported(g) == nil {
			a.Source, index = &g, i
			break
		}
	}
	if index >= 0 {
		history, _, _ := unstructured.NestedSlice(obj, "status", "history")
		for i := range a.History {
			h, _ := history[len(history)-1-i].(map[string]any)
			a.History[i].Revision = revisionAt(h, index)
		}
	}
	a.Images, _, _ = unstructured.NestedStringSlice(obj, "status", "summary", "images")

	state, found, _ := unstructured.NestedMap(obj, "status", "operationState")
	if !found {
		return
	}
	op := &ArgoOperation{StartedAt: timeAt(state, "startedAt"), FinishedAt: timeAt(state, "finishedAt")}
	op.Phase, _, _ = unstructured.NestedString(state, "phase")
	op.Message, _, _ = unstructured.NestedString(state, "message")
	op.RetryCount, _, _ = unstructured.NestedInt64(state, "retryCount")
	op.RetryLimit, _, _ = unstructured.NestedInt64(state, "operation", "retry", "limit")
	op.User, _, _ = unstructured.NestedString(state, "operation", "initiatedBy", "username")
	requested, _, _ := unstructured.NestedMap(state, "operation", "sync")
	result, _, _ := unstructured.NestedMap(state, "syncResult")
	if op.Revision = revisionAt(requested, index); op.Revision == "" {
		op.Revision = revisionAt(result, index)
	}
	resources, _, _ := unstructured.NestedSlice(result, "resources")
	for _, item := range resources {
		r, _ := item.(map[string]any)
		op.BackingUp = op.BackingUp || (r["kind"] == "Job" && r["name"] == BackupHookJob && r["hookPhase"] == "Running")
	}
	a.Operation = op
}

func revisionAt(obj map[string]any, index int) string {
	if index < 0 {
		rev, _, _ := unstructured.NestedString(obj, "revision")
		return rev
	}
	revs, _, _ := unstructured.NestedStringSlice(obj, "revisions")
	if index < len(revs) {
		return revs[index]
	}
	return ""
}

func timeAt(obj map[string]any, field string) *time.Time {
	s, _, _ := unstructured.NestedString(obj, field)
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return nil
	}
	return &t
}
