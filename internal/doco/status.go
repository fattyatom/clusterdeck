package doco

import (
	"fmt"

	"github.com/fattyatom/clusterdeck/internal/platform"
)

var tones = map[string]platform.Tone{
	Healthy: platform.Good, Progressing: platform.Info, Degraded: platform.Bad,
	"accepted": platform.Info, JobRunning: platform.Info, JobSucceeded: platform.Good, JobFailed: platform.Bad,
}

// toned judges the health of an app or the status of a run.
func toned(state string) platform.Status {
	if tone, ok := tones[state]; ok {
		return platform.Status{Text: state, Tone: tone}
	}
	return platform.Status{Text: state, Tone: platform.Muted}
}

func jobStatus(result string, exitCode *int) platform.Status {
	s := toned(result)
	switch {
	case result == JobUnknown:
		s.Text = "not known"
	case result == JobFailed && exitCode != nil && *exitCode != 0:
		s.Text = fmt.Sprintf("failed (exit %d)", *exitCode)
	}
	return s
}

func serviceStatus(s Service) platform.Status {
	out := toned(serviceHealth(s))
	out.Text = s.State
	switch {
	case s.State == "exited":
		out.Text = fmt.Sprintf("exited %d", s.ExitCode)
	case s.State == "running" && s.Health != "" && s.Health != "none":
		out.Text = s.Health
	}
	if s.Role != RoleService {
		out.Text += " · " + s.Role
	}
	if s.Manual {
		out.Text += " · started by hand"
	}
	return out
}
