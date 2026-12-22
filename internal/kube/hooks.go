package kube

import (
	"context"
	"fmt"
	"strings"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// RestoreHookJob is the hook Job that restores a snapshot when git asks for it.
const RestoreHookJob = "restore-hook"

const hookLogLines = 200

// HookRun is the last run of an Argo CD hook Job. Lines is what its main
// container logged, once it is done.
type HookRun struct {
	Created time.Time
	Done    bool
	Failed  bool
	Lines   []string
}

// HookRun returns nil when the namespace has no such Job.
func (c *Client) HookRun(ctx context.Context, ns, name string) (*HookRun, error) {
	job, err := c.Core.BatchV1().Jobs(ns).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("job %s/%s: %w", ns, name, err)
	}
	run := &HookRun{Created: job.CreationTimestamp.Time}
	for _, cond := range job.Status.Conditions {
		if cond.Status == corev1.ConditionTrue && (cond.Type == batchv1.JobComplete || cond.Type == batchv1.JobFailed) {
			run.Done, run.Failed = true, cond.Type == batchv1.JobFailed
		}
	}
	if !run.Done {
		return run, nil
	}
	pods, err := c.Core.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list pods: %w", err)
	}
	pod := latestPodOf(job.UID, pods.Items)
	if pod == "" || run.Failed {
		return run, nil
	}
	raw, err := c.Core.CoreV1().Pods(ns).GetLogs(pod, &corev1.PodLogOptions{TailLines: ptr(int64(hookLogLines))}).DoRaw(ctx)
	if err != nil {
		return nil, fmt.Errorf("logs %s/%s: %w", ns, pod, err)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			run.Lines = append(run.Lines, line)
		}
	}
	return run, nil
}

func latestPodOf(owner types.UID, pods []corev1.Pod) string {
	name, at := "", time.Time{}
	for _, p := range pods {
		ref := metav1.GetControllerOfNoCopy(&p)
		if ref == nil && len(p.OwnerReferences) > 0 {
			ref = &p.OwnerReferences[0]
		}
		if ref != nil && ref.UID == owner && (name == "" || p.CreationTimestamp.After(at)) {
			name, at = p.Name, p.CreationTimestamp.Time
		}
	}
	return name
}

// CheckActions refuses a namespace this install may not change.
func (c *Client) CheckActions(ns string) error {
	if ns == "" {
		return fmt.Errorf("%w: the application names no destination namespace", ErrForbidden)
	}
	return c.requireAction(ns)
}
