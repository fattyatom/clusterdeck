package main

import (
	"fmt"
	"time"

	"github.com/fattyatom/clusterdeck/internal/doco"
	"github.com/fattyatom/clusterdeck/internal/doco/fake"
	"github.com/fattyatom/clusterdeck/internal/kube"
	"github.com/fattyatom/clusterdeck/internal/platform"
	"github.com/fattyatom/clusterdeck/internal/stack"
)

// demoNotes shows an app that would not be rolled back by itself, and one that never had to be.
func demoNotes(now time.Time) func() map[string]*stack.Note {
	return func() map[string]*stack.Note {
		return map[string]*stack.Note{
			"testing-status": nil,
			"testing-wiki":   {At: now.Add(-20 * time.Minute), Text: "Not rolled back automatically: no version was seen running well since clusterdeck started."},
		}
	}
}

func demoDocker(now time.Time) *doco.Client {
	const key = "demo"
	s := fake.New(map[string][]string{key: {fake.RunsRead, fake.JobsRead, fake.ProjectsInspect}})
	at := func(d time.Duration) *time.Time { t := now.Add(-d).UTC(); return &t }

	container := func(env, app, service, image, state, health string, exitCode int, sha string, age time.Duration, extra ...string) fake.Container {
		labels := map[string]string{
			"cd.doco.metadata.manager": "doco-cd", "cd.doco.source.name": "example/infra", "cd.doco.deployment.config.target": env,
			"cd.doco.deployment.target.ref": "main", "cd.doco.deployment.target.sha": sha, "cd.doco.deployment.timestamp": at(age).Format(time.RFC3339),
		}
		for i := 0; i+1 < len(extra); i += 2 {
			labels[extra[i]] = extra[i+1]
		}
		return fake.Container{Name: env + "-" + app + "-" + service + "-1", Service: service, Project: env + "-" + app, Image: image, State: state, Health: health, ExitCode: exitCode, Labels: labels}
	}
	const (
		older  = "8d0e4b2aa1c30b7e5f6a7b8c9d0e1f2a3b4c5d6e"
		newer  = "3f2a9c1e5b7d44aa0c1d2e3f4a5b6c7d8e9f0a1b"
		oneOff = "cd.doco.deployment.one_shot"
		isJob  = "cd.doco.job.enabled"
	)
	s.SetProject("testing-status",
		container("testing", "status", "web", "ghcr.io/example/status:2.1.0", "running", "healthy", 0, newer, 25*time.Minute),
		container("testing", "status", "migrate", "ghcr.io/example/status:2.1.0", "exited", "", 0, newer, 25*time.Minute, oneOff, "true"),
		container("testing", "status", "cleanup", "ghcr.io/example/status:2.1.0", "exited", "", 3, newer, 25*time.Minute, isJob, "true"))
	s.SetProject("production-status",
		container("production", "status", "web", "ghcr.io/example/status:2.0.4", "running", "healthy", 0, older, 3*24*time.Hour),
		container("production", "status", "cleanup", "ghcr.io/example/status:2.0.4", "exited", "", 0, older, 3*24*time.Hour, isJob, "true"))
	s.SetProject("production-wiki",
		container("production", "wiki", "db", "postgres:18", "running", "healthy", 0, older, 9*24*time.Hour),
		container("production", "wiki", "wiki", "ghcr.io/example/wiki:7.3", "running", "unhealthy", 0, newer, 2*time.Hour))
	s.SetProject("testing-wiki",
		container("testing", "wiki", "wiki", "ghcr.io/example/wiki:7.4", "running", "starting", 0, newer, time.Minute),
		container("testing", "wiki", "backup", "ghcr.io/example/backup:1.2", "created", "", 0, newer, time.Minute, isJob, "true", "cd.doco.job.execution_mode", "one_off", "clusterdeck.io/role", "backup"))

	stacks := []fake.Target{{Stack: "production-status"}, {Stack: "production-wiki"}, {Stack: "testing-status"}, {Stack: "testing-wiki"}}
	run := func(id, trigger, status, message string, age time.Duration, targets ...fake.Target) fake.Run {
		return fake.Run{JobID: id, Trigger: trigger, Status: status, Repository: "example/infra", Revision: "main", Deployments: targets, Message: message,
			CreatedAt: *at(age), StartedAt: at(age), FinishedAt: at(age - 20*time.Second), UpdatedAt: *at(age - 20*time.Second)}
	}
	s.AddRun(run("run-1", "webhook", "succeeded", "deployment completed", 3*time.Hour, stacks...))
	s.AddRun(run("run-2", "webhook", "failed", "deployment failed: failed to deploy stack production-status: failed to pull images: demo", 40*time.Minute, stacks...))
	s.AddRun(run("run-3", "poll", "skipped", "deployment retry suppressed", 5*time.Minute, stacks...))
	s.AddRun(run("run-4", "poll", "failed", "self-update handover in progress", 2*time.Minute, stacks...))
	cleanup := run("job-1", "scheduled_job", "failed", "container testing-status/cleanup exited with status 3", 7*time.Hour, fake.Target{Stack: "testing-status"})
	s.AddRun(cleanup)
	for i, status := range []string{"succeeded", "failed", "succeeded", "succeeded"} {
		backup := run(fmt.Sprintf("backup-%d", i), "scheduled_job", status, "", time.Duration(3+6*i)*time.Hour, fake.Target{Stack: "testing-wiki"})
		backup.Repository = "scheduled:testing-wiki-backup-1"
		s.AddRun(backup)
	}
	s.SetJobs(
		fake.Job{Name: "cleanup", Stack: "testing-status", Schedule: "0 4 * * *", ExecutionMode: "restart", Status: "exited (3)", Enabled: true, Valid: true, LastRunAt: at(7 * time.Hour), NextRunAt: at(-17 * time.Hour), LastRun: &cleanup},
		fake.Job{Name: "cleanup", Stack: "production-status", Schedule: "0 4 * * *", ExecutionMode: "restart", Status: "exited (0)", Enabled: true, Valid: true, LastRunAt: at(7 * time.Hour), NextRunAt: at(-17 * time.Hour)},
		fake.Job{Name: "reindex", Stack: "production-wiki", Schedule: "@weekly", ExecutionMode: "restart", Enabled: false, Valid: true},
		fake.Job{Name: "export", Stack: "testing-wiki", Schedule: "often", ScheduleError: "bad schedule", Enabled: true},
	)
	return &doco.Client{URL: s.URL, Key: key}
}

// demoStackChecks has one result of each kind that matters to a reader. The others were not watched.
func demoStackChecks(stack, _ string) *kube.StackCheck {
	return map[string]*kube.StackCheck{
		"testing-status": {Status: platform.Status{Text: "checks passed", Tone: platform.Good}, Icon: "✓", Signals: []kube.StackSignal{
			{Name: "rollout", State: "ok", Detail: "rolled out and healthy"}, {Name: "errors", State: "ok", Detail: "0 error log lines from status since the rollout"}}},
		"testing-wiki": {Status: platform.Status{Text: "checking", Tone: platform.Info}, Icon: "●", Text: "waiting: wiki is progressing", Signals: []kube.StackSignal{
			{Name: "rollout", State: "waiting", Detail: "wiki is progressing"}}},
		"production-wiki": {Status: platform.Status{Text: "checks failed", Tone: platform.Bad}, Icon: "✕", Text: "7 error log lines from wiki since the rollout", Signals: []kube.StackSignal{
			{Name: "rollout", State: "ok", Detail: "rolled out and healthy"}, {Name: "errors", State: "bad", Detail: "7 error log lines from wiki since the rollout"}}},
	}[stack]
}
