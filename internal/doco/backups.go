package doco

import (
	"context"
	"slices"
	"strings"
	"time"
)

const (
	// labelRole marks the scheduled job that backs its app up.
	labelRole  = "clusterdeck.io/role"
	roleBackup = "backup"
	modeOneOff = "one_off"

	// maxBackups stays below what a backup job usually keeps, so that an offered
	// backup is still there.
	maxBackups = 3
)

// Backup is a run of the backup job of an app that worked.
type Backup struct {
	Start time.Time
	End   time.Time
}

// Backups lists the last backups of an app that doco-cd remembers, newest first.
// Only a job in one_off mode counts: in any other, doco-cd reports success as
// soon as the container has started.
func (c *Client) Backups(ctx context.Context, stack string) ([]Backup, error) {
	own, err := c.containers(ctx, stack)
	if err != nil {
		return nil, err
	}
	jobs := map[string]bool{}
	for _, ctr := range own {
		if ctr.Labels[labelRole] == roleBackup && strings.TrimSpace(ctr.Labels[labelJobMode]) == modeOneOff {
			jobs["scheduled:"+ctr.Name] = true
		}
	}
	out := []Backup{}
	if len(jobs) == 0 {
		return out, nil
	}
	runs, err := c.runs(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range runs {
		if r.Trigger == triggerJob && r.Status == "succeeded" && jobs[r.Repository] && r.StartedAt != nil && r.FinishedAt != nil {
			out = append(out, Backup{Start: *r.StartedAt, End: *r.FinishedAt})
		}
	}
	slices.SortFunc(out, func(a, b Backup) int { return b.Start.Compare(a.Start) })
	return out[:min(len(out), maxBackups)], nil
}
