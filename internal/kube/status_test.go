package kube

import (
	"context"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"

	"github.com/fattyatom/clusterdeck/internal/platform"
)

func TestPodStatus(t *testing.T) {
	for name, tc := range map[string]struct {
		pod  PodInfo
		want platform.Status
	}{
		"ready":            {PodInfo{Phase: "Running", Ready: true}, platform.Status{Text: "Running", Tone: "good"}},
		"not ready":        {PodInfo{Phase: "Running"}, platform.Status{Text: "NotReady", Tone: "warn"}},
		"crashing":         {PodInfo{Phase: "Running", Reason: "CrashLoopBackOff"}, platform.Status{Text: "CrashLoopBackOff", Tone: "bad"}},
		"error, yet ready": {PodInfo{Phase: "Running", Ready: true, Reason: "Error"}, platform.Status{Text: "Error", Tone: "bad"}},
		"starting":         {PodInfo{Phase: "Pending", Reason: "ContainerCreating"}, platform.Status{Text: "ContainerCreating", Tone: "warn"}},
		"initializing":     {PodInfo{Phase: "Pending", Reason: "PodInitializing"}, platform.Status{Text: "PodInitializing", Tone: "warn"}},
		"terminating":      {PodInfo{Phase: "Running", Reason: "Terminating"}, platform.Status{Text: "Terminating", Tone: "warn"}},
		"last seconds":     {PodInfo{Phase: "Running", Ready: true, Reason: "Terminating"}, platform.Status{Text: "Terminating", Tone: "good"}},
		"pending":          {PodInfo{Phase: "Pending"}, platform.Status{Text: "Pending", Tone: "warn"}},
		"finished":         {PodInfo{Phase: "Succeeded"}, platform.Status{Text: "Completed", Tone: "muted"}},
		"evicted":          {PodInfo{Phase: "Failed"}, platform.Status{Text: "Failed", Tone: "bad"}},
		"no phase":         {PodInfo{}, platform.Status{Text: "Unknown", Tone: "warn"}},
	} {
		if got := podStatus(tc.pod); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

func TestWorkloadStatus(t *testing.T) {
	for _, tc := range []struct {
		ready, desired int32
		want           platform.Status
	}{
		{2, 2, platform.Status{Text: "2/2 ready", Tone: "good"}},
		{1, 2, platform.Status{Text: "1/2 ready", Tone: "bad"}},
		{3, 2, platform.Status{Text: "3/2 ready", Tone: "good"}},
		{0, 0, platform.Status{Text: "0/0 ready", Tone: "muted"}},
	} {
		if got := workloadStatus(tc.ready, tc.desired); got != tc.want {
			t.Errorf("%d of %d: %v, want %v", tc.ready, tc.desired, got, tc.want)
		}
	}
}

func TestNodeStatus(t *testing.T) {
	for _, tc := range []struct {
		ready, unschedulable bool
		want                 platform.Status
	}{
		{true, false, platform.Status{Text: "Ready", Tone: "good"}},
		{true, true, platform.Status{Text: "cordoned", Tone: "warn"}},
		{false, false, platform.Status{Text: "NotReady", Tone: "bad"}},
		{false, true, platform.Status{Text: "NotReady", Tone: "bad"}},
	} {
		if got := nodeStatus(tc.ready, tc.unschedulable); got != tc.want {
			t.Errorf("ready %v, unschedulable %v: %v, want %v", tc.ready, tc.unschedulable, got, tc.want)
		}
	}
}

func TestToned(t *testing.T) {
	for text, tone := range map[string]platform.Tone{
		"Synced": "good", "OutOfSync": "warn",
		"Healthy": "good", "Progressing": "info", "Degraded": "bad", "Missing": "bad", "Suspended": "muted",
		"Succeeded": "good", "Running": "info", "Terminating": "info", "Failed": "bad", "Error": "bad",
		"ok": "good", "stale": "warn", "failed": "bad", "never": "bad", "suspended": "muted", "unknown": "muted",
		"succeeded": "good", "running": "info", "pending": "muted",
		"complete": "good", "progressing": "info", "paused": "muted",
		"Odd": "muted",
	} {
		if got := toned(text); got != (platform.Status{Text: text, Tone: tone}) {
			t.Errorf("%s: %v, want %s", text, got, tone)
		}
	}
	if got := toned(""); got != (platform.Status{Text: "unknown", Tone: "muted"}) {
		t.Errorf("nothing reported: %v", got)
	}
}

func TestANewVersionThatNeverStartsIsUnhealthy(t *testing.T) {
	stuck := deployment("shop", "web", "shop", 2, 2)
	stuck.Status.Conditions = []appsv1.DeploymentCondition{{Type: appsv1.DeploymentProgressing, Status: corev1.ConditionFalse, Reason: "ProgressDeadlineExceeded"}}
	starting := deployment("blog", "web", "blog", 2, 2)
	starting.Status.Conditions = []appsv1.DeploymentCondition{{Type: appsv1.DeploymentProgressing, Status: corev1.ConditionTrue, Reason: "ReplicaSetUpdated"}}
	c, _ := newClient(t, nil, stuck, starting)
	apps, _, err := c.Apps(context.Background())
	if err != nil || len(apps) != 2 {
		t.Fatalf("%d apps (%v)", len(apps), err)
	}
	if blog := apps[0]; !blog.Healthy || blog.Workloads[0].Status.Tone != platform.Good {
		t.Errorf("a version that is starting = %+v", blog)
	}
	if shop, want := apps[1], (platform.Status{Text: "2/2 ready, the new version does not start", Tone: platform.Bad}); shop.Healthy || shop.Workloads[0].Status != want {
		t.Errorf("a version that never started = %+v, want %v", shop, want)
	}
}

func TestPodInfoReadsInitContainers(t *testing.T) {
	waiting := func(name, reason string) corev1.ContainerStatus {
		return corev1.ContainerStatus{Name: name, RestartCount: 2, State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: reason}}}
	}
	p := corev1.Pod{Status: corev1.PodStatus{
		Phase:                 corev1.PodPending,
		InitContainerStatuses: []corev1.ContainerStatus{waiting("migrate", "CrashLoopBackOff")},
		ContainerStatuses:     []corev1.ContainerStatus{waiting("web", "PodInitializing")},
	}}
	if got := podInfo(p); got.Reason != "CrashLoopBackOff" || got.Status.Tone != platform.Bad || *got.Restarts != 4 {
		t.Errorf("pod = %+v (%d restarts), want the reason of its init container", got, *got.Restarts)
	}
}

func TestAStoppedAppIsNotHealthy(t *testing.T) {
	c, _ := newClient(t, nil, deployment("shop", "web", "shop", 0, 0), deployment("blog", "web", "blog", 0, 0), deployment("blog", "db", "blog", 1, 1))
	apps, _, err := c.Apps(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]platform.Status{}
	for _, env := range Catalog(apps, nil, nil) {
		if env.Unhealthy != 0 {
			t.Errorf("%s has %d unhealthy apps", env.ID, env.Unhealthy)
		}
		for _, g := range env.Groups {
			got[g.Key] = g.Status
		}
	}
	if got["shop"] != (platform.Status{Text: "stopped", Tone: platform.Muted}) || got["blog"] != (platform.Status{Text: "healthy", Tone: platform.Good}) {
		t.Errorf("status = %v, want shop stopped and blog healthy", got)
	}
}
