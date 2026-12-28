package kube

import (
	"fmt"

	"github.com/fattyatom/clusterdeck/internal/platform"
)

func podStatus(p PodInfo) platform.Status {
	s := platform.Status{Text: p.Phase, Tone: platform.Warn}
	if p.Ready {
		s.Tone = platform.Good
	}
	switch {
	case p.Reason != "":
		s.Text = p.Reason
		if p.Reason != terminating && p.Reason != "ContainerCreating" && p.Reason != "PodInitializing" {
			s.Tone = platform.Bad
		}
	case p.Phase == "Running" && !p.Ready:
		s.Text = "NotReady"
	case p.Phase == "Succeeded":
		s = platform.Status{Text: "Completed", Tone: platform.Muted}
	case p.Phase == "Failed":
		s.Tone = platform.Bad
	case p.Phase == "":
		s.Text = "Unknown"
	}
	return s
}

func workloadStatus(ready, desired int32) platform.Status {
	if desired == 0 && ready == 0 {
		return platform.Status{Text: "0/0 ready", Tone: platform.Muted}
	}
	s := platform.Status{Text: fmt.Sprintf("%d/%d ready", ready, desired), Tone: platform.Good}
	if ready < desired {
		s.Tone = platform.Bad
	}
	return s
}

func nodeStatus(ready, unschedulable bool) platform.Status {
	switch {
	case !ready:
		return platform.Status{Text: "NotReady", Tone: platform.Bad}
	case unschedulable:
		return platform.Status{Text: "cordoned", Tone: platform.Warn}
	}
	return platform.Status{Text: "Ready", Tone: platform.Good}
}

var tones = map[string]platform.Tone{
	// Scheduled jobs and their runs, then rollouts, then Argo CD.
	HealthOK: platform.Good, HealthRunning: platform.Info, HealthStale: platform.Warn, HealthFailed: platform.Bad, HealthNever: platform.Bad,
	"succeeded": platform.Good,
	"complete":  platform.Good, "progressing": platform.Info,
	"Synced": platform.Good, "OutOfSync": platform.Warn,
	"Healthy": platform.Good, "Progressing": platform.Info, "Degraded": platform.Bad, "Missing": platform.Bad,
	"Succeeded": platform.Good, "Running": platform.Info, "Terminating": platform.Info, "Failed": platform.Bad, "Error": platform.Bad,
}

// toned judges a state that has one tone wherever it appears.
func toned(text string) platform.Status {
	if text == "" {
		return platform.Status{Text: "unknown", Tone: platform.Muted}
	}
	if tone, ok := tones[text]; ok {
		return platform.Status{Text: text, Tone: tone}
	}
	return platform.Status{Text: text, Tone: platform.Muted}
}
