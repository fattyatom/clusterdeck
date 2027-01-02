package doco

import (
	"context"
	"errors"
	"slices"
	"sync"
)

const (
	maxReportRuns = 10

	triggerJob = "scheduled_job"
)

// Report is everything a page shows. A section doco-cd did not answer is nil, not
// empty, and Notices says why.
type Report struct {
	Notices []string    `json:"notices"`
	Apps    []AppReport `json:"apps"`
	Runs    []Run       `json:"runs"`
}

// AppReport adds the run in which the app's deployment last failed, unless a later
// run deployed it.
type AppReport struct {
	App
	FailedRun *Run `json:"failedRun,omitempty"`
	// DeployedRun is the newest run that ended with the app as git has it, as far as doco-cd remembers.
	DeployedRun *Run `json:"-"`
}

// Report reads apps and runs. Runs holds the newest run and the failed ones,
// because most of the others changed nothing.
func (c *Client) Report(ctx context.Context) (*Report, error) {
	if c.URL == "" || c.Key == "" {
		return nil, ErrNotConfigured
	}
	var (
		wg               sync.WaitGroup
		apps             []App
		runs             []Run
		appsErr, runsErr error
	)
	wg.Go(func() { apps, appsErr = c.Apps(ctx) })
	wg.Go(func() { runs, runsErr = c.Runs(ctx) })
	wg.Wait()

	runs = slices.DeleteFunc(runs, func(r Run) bool { return r.Trigger == triggerJob })
	out := &Report{Notices: notices(appsErr, runsErr)}
	if appsErr == nil {
		out.Apps = make([]AppReport, 0, len(apps))
		for _, a := range apps {
			out.Apps = append(out.Apps, AppReport{App: a, FailedRun: failedRun(a.Stack, runs), DeployedRun: deployedRun(a.Stack, runs)})
		}
	}
	if runsErr == nil {
		out.Runs = notable(runs)
	}
	return out, nil
}

// Deployed says that the run ended with the stack as git has it. A scheduled job
// names its stack too, but deploys nothing.
func (r Run) Deployed(stack string) bool {
	return r.Status == "succeeded" && r.Trigger != triggerJob && r.FinishedAt != nil && slices.Contains(r.Stacks, stack)
}

// failedRun expects runs newest first. A run that skipped the stack, is still going
// or failed elsewhere says nothing about it.
func failedRun(stack string, runs []Run) *Run {
	for i, r := range runs {
		if slices.Contains(r.FailedStacks, stack) {
			return &runs[i]
		}
		if r.Status == "succeeded" && slices.Contains(r.Stacks, stack) {
			return nil
		}
	}
	return nil
}

func deployedRun(stack string, runs []Run) *Run {
	if i := slices.IndexFunc(runs, func(r Run) bool { return r.Deployed(stack) }); i >= 0 {
		return &runs[i]
	}
	return nil
}

func notable(runs []Run) []Run {
	out := []Run{}
	for i, r := range runs {
		if len(out) < maxReportRuns && (i == 0 || r.Status == "failed") {
			out = append(out, r)
		}
	}
	return out
}

func notices(apps, runs error) []string {
	if apps != nil && runs != nil && !errors.Is(apps, ErrForbidden) && cause(apps) == cause(runs) {
		return []string{cause(apps)}
	}
	out := []string{}
	for _, s := range []struct {
		name string
		err  error
	}{{"Apps", apps}, {"Runs", runs}} {
		if s.err != nil {
			out = append(out, s.name+": "+s.err.Error())
		}
	}
	return out
}

func cause(err error) string {
	if inner := errors.Unwrap(err); inner != nil {
		return inner.Error()
	}
	return err.Error()
}
