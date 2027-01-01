package kube

import (
	"context"
	"fmt"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// WorkloadState is how far a workload's rollout is, in Rollout's phases.
type WorkloadState struct {
	Name     string
	Phase    string
	Problems []string
	// Idle says that it is scaled to zero, or suspended.
	Idle bool
}

func tracks(meta metav1.ObjectMeta, application string) bool {
	if id := meta.Annotations[AnnArgoTracking]; id != "" {
		name, _, _ := strings.Cut(id, ":")
		return name == application
	}
	return meta.Labels[LabelArgoInstance] == application
}

// ArgoWorkloads lists the Deployments, StatefulSets and CronJobs one Application manages.
func (c *Client) ArgoWorkloads(ctx context.Context, ns, application string) ([]WorkloadState, error) {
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
	sets, err := c.Core.AppsV1().StatefulSets(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list statefulsets: %w", err)
	}
	crons, err := c.Core.BatchV1().CronJobs(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list cronjobs: %w", err)
	}
	var out []WorkloadState
	for _, d := range deps.Items {
		if tracks(d.ObjectMeta, application) {
			r := c.describeRollout(&d, rss.Items, pods.Items, nil)
			out = append(out, WorkloadState{Name: "deployment/" + d.Name, Phase: r.Phase, Problems: r.Problems, Idle: replicas(d.Spec.Replicas) == 0})
		}
	}
	for _, s := range sets.Items {
		if !tracks(s.ObjectMeta, application) {
			continue
		}
		phase, want := "complete", replicas(s.Spec.Replicas)
		if s.Status.ObservedGeneration < s.Generation || s.Status.UpdatedReplicas < want || s.Status.AvailableReplicas < want {
			phase = "progressing"
		}
		out = append(out, WorkloadState{Name: "statefulset/" + s.Name, Phase: phase, Idle: want == 0})
	}
	for _, j := range crons.Items {
		if tracks(j.ObjectMeta, application) {
			out = append(out, WorkloadState{Name: "cronjob/" + j.Name, Phase: "complete", Idle: j.Spec.Suspend != nil && *j.Spec.Suspend})
		}
	}
	return out, nil
}
