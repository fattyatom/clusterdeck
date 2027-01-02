package doco

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fattyatom/clusterdeck/internal/doco/fake"
)

var reportAt = time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)

func managed(service string) fake.Container {
	return fake.Container{Name: service, Service: service, State: "running", Labels: map[string]string{labelManager: manager}}
}

func passOver(minute int, trigger, status, message string, stacks ...string) fake.Run {
	r := fake.Run{JobID: fmt.Sprintf("run-%d", minute), Trigger: trigger, Status: status, Message: message, CreatedAt: reportAt.Add(time.Duration(minute) * time.Minute)}
	for _, s := range stacks {
		r.Deployments = append(r.Deployments, fake.Target{Stack: s})
	}
	return r
}

func reportOf(t *testing.T, permissions []string, fill func(*fake.Server)) *Report {
	t.Helper()
	s := fake.New(map[string][]string{"key": permissions})
	t.Cleanup(s.Close)
	fill(s)
	rep, err := (&Client{URL: s.URL, Key: "key"}).Report(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

var allPermissions = []string{fake.RunsRead, fake.JobsRead, fake.ProjectsInspect}

func TestReportMarksAnAppWhoseLatestDeploymentFailed(t *testing.T) {
	const webFailed = "deployment failed: failed to deploy stack web: failed to pull images"
	for _, tc := range []struct {
		name string
		runs []fake.Run
		want string
	}{
		{"never run", nil, ""},
		{"failed last", []fake.Run{passOver(1, "poll", "succeeded", "", "web"), passOver(2, "webhook", "failed", webFailed, "web")}, "run-2"},
		{"succeeded since", []fake.Run{passOver(1, "poll", "failed", webFailed, "web"), passOver(2, "poll", "succeeded", "", "web")}, ""},
		{"retry held back since", []fake.Run{passOver(1, "poll", "failed", webFailed, "web"), passOver(2, "poll", "skipped", "deployment retry suppressed", "web")}, "run-1"},
		{"retry under way", []fake.Run{passOver(1, "poll", "failed", webFailed, "web"), passOver(2, "poll", "running", "", "web")}, "run-1"},
		{"another stack failed since", []fake.Run{passOver(1, "poll", "failed", webFailed, "web"), passOver(2, "poll", "failed", "failed to deploy stack other: x", "web", "other")}, "run-1"},
		{"only another stack failed", []fake.Run{passOver(1, "poll", "failed", "failed to deploy stack other: x", "web", "other")}, ""},
		{"a scheduled job ran since", []fake.Run{passOver(1, "poll", "failed", webFailed, "web"), passOver(2, "scheduled_job", "succeeded", "", "web")}, "run-1"},
		{"a run without the stack since", []fake.Run{passOver(1, "poll", "failed", webFailed, "web"), passOver(2, "poll", "succeeded", "", "other")}, "run-1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rep := reportOf(t, allPermissions, func(s *fake.Server) {
				s.SetProject("web", managed("web"))
				for _, r := range tc.runs {
					s.AddRun(r)
				}
			})
			if len(rep.Apps) != 1 {
				t.Fatalf("apps = %+v, want one", rep.Apps)
			}
			got := ""
			if rep.Apps[0].FailedRun != nil {
				got = rep.Apps[0].FailedRun.ID
			}
			if got != tc.want {
				t.Fatalf("failed run = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestReportKeepsTheNewestPassAndTheFailedOnes(t *testing.T) {
	rep := reportOf(t, allPermissions, func(s *fake.Server) {
		s.AddRun(passOver(1, "poll", "failed", "x", "web"))
		s.AddRun(passOver(2, "poll", "succeeded", "", "web"))
		s.AddRun(passOver(3, "webhook", "failed", "x", "web"))
		s.AddRun(passOver(4, "poll", "skipped", "deployment paused", "web"))
		s.AddRun(passOver(5, "poll", "succeeded", "", "web"))
		s.AddRun(passOver(6, "scheduled_job", "failed", "x", "web"))
	})
	var ids []string
	for _, r := range rep.Runs {
		ids = append(ids, r.ID)
	}
	if want := []string{"run-5", "run-3", "run-1"}; !slices.Equal(ids, want) {
		t.Fatalf("runs = %v, want %v", ids, want)
	}
}

func TestARunStoppedByASelfUpdateIsSkippedNotFailed(t *testing.T) {
	const handover = "self-update handover in progress"
	for _, tc := range []struct{ name, status, message, want string }{
		{"a poll during the handover", "failed", handover, "skipped"},
		{"a webhook during the handover", "skipped", handover, "skipped"},
		{"a stack failed too", "failed", "failed to deploy stack web: failed to pull images\n" + handover, "failed"},
		{"the handover went wrong", "failed", handover + "\nfailed to remove the old container", "failed"},
		{"an error that quotes it", "failed", "failed to deploy stack web: " + handover, "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rep := reportOf(t, allPermissions, func(s *fake.Server) { s.AddRun(passOver(1, "poll", tc.status, tc.message, "web")) })
			if len(rep.Runs) != 1 || rep.Runs[0].Status != tc.want {
				t.Fatalf("runs = %+v, want one %s", rep.Runs, tc.want)
			}
			if explained := rep.Runs[0].Reason == "doco-cd was updating itself"; explained != (tc.want == "skipped") {
				t.Fatalf("reason = %q for a %s run", rep.Runs[0].Reason, tc.want)
			}
		})
	}
}

func TestReportLimitsTheRuns(t *testing.T) {
	rep := reportOf(t, allPermissions, func(s *fake.Server) {
		for i := range 30 {
			s.AddRun(passOver(i, "poll", "failed", "x", "web"))
		}
	})
	if len(rep.Runs) != 10 || rep.Runs[0].ID != "run-29" {
		t.Fatalf("got %d runs, want the newest 10: %+v", len(rep.Runs), rep.Runs)
	}
}

func TestReportSaysWhatItCouldNotRead(t *testing.T) {
	fill := func(s *fake.Server) {
		s.SetProject("web", managed("web"))
		s.AddRun(passOver(1, "poll", "succeeded", "", "web"))
	}
	for _, tc := range []struct {
		name        string
		permissions []string
		apps, runs  bool
		notices     []string
	}{
		{"everything", allPermissions, true, true, []string{}},
		{"no projects", []string{fake.RunsRead, fake.JobsRead}, false, true, []string{"Apps: " + ErrForbidden.Error()}},
		{"no runs", []string{fake.JobsRead, fake.ProjectsInspect}, true, false, []string{"Runs: " + ErrForbidden.Error()}},
		{"no jobs", []string{fake.RunsRead, fake.ProjectsInspect}, true, true, []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rep := reportOf(t, tc.permissions, fill)
			if (rep.Apps != nil) != tc.apps || (rep.Runs != nil) != tc.runs {
				t.Fatalf("report = %+v", rep)
			}
			if len(rep.Notices) != len(tc.notices) {
				t.Fatalf("notices = %q, want %q", rep.Notices, tc.notices)
			}
			for i, want := range tc.notices {
				section, _, _ := strings.Cut(want, ":")
				if !strings.HasPrefix(rep.Notices[i], section+":") || !strings.Contains(rep.Notices[i], ErrForbidden.Error()) {
					t.Fatalf("notice = %q, want %q", rep.Notices[i], want)
				}
			}
		})
	}
}

func TestReportTellsEmptyFromUnreadable(t *testing.T) {
	rep := reportOf(t, allPermissions, func(*fake.Server) {})
	raw, _ := json.Marshal(rep)
	if want := `{"notices":[],"apps":[],"runs":[]}`; string(raw) != want {
		t.Fatalf("empty doco-cd = %s, want %s", raw, want)
	}
	rep = reportOf(t, nil, func(*fake.Server) {})
	raw, _ = json.Marshal(rep)
	if !strings.Contains(string(raw), `"apps":null,"runs":null`) || len(rep.Notices) != 2 {
		t.Fatalf("unreadable doco-cd = %s, want nulls and two notices", raw)
	}
}

func TestReportSaysOnceWhatStopsEverything(t *testing.T) {
	s := fake.New(nil)
	rep, err := (&Client{URL: s.URL, Key: "wrong"}).Report(context.Background())
	if err != nil || !slices.Equal(rep.Notices, []string{ErrUnauthorized.Error()}) {
		t.Fatalf("wrong key: notices = %q (%v)", rep.Notices, err)
	}
	s.Close()
	rep, err = (&Client{URL: s.URL, Key: "wrong"}).Report(context.Background())
	if err != nil || len(rep.Notices) != 1 || !strings.Contains(rep.Notices[0], ErrUnavailable.Error()) {
		t.Fatalf("unreachable: notices = %q (%v)", rep.Notices, err)
	}
}

func TestReportNeedsAConfiguredClient(t *testing.T) {
	if _, err := (&Client{URL: "http://doco"}).Report(context.Background()); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("err = %v, want ErrNotConfigured", err)
	}
}

func TestOnlyAFinishedDeploymentDeploysAStack(t *testing.T) {
	end := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		run  Run
		want bool
	}{
		{"succeeded", Run{Trigger: "webhook", Status: "succeeded", Stacks: []string{"testing-shop"}, FinishedAt: &end}, true},
		{"failed", Run{Trigger: "webhook", Status: "failed", Stacks: []string{"testing-shop"}, FinishedAt: &end}, false},
		{"a scheduled job", Run{Trigger: "scheduled_job", Status: "succeeded", Stacks: []string{"testing-shop"}, FinishedAt: &end}, false},
		{"another stack", Run{Trigger: "webhook", Status: "succeeded", Stacks: []string{"testing-blog"}, FinishedAt: &end}, false},
		{"no end", Run{Trigger: "webhook", Status: "succeeded", Stacks: []string{"testing-shop"}}, false},
	} {
		if got := tc.run.Deployed("testing-shop"); got != tc.want {
			t.Errorf("%s: Deployed = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestReportTellsWhichRunDeployedAnApp(t *testing.T) {
	const webFailed = "deployment failed: failed to deploy stack web: failed to pull images"
	for want, runs := range map[string][]fake.Run{
		"":      {passOver(1, "scheduled_job", "succeeded", "", "web"), passOver(2, "poll", "succeeded", "", "other"), passOver(3, "poll", "running", "", "web")},
		"run-2": {passOver(1, "poll", "succeeded", "", "web"), passOver(2, "poll", "succeeded", "", "web"), passOver(3, "poll", "failed", webFailed, "web")},
	} {
		for i := range runs {
			if runs[i].Status != "running" {
				ended := runs[i].CreatedAt.Add(time.Second)
				runs[i].FinishedAt = &ended
			}
		}
		rep := reportOf(t, allPermissions, func(s *fake.Server) {
			s.SetProject("web", managed("web"))
			for _, r := range runs {
				s.AddRun(r)
			}
		})
		got := ""
		if r := rep.Apps[0].DeployedRun; r != nil {
			got = r.ID
		}
		if got != want {
			t.Errorf("deployed by %q, want %q", got, want)
		}
	}
}
