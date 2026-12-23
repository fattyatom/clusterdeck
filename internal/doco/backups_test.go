package doco

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/fattyatom/clusterdeck/internal/doco/fake"
)

func TestBackupsAreTheRunsOfTheBackupJobThatWorked(t *testing.T) {
	const job = "testing-shop-backup-1"
	run := func(hours int, change func(*fake.Run)) fake.Run {
		start := t0.Add(-time.Duration(hours) * time.Hour)
		end := start.Add(time.Minute)
		r := fake.Run{JobID: start.String(), Trigger: "scheduled_job", Status: "succeeded", Repository: "scheduled:" + job, CreatedAt: start, StartedAt: &start, FinishedAt: &end, UpdatedAt: end}
		if change != nil {
			change(&r)
		}
		return r
	}
	f, c := newFake(t)
	container := func(name string, extra ...string) fake.Container {
		return fake.Container{Name: name, Service: name, State: "created", Labels: labels(sha1, t0, append([]string{"cd.doco.job.enabled", "true"}, extra...)...)}
	}
	f.SetProject("testing-shop",
		container(job, "clusterdeck.io/role", "backup", "cd.doco.job.execution_mode", "one_off"),
		container("testing-shop-cleanup-1", "cd.doco.job.execution_mode", "one_off"))
	f.SetProject("testing-blog", container("testing-blog-backup-1", "clusterdeck.io/role", "backup", "cd.doco.job.execution_mode", "restart"))
	f.AddRun(run(30, nil))
	f.AddRun(run(24, nil))
	f.AddRun(run(18, func(r *fake.Run) { r.Status = "failed" }))
	f.AddRun(run(12, nil))
	f.AddRun(run(11, func(r *fake.Run) { r.Repository = "scheduled:testing-shop-cleanup-1" }))
	f.AddRun(run(10, func(r *fake.Run) { r.Trigger = "webhook" }))
	f.AddRun(run(9, func(r *fake.Run) { r.Repository = "scheduled:testing-blog-backup-1" }))
	f.AddRun(run(6, nil))
	f.AddRun(run(1, func(r *fake.Run) { r.FinishedAt = nil }))

	got, err := c.Backups(context.Background(), "testing-shop")
	if err != nil || len(got) != 3 {
		t.Fatalf("%+v, %v, want 3", got, err)
	}
	for i, hours := range []int{6, 12, 24} {
		if want := t0.Add(-time.Duration(hours) * time.Hour); !got[i].Start.Equal(want) || !got[i].End.Equal(want.Add(time.Minute)) {
			t.Errorf("backup %d = %+v, want the one at %s", i, got[i], want)
		}
	}
	if got, err := c.Backups(context.Background(), "testing-blog"); err != nil || got == nil || len(got) != 0 {
		t.Errorf("a job whose success only means it started: %+v, %v, want an empty list", got, err)
	}
	if _, err := c.Backups(context.Background(), "testing-ghost"); !errors.Is(err, ErrNotFound) {
		t.Errorf("no such app: %v", err)
	}
	noRuns := fake.New(map[string][]string{"reader": {fake.ProjectsInspect}})
	t.Cleanup(noRuns.Close)
	noRuns.SetProject("testing-shop", container(job, "clusterdeck.io/role", "backup", "cd.doco.job.execution_mode", "one_off"))
	if _, err := (&Client{URL: noRuns.URL, Key: "reader"}).Backups(context.Background(), "testing-shop"); !errors.Is(err, ErrForbidden) {
		t.Errorf("runs refused: %v, want that and not an empty list", err)
	}
}
