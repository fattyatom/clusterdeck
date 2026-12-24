package kube

import (
	"testing"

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
		{0, 0, platform.Status{Text: "0/0 ready", Tone: "good"}},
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
