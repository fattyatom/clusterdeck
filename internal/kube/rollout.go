package kube

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/fattyatom/clusterdeck/internal/gitops"
	"github.com/fattyatom/clusterdeck/internal/platform"
)

const (
	AnnRevision            = "deployment.kubernetes.io/revision"
	AnnChangeCause         = "kubernetes.io/change-cause"
	AnnArgoTracking        = "argocd.argoproj.io/tracking-id"
	LabelArgoInstance      = "app.kubernetes.io/instance"
	maxHistory             = 10
	StageDone, StageActive = "done", "active"
	StageFailed            = "failed"
	StagePending           = "pending"
)

var badWaiting = map[string]bool{
	"CrashLoopBackOff": true, "ImagePullBackOff": true, "ErrImagePull": true,
	"CreateContainerConfigError": true, "CreateContainerError": true, "InvalidImageName": true,
}

type Stage struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	Detail string `json:"detail"`
}

type Revision struct {
	Revision    int64     `json:"revision"`
	Images      []string  `json:"images"`
	Created     time.Time `json:"created"`
	Replicas    int32     `json:"replicas"`
	Ready       int32     `json:"ready"`
	Current     bool      `json:"current"`
	ChangeCause string    `json:"changeCause"`
}

type SyncRecord struct {
	ID         int64      `json:"id"`
	Revision   string     `json:"revision"`
	DeployedAt *time.Time `json:"deployedAt"`
}

type Manager struct {
	Kind             string         `json:"kind"`
	Application      string         `json:"application"`
	Namespace        string         `json:"namespace"`
	Source           *gitops.Source `json:"source"`
	SourceNote       string         `json:"sourceNote"`
	PreviousRevision string         `json:"previousRevision"`
	AutoSync         bool           `json:"autoSync"`
	SelfHeal         bool           `json:"selfHeal"`
	SyncStatus       string         `json:"syncStatus"`
	Health           string         `json:"health"`
	SyncRevision     string         `json:"syncRevision"`
	History          []SyncRecord   `json:"history"`
}

// RollbackPolicy says whether a rollback pull request can be opened, and why not.
type RollbackPolicy struct {
	Allowed bool   `json:"allowed"`
	Reason  string `json:"reason"`
}

type Rollout struct {
	Namespace string          `json:"namespace"`
	Name      string          `json:"name"`
	Revision  int64           `json:"revision"`
	Desired   int32           `json:"desired"`
	Updated   int32           `json:"updated"`
	Ready     int32           `json:"ready"`
	Available int32           `json:"available"`
	Status    platform.Status `json:"status"`
	Phase     string          `json:"-"`
	Message   string          `json:"message"`
	Problems  []string        `json:"problems"`
	Stages    []Stage         `json:"stages"`
	History   []Revision      `json:"history"`
	Manager   Manager         `json:"manager"`
	Rollback  RollbackPolicy  `json:"rollback"`
}

type argoApp struct {
	name, namespace string
	obj             map[string]any
}

func revisionOf(meta metav1.ObjectMeta) int64 {
	n, _ := strconv.ParseInt(meta.Annotations[AnnRevision], 10, 64)
	return n
}

