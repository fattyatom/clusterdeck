package doco

import (
	"testing"

	"github.com/fattyatom/clusterdeck/internal/platform"
)

func TestAppStatus(t *testing.T) {
	for health, tone := range map[string]platform.Tone{Healthy: "good", Progressing: "info", Degraded: "bad"} {
		if got := toned(health); got != (platform.Status{Text: health, Tone: tone}) {
			t.Errorf("%s: %v, want %s", health, got, tone)
		}
	}
}

func TestServiceStatus(t *testing.T) {
	for name, tc := range map[string]struct {
		service Service
		want    platform.Status
	}{
		"running":                     {Service{Role: RoleService, State: "running"}, platform.Status{Text: "running", Tone: "good"}},
		"no health check":             {Service{Role: RoleService, State: "running", Health: "none"}, platform.Status{Text: "running", Tone: "good"}},
		"its health check goes first": {Service{Role: RoleService, State: "running", Health: "unhealthy"}, platform.Status{Text: "unhealthy", Tone: "bad"}},
		"but only while it runs":      {Service{Role: RoleService, State: "restarting", Health: "unhealthy"}, platform.Status{Text: "restarting", Tone: "bad"}},
		"starting":                    {Service{Role: RoleService, State: "running", Health: "starting"}, platform.Status{Text: "starting", Tone: "info"}},
		"stopped":                     {Service{Role: RoleService, State: "exited", ExitCode: 1}, platform.Status{Text: "exited 1", Tone: "bad"}},
		"one-shot that is done":       {Service{Role: RoleOneShot, State: "exited"}, platform.Status{Text: "exited 0 · one-shot", Tone: "good"}},
		"job":                         {Service{Role: RoleJob, State: "exited", ExitCode: 3}, platform.Status{Text: "exited 3 · job", Tone: "good"}},
		"started by hand":             {Service{Role: RoleService, State: "exited", Manual: true}, platform.Status{Text: "exited 0 · started by hand", Tone: "good"}},
	} {
		if got := serviceStatus(tc.service); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

func TestJobStatus(t *testing.T) {
	zero, three := 0, 3
	for _, tc := range []struct {
		result string
		exit   *int
		want   platform.Status
	}{
		{JobFailed, &three, platform.Status{Text: "failed (exit 3)", Tone: "bad"}},
		{JobFailed, &zero, platform.Status{Text: "failed", Tone: "bad"}}, // its run failed, not its container
		{JobFailed, nil, platform.Status{Text: "failed", Tone: "bad"}},
		{JobSucceeded, &zero, platform.Status{Text: "succeeded", Tone: "good"}},
		{JobRunning, &three, platform.Status{Text: "running", Tone: "info"}},
		{JobUnknown, nil, platform.Status{Text: "not known", Tone: "muted"}},
	} {
		if got := jobStatus(tc.result, tc.exit); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.result, got, tc.want)
		}
	}
}

func TestRunStatus(t *testing.T) {
	for status, tone := range map[string]platform.Tone{
		"accepted": "info", "running": "info", "succeeded": "good", "failed": "bad", "skipped": "muted", "odd": "muted",
	} {
		if got := toned(status); got != (platform.Status{Text: status, Tone: tone}) {
			t.Errorf("%s: %v, want %s", status, got, tone)
		}
	}
}

func TestAServiceSaysItsOwnCondition(t *testing.T) {
	for want, s := range map[string]Service{
		Healthy:     {Role: RoleService, State: "running", Health: "healthy"},
		Progressing: {Role: RoleService, State: "running", Health: "starting"},
		Degraded:    {Role: RoleService, State: "running", Health: "unhealthy"},
	} {
		if got := s.Condition(); got != want {
			t.Errorf("%+v is %s, want %s", s, got, want)
		}
	}
	if got := (Service{Role: RoleJob, State: "exited", ExitCode: 1}).Condition(); got != Healthy {
		t.Errorf("a failed scheduled job makes its app %s", got)
	}
}
