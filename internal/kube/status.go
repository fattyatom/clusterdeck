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
		if p.Reason != terminating {
			s.Tone = platform.Bad
		}
	case p.Phase == "Running" && !p.Ready:
		s.Text = "NotReady"
	case p.Phase == "":
		s.Text = "Unknown"
	}
	return s
}

func workloadStatus(ready, desired int32) platform.Status {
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

var argoTones = map[string]platform.Tone{
	"Synced": platform.Good, "OutOfSync": platform.Warn,
	"Healthy": platform.Good, "Progressing": platform.Info, "Degraded": platform.Bad, "Missing": platform.Bad,
	"Succeeded": platform.Good, "Running": platform.Info, "Terminating": platform.Info, "Failed": platform.Bad, "Error": platform.Bad,
}

// argoStatus reads what Argo CD calls a sync state, a health or the phase of an operation.
func argoStatus(text string) platform.Status {
	if text == "" {
		return platform.Status{Text: "unknown", Tone: platform.Muted}
	}
	if tone, ok := argoTones[text]; ok {
		return platform.Status{Text: text, Tone: tone}
	}
	return platform.Status{Text: text, Tone: platform.Muted}
}