func (c *Client) Rollouts(ctx context.Context, ns, app string) ([]Rollout, error) {
	deps, err := c.Core.AppsV1().Deployments(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list deployments: %w", err)
	}
	rss, err := c.Core.AppsV1().ReplicaSets(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list replicasets: %w", err)
	}
	pods, err := c.Core.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list pods: %w", err)
	}
	apps, _ := c.argoApps(ctx) // the page still shows the rollout
	out := []Rollout{}
	for _, d := range deps.Items {
		if appName(d.ObjectMeta, d.Spec.Template) != app {
			continue
		}
		out = append(out, c.describeRollout(&d, rss.Items, pods.Items, apps))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func appName(meta metav1.ObjectMeta, tmpl corev1.PodTemplateSpec) string {
	if n := tmpl.Labels[AppLabel]; n != "" {
		return n
	}
	if n := meta.Labels[AppLabel]; n != "" {
		return n
	}
	return meta.Name
}

func ownedReplicaSets(d *appsv1.Deployment, rss []appsv1.ReplicaSet) []appsv1.ReplicaSet {
	var out []appsv1.ReplicaSet
	for _, rs := range rss {
		for _, ref := range rs.OwnerReferences {
			if ref.Kind == "Deployment" && ref.Name == d.Name && (d.UID == "" || ref.UID == d.UID) {
				out = append(out, rs)
				break
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return revisionOf(out[i].ObjectMeta) > revisionOf(out[j].ObjectMeta) })
	return out
}

func (c *Client) describeRollout(d *appsv1.Deployment, allRS []appsv1.ReplicaSet, pods []corev1.Pod, apps []argoApp) Rollout {
	r := Rollout{
		Namespace: d.Namespace,
		Name:      d.Name,
		Revision:  revisionOf(d.ObjectMeta),
		Desired:   replicas(d.Spec.Replicas),
		Updated:   d.Status.UpdatedReplicas,
		Ready:     d.Status.ReadyReplicas,
		Available: d.Status.AvailableReplicas,
		Problems:  []string{},
		History:   []Revision{},
	}
	owned := ownedReplicaSets(d, allRS)
	var current *appsv1.ReplicaSet
	for i, rs := range owned {
		rev := revisionOf(rs.ObjectMeta)
		if rev == r.Revision && current == nil {
			current = &owned[i]
		}
		if len(r.History) < maxHistory {
			images := []string{}
			for _, ctr := range rs.Spec.Template.Spec.Containers {
				images = append(images, ctr.Image)
			}
			r.History = append(r.History, Revision{
				Revision: rev, Images: images, Created: rs.CreationTimestamp.Time,
				Replicas: rs.Status.Replicas, Ready: rs.Status.ReadyReplicas,
				Current: rev == r.Revision, ChangeCause: rs.Annotations[AnnChangeCause],
			})
		}
	}

	failed, problems := rolloutFailure(d, current, pods)
	r.Problems = problems
	progressing := d.Status.ObservedGeneration < d.Generation || r.Updated < r.Desired || d.Status.Replicas > r.Updated || r.Available < r.Desired
	switch {
	case d.Spec.Paused:
		r.Phase = "paused"
	case failed:
		r.Phase = "failed"
	case progressing:
		r.Phase = "progressing"
	default:
		r.Phase = "complete"
	}
	r.Status = toned(r.Phase)
	for _, cond := range d.Status.Conditions {
		if cond.Type == appsv1.DeploymentProgressing {
			r.Message = cond.Message
		}
	}

	r.Manager = managerFor(d, apps)
	r.Stages = stages(r, d)
	r.Rollback = rollbackPolicy(r.Manager, c.Git != nil)
	if err := c.requireAction(d.Namespace); err != nil && r.Rollback.Allowed {
		r.Rollback.Allowed, r.Rollback.Reason = false, "Actions are not enabled in namespace "+d.Namespace+", so rollback is read-only here."
	}

	return r
}

func deadlineExceeded(cond appsv1.DeploymentCondition) bool {
	return cond.Type == appsv1.DeploymentProgressing && cond.Status == corev1.ConditionFalse && cond.Reason == "ProgressDeadlineExceeded"
}

func rolloutFailure(d *appsv1.Deployment, current *appsv1.ReplicaSet, pods []corev1.Pod) (bool, []string) {
	problems := []string{}
	failed := false
	for _, cond := range d.Status.Conditions {
		if deadlineExceeded(cond) {
			failed = true
			problems = append(problems, "progress deadline exceeded")
		}
	}
	if current == nil {
		return failed, problems
	}
	hash := current.Labels["pod-template-hash"]
	seen := map[string]bool{}
	for _, p := range pods {
		if hash == "" || p.Labels["pod-template-hash"] != hash {
			continue
		}
		for _, cs := range append(append([]corev1.ContainerStatus{}, p.Status.InitContainerStatuses...), p.Status.ContainerStatuses...) {
			if w := cs.State.Waiting; w != nil && badWaiting[w.Reason] && !seen[w.Reason] {
				seen[w.Reason] = true
				failed = true
				problems = append(problems, fmt.Sprintf("%s: %s", p.Name, w.Reason))
			}
		}
	}
	return failed, problems
}

func stages(r Rollout, d *appsv1.Deployment) []Stage {
	out := []Stage{}
	if r.Manager.Kind == "argocd" {
		st := StageDone
		switch r.Manager.SyncStatus {
		case "OutOfSync":
			st = StageActive
		case "Unknown", "":
			st = StagePending
		}
		out = append(out, Stage{"Synced", st, strings.TrimSpace(r.Manager.SyncStatus + " " + short(r.Manager.SyncRevision))})
	} else {
		out = append(out, Stage{"Applied", StageDone, fmt.Sprintf("generation %d", d.Generation)})
	}

	rollState := StageDone
	if r.Updated < r.Desired || d.Status.ObservedGeneration < d.Generation || d.Status.Replicas > r.Updated {
		rollState = StageActive
	}
	if r.Phase == "failed" {
		rollState = StageFailed
	}
	if r.Phase == "paused" {
		rollState = StagePending
	}
	out = append(out, Stage{"Rolled out", rollState, fmt.Sprintf("revision %d · %d/%d updated", r.Revision, r.Updated, r.Desired)})

	availState := StageDone
	if r.Available < r.Desired {
		availState = StageActive
		if rollState == StageFailed {
			availState = StageFailed
		} else if rollState == StagePending {
			availState = StagePending
		}
	}
	out = append(out, Stage{"Available", availState, fmt.Sprintf("%d/%d available", r.Available, r.Desired)})

	healthState := StageDone
	detail := "no problems seen"
	switch {
	case len(r.Problems) > 0:
		healthState, detail = StageFailed, strings.Join(r.Problems, "; ")
	case availState != StageDone:
		healthState, detail = StagePending, "waiting for the rollout"
	case r.Manager.Kind == "argocd" && r.Manager.Health != "" && r.Manager.Health != "Healthy":
		healthState, detail = StageActive, "Argo CD: "+r.Manager.Health
	}
	return append(out, Stage{"Healthy", healthState, detail})
}

func short(rev string) string {
	if len(rev) > 7 {
		return rev[:7]
	}
	return rev
}

func rollbackPolicy(m Manager, git bool) RollbackPolicy {
	switch {
	case m.Kind != "argocd":
		return RollbackPolicy{Reason: "Argo CD does not manage this Deployment, so there is no earlier commit to go back to. Roll it back with the tool that deployed it."}
	case !git:
		return RollbackPolicy{Reason: fmt.Sprintf("A rollback is a pull request, and this install has no GitHub access to open one. Revert in git to the commit before %s.", short(m.SyncRevision))}
	case m.Source == nil:
		return RollbackPolicy{Reason: fmt.Sprintf("Rollback by pull request cannot handle Argo CD application %s: %s.", m.Application, m.SourceNote)}
	case m.PreviousRevision == "":
		return RollbackPolicy{Reason: fmt.Sprintf("The sync history of Argo CD application %s has no earlier commit to roll back to.", m.Application)}
	}
	return RollbackPolicy{Allowed: true, Reason: fmt.Sprintf("Rollback opens a pull request that restores %s to an earlier synced commit. It takes effect when you merge it and Argo CD syncs.", strings.Trim(m.Source.Path, "/"))}
}

// argoApps is empty, without an error, on a cluster that has no Argo CD.
func (c *Client) argoApps(ctx context.Context) ([]argoApp, error) {
	if c.Dynamic == nil {
		return nil, nil
	}
	list, err := c.Dynamic.Resource(argoAppGVR).List(ctx, metav1.ListOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list Argo CD applications: %w", err)
	}
	out := make([]argoApp, 0, len(list.Items))
	for _, item := range list.Items {
		out = append(out, argoApp{name: item.GetName(), namespace: item.GetNamespace(), obj: item.Object})
	}
	return out, nil
}

func managerFor(d *appsv1.Deployment, apps []argoApp) Manager {
	m := Manager{Kind: "none", History: []SyncRecord{}}
	var match *argoApp
	tracked := ""
	if id := d.Annotations[AnnArgoTracking]; id != "" {
		tracked, _, _ = strings.Cut(id, ":")
	} else if inst := d.Labels[LabelArgoInstance]; inst != "" {
		tracked = inst
	}
	for i, a := range apps {
		if tracked != "" && a.name == tracked {
			match = &apps[i]
			break
		}
	}
	if match == nil && tracked == "" {
		for i, a := range apps {
			if ns, _, _ := unstructured.NestedString(a.obj, "spec", "destination", "namespace"); ns == d.Namespace {
				match = &apps[i]
				break
			}
		}
	}
	if match == nil {
		return m
	}
	return managerFromApp(*match)
}

func managerFromApp(match argoApp) Manager {
	m := Manager{Kind: "argocd", Application: match.name, Namespace: match.namespace, History: []SyncRecord{}}
	if sources, found, _ := unstructured.NestedSlice(match.obj, "spec", "sources"); found && len(sources) > 0 {
		m.SourceNote = "the application has several sources, and only one is supported"
	} else {
		chart, _, _ := unstructured.NestedString(match.obj, "spec", "source", "chart")
		src := gitops.Source{}
		src.RepoURL, _, _ = unstructured.NestedString(match.obj, "spec", "source", "repoURL")
		src.Path, _, _ = unstructured.NestedString(match.obj, "spec", "source", "path")
		src.TargetRevision, _, _ = unstructured.NestedString(match.obj, "spec", "source", "targetRevision")
		if chart != "" {
			m.SourceNote = "the application deploys a chart from a Helm repository, not a path in git"
		} else if err := gitops.Supported(src); err != nil {
			m.SourceNote = strings.TrimPrefix(err.Error(), gitops.ErrUnsupported.Error()+": ")
		} else {
			m.Source = &src
		}
	}
	if auto, found, _ := unstructured.NestedMap(match.obj, "spec", "syncPolicy", "automated"); found && auto != nil {
		enabled, hasEnabled, _ := unstructured.NestedBool(match.obj, "spec", "syncPolicy", "automated", "enabled")
		m.AutoSync = !hasEnabled || enabled
		heal, _, _ := unstructured.NestedBool(match.obj, "spec", "syncPolicy", "automated", "selfHeal")
		m.SelfHeal = m.AutoSync && heal
	}
	m.SyncStatus, _, _ = unstructured.NestedString(match.obj, "status", "sync", "status")
	m.SyncRevision, _, _ = unstructured.NestedString(match.obj, "status", "sync", "revision")
	m.Health, _, _ = unstructured.NestedString(match.obj, "status", "health", "status")
	history, _, _ := unstructured.NestedSlice(match.obj, "status", "history")
	for i := len(history) - 1; i >= 0 && len(m.History) < maxHistory; i-- {
		h, ok := history[i].(map[string]any)
		if !ok {
			continue
		}
		rec := SyncRecord{}
		rec.ID, _, _ = unstructured.NestedInt64(h, "id")
		rec.Revision, _, _ = unstructured.NestedString(h, "revision")
		if at, _, _ := unstructured.NestedString(h, "deployedAt"); at != "" {
			if t, err := time.Parse(time.RFC3339, at); err == nil {
				rec.DeployedAt = &t
			}
		}
		m.History = append(m.History, rec)
	}
	for _, h := range m.History {
		if h.Revision != "" && h.Revision != m.SyncRevision {
			m.PreviousRevision = h.Revision
			break
		}
	}
	return m
}

func (c *Client) RollbackPR(ctx context.Context, appNS, appName, toRevision, user string) (string, error) {
	if c.Git == nil {
		return "", fmt.Errorf("%w: rollback by pull request is not configured", ErrForbidden)
	}
	if c.Dynamic == nil {
		return "", fmt.Errorf("%w: Argo CD is not reachable", ErrInvalid)
	}
	obj, err := c.Dynamic.Resource(argoAppGVR).Namespace(appNS).Get(ctx, appName, metav1.GetOptions{})
	if err != nil {
		return "", err
	}
	if dest, _, _ := unstructured.NestedString(obj.Object, "spec", "destination", "namespace"); !c.actionAllowed(dest) {
		return "", fmt.Errorf("%w: %s deploys to namespace %q, which is not in ACTIONS_NAMESPACES", ErrForbidden, appName, dest)
	}
	m := managerFromApp(argoApp{name: obj.GetName(), namespace: obj.GetNamespace(), obj: obj.Object})
	if m.Source == nil {
		return "", fmt.Errorf("%w: %s", ErrInvalid, m.SourceNote)
	}
	if toRevision == "" {
		toRevision = m.PreviousRevision
	}
	known := false
	for _, h := range m.History {
		known = known || (h.Revision == toRevision && toRevision != "")
	}
	if !known || toRevision == m.SyncRevision {
		return "", fmt.Errorf("%w: %q is not an earlier revision in %s's sync history", ErrInvalid, toRevision, appName)
	}
	pr, err := c.Git.OpenRollback(ctx, gitops.Request{App: appName, Source: *m.Source, FromRevision: m.SyncRevision, ToRevision: toRevision, User: user})
	if err != nil {
		if gitops.Refused(err) {
			return "", fmt.Errorf("%w: %v", ErrInvalid, err)
		}
		return "", err
	}
	if pr.Existing {
		return fmt.Sprintf("a rollback pull request for this revision is already open: %s", pr.URL), nil
	}
	return fmt.Sprintf("opened pull request #%d: %s", pr.Number, pr.URL), nil
}

// requireAction refuses an action in a namespace outside ActionNamespaces.
// Every action that changes a namespace calls it first.
func (c *Client) requireAction(ns string) error {
	if !c.actionAllowed(ns) {
		return fmt.Errorf("%w: actions are not enabled in namespace %s", ErrForbidden, ns)
	}
	return nil
}

func (c *Client) actionAllowed(ns string) bool {
	if len(c.ActionNamespaces) == 0 {
		return true
	}
	return slices.Contains(c.ActionNamespaces, ns)
}
