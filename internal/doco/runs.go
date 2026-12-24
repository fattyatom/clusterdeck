package doco

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"time"

	"github.com/fattyatom/clusterdeck/internal/platform"
)

// maxRuns covers everything doco-cd remembers: 50 runs for each of 4 triggers.
const maxRuns = 200

const cronField = `(?:[0-9*/,?#LW-]|\b[A-Za-z]{3}\b)+`

var (
	failedStack = regexp.MustCompile(`failed to deploy stack ([^\s:]+):`)
	// Cron fields, "@daily" and "@every 1h30m".
	schedulePattern = regexp.MustCompile(`^(?:@(?:yearly|annually|monthly|weekly|daily|midnight|hourly)|@every [0-9hmsuµn.]+|(?:(?:CRON_)?TZ=[A-Za-z_]+(?:/[A-Za-z_+-]+)* )?` + cronField + `(?: ` + cronField + `){4,5})$`)
	exitStatus      = regexp.MustCompile(`^exited \((\d+)\)$`)
)

// Run is one pass of doco-cd over a repository, not one deployment: Stacks names
// every stack the repository defines, also those the run left unchanged, and Ref
// is the branch. The commit of a stack is App.Revision. FailedStacks is taken
// from the message, the only place doco-cd names them; it is empty when the run
// failed before it reached a stack. Reason is this package's wording, not the
// message.
type Run struct {
	ID           string          `json:"id"`
	Trigger      string          `json:"trigger"`
	State        platform.Status `json:"state"`
	Status       string          `json:"-"`
	Repository   string          `json:"repository,omitempty"`
	Ref          string          `json:"ref,omitempty"`
	Stacks       []string        `json:"stacks"`
	FailedStacks []string        `json:"failedStacks"`
	Reason       string          `json:"reason,omitempty"`
	CreatedAt    time.Time       `json:"createdAt"`
	StartedAt    *time.Time      `json:"startedAt,omitempty"`
	FinishedAt   *time.Time      `json:"finishedAt,omitempty"`
}

const (
	JobRunning   = "running"
	JobSucceeded = "succeeded"
	JobFailed    = "failed"
	JobUnknown   = "unknown"
)

type Job struct {
	Name          string          `json:"name"`
	Stack         string          `json:"stack"`
	Schedule      string          `json:"schedule,omitempty"`
	ScheduleError string          `json:"scheduleError,omitempty"`
	Mode          string          `json:"mode,omitempty"`
	Enabled       bool            `json:"enabled"`
	Status        platform.Status `json:"status"`
	Result        string          `json:"-"`
	ExitCode      *int            `json:"-"`
	LastRunAt     *time.Time      `json:"lastRunAt,omitempty"`
	NextRunAt     *time.Time      `json:"nextRunAt,omitempty"`
	LastRun       *Run            `json:"lastRun,omitempty"`
}

type apiRun struct {
	JobID       string `json:"job_id"`
	Trigger     string `json:"trigger"`
	Status      string `json:"status"`
	Repository  string `json:"repository"`
	Revision    string `json:"revision"`
	Deployments []struct {
		Stack string `json:"stack"`
	} `json:"deployments"`
	Message    string     `json:"message"`
	CreatedAt  time.Time  `json:"created_at"`
	StartedAt  *time.Time `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at"`
}

func (r apiRun) run() Run {
	// doco-cd reports a webhook run that meets its own self-update as skipped, but
	// a poll as failed.
	if r.Status == "failed" && selfUpdate.MatchString(r.Message) {
		r.Status = "skipped"
	}
	out := Run{
		ID: r.JobID, Trigger: r.Trigger, State: toned(r.Status), Status: r.Status, Repository: name(r.Repository), Ref: name(r.Revision),
		Stacks: []string{}, FailedStacks: []string{}, Reason: reason(r.Status, r.Message),
		CreatedAt: r.CreatedAt, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt,
	}
	for _, d := range r.Deployments {
		if d.Stack != "" {
			out.Stacks = append(out.Stacks, d.Stack)
		}
	}
	if r.Status != "failed" {
		return out
	}
	for _, m := range failedStack.FindAllStringSubmatch(r.Message, -1) {
		if slices.Contains(out.Stacks, m[1]) && !slices.Contains(out.FailedStacks, m[1]) {
			out.FailedStacks = append(out.FailedStacks, m[1])
		}
	}
	slices.Sort(out.FailedStacks)
	return out
}

// Runs lists the runs doco-cd remembers, newest first. It forgets them all when
// it restarts.
func (c *Client) Runs(ctx context.Context) ([]Run, error) {
	runs, err := c.runs(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Run, 0, len(runs))
	for _, r := range runs {
		out = append(out, r.run())
	}
	return out, nil
}

func (c *Client) runs(ctx context.Context) ([]apiRun, error) {
	var runs []apiRun
	if err := c.get(ctx, "/runs?limit="+strconv.Itoa(maxRuns), &runs); err != nil {
		return nil, fmt.Errorf("list runs: %w", err)
	}
	return runs, nil
}

type apiJob struct {
	Name          string     `json:"name"`
	Stack         string     `json:"stack"`
	Schedule      string     `json:"schedule"`
	ScheduleError string     `json:"schedule_error"`
	ExecutionMode string     `json:"execution_mode"`
	Status        string     `json:"status"`
	Enabled       bool       `json:"enabled"`
	LastRunAt     *time.Time `json:"last_run_at"`
	NextRunAt     *time.Time `json:"next_run_at"`
	LastRun       *apiRun    `json:"last_run"`
}

func (j apiJob) job() Job {
	out := Job{
		Name: j.Name, Stack: j.Stack,
		Mode: j.ExecutionMode, Enabled: j.Enabled, LastRunAt: j.LastRunAt, NextRunAt: j.NextRunAt,
	}
	out.Schedule = keep(schedulePattern, j.Schedule)
	if j.ScheduleError != "" {
		out.ScheduleError = badSchedule
	}
	if m := exitStatus.FindStringSubmatch(j.Status); m != nil {
		if code, err := strconv.Atoi(m[1]); err == nil {
			out.ExitCode = &code
		}
	}
	if j.LastRun != nil {
		run := j.LastRun.run()
		out.LastRun = &run
	}
	out.Result = jobResult(j.Status, out.ExitCode, out.LastRun)
	out.Status = jobStatus(out.Result, out.ExitCode)
	return out
}

// jobResult never trusts a succeeded run: a restart-mode job is reported as
// succeeded once its container has started.
func jobResult(status string, exitCode *int, last *Run) string {
	switch {
	case status == "running", last != nil && (last.Status == "accepted" || last.Status == "running"):
		return JobRunning
	case last != nil && last.Status == "failed":
		return JobFailed
	case exitCode == nil:
		return JobUnknown
	case *exitCode != 0:
		return JobFailed
	}
	return JobSucceeded
}

// Jobs lists the scheduled jobs of every stack.
func (c *Client) Jobs(ctx context.Context) ([]Job, error) {
	var jobs []apiJob
	if err := c.get(ctx, "/jobs", &jobs); err != nil {
		return nil, fmt.Errorf("list jobs: %w", err)
	}
	out := make([]Job, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, j.job())
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Stack != out[j].Stack {
			return out[i].Stack < out[j].Stack
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}
