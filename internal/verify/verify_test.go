package verify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/fattyatom/clusterdeck/internal/metrics"
)

const (
	k3sApp    = "apps/demo"
	dockerApp = "compose/demo"
	newPod    = "11111111-2222-3333-4444-555555555555"
	oldPod    = "66666666-7777-8888-9999-000000000000"
	proof     = "body CONTAINS 'run completed'"
)

var (
	sha      = strings.Repeat("a", 40)
	later    = strings.Repeat("b", 40)
	older    = strings.Repeat("c", 40)
	started  = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	rolled   = started.Add(time.Minute)
	soakEnd  = rolled.Add(15 * time.Minute)
	judgedAt = soakEnd.Add(IngestLag)
	overdue  = rolled.Add(QuietWindow)
	errDown  = errors.New("Post https://internal.example: connection refused")
)

type window struct{ start, end time.Time }

type fakeHealth struct {
	total, errors int64
	quietUntil    time.Time
	totalErr      error
	errorsErr     error
	steps         []metrics.MonitorStep
	stepsErr      error
	proofs        map[string]int64
	proofsErr     error
	before        map[string]int64
	beforeErr     error
	asked         map[string]window
	monitors      []string
	envs          []string
}

func (f *fakeHealth) note(filter string, start, end time.Time) {
	if f.asked == nil {
		f.asked = map[string]window{}
	}
	f.asked[filter] = window{start, end}
}

func (f *fakeHealth) CountLogs(_ context.Context, filter string, start, end time.Time) (int64, error) {
	f.note(filter, start, end)
	switch {
	case !end.After(f.quietUntil):
		return 0, nil
	case strings.Contains(filter, "k8s.pod.uid"):
		for pod, n := range f.before {
			if strings.Contains(filter, pod) {
				return n, f.beforeErr
			}
		}
		return 0, f.beforeErr
	case strings.Contains(filter, " AND ("):
		return f.errors, f.errorsErr
	}
	return f.total, f.totalErr
}

func (f *fakeHealth) CountLogsByPod(_ context.Context, filter string, start, end time.Time) (map[string]int64, error) {
	f.note(filter, start, end)
	return f.proofs, f.proofsErr
}

func (f *fakeHealth) MonitorSteps(_ context.Context, monitor, env string, start, end time.Time) ([]metrics.MonitorStep, error) {
	f.monitors = append(f.monitors, monitor)
	f.envs = append(f.envs, env)
	f.note(monitor, start, end)
	return f.steps, f.stepsErr
}

func steps(from, to time.Time, changes map[int]metrics.MonitorStatus) []metrics.MonitorStep {
	var out []metrics.MonitorStep
	for i, at := 0, from; at.Before(to); i, at = i+1, at.Add(time.Minute) {
		status, ok := changes[i]
		if !ok {
			status = metrics.MonitorUp
		}
		out = append(out, metrics.MonitorStep{Start: at, End: at.Add(time.Minute), Status: status})
	}
	return out
}

func shared(all []metrics.MonitorStep, from, to int) []metrics.MonitorStep {
	for i := from; i < to; i++ {
		all[i].Status, all[i].Shared = metrics.MonitorDown, true
	}
	return all
}

func healthy() *fakeHealth {
	return &fakeHealth{total: 50, steps: steps(rolled, soakEnd, nil), proofs: map[string]int64{newPod: 1}, before: map[string]int64{oldPod: 40}}
}

type fakePolicies struct {
	contract Contract
	err      error
	releases map[string]Contract
}

func (f fakePolicies) Policy(context.Context) (Policy, error) {
	return Policy{Apps: map[string]Contract{k3sApp: f.contract, dockerApp: f.contract}, Releases: f.releases}, f.err
}

type fakeCommits struct {
	in  bool
	err error
}

func (f fakeCommits) Contains(_ context.Context, commit, revision string) (bool, error) {
	return commit == revision || f.in, f.err
}

var mapped = Contract{Slug: "demo", Monitor: "{app}-{env}"}

func checker(h metrics.Health, c Contract) *Checker {
	return &Checker{Health: h, Policies: fakePolicies{contract: c}, Commits: fakeCommits{}}
}

func argo(sync, health, revision string) *Argo {
	return &Argo{Application: "demo-testing", Sync: sync, Health: health, Revision: revision}
}

func release() Release {
	return Release{App: k3sApp, Env: "testing", Revision: sha, StartedAt: started,
		Argo: argo("Synced", "Healthy", sha), Workloads: []Workload{{Name: "demo", Phase: PhaseComplete}}}
}

func soaking() Release {
	r := release()
	r.RolledOutAt = rolled
	return r
}

func workload(p Phase, problems ...string) []Workload {
	return []Workload{{Name: "ok", Phase: PhaseComplete}, {Name: "demo", Phase: p, Problems: problems}}
}

func expect(t *testing.T, got Result, want State, reason string) {
	t.Helper()
	if got.State != want || !strings.Contains(strings.Join(got.Reasons, "; "), reason) {
		t.Fatalf("state = %q, reasons = %q, want %q with %q\nsignals = %+v", got.State, got.Reasons, want, reason, got.Signals)
	}
	if (want == Failed || want == Unverifiable) != (len(got.Reasons) > 0) {
		t.Fatalf("%s with reasons %q: exactly the failed and unverifiable verdicts carry reasons", got.State, got.Reasons)
	}
}

func signal(t *testing.T, r Result, name string) Signal {
	t.Helper()
	for _, s := range r.Signals {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("no %q signal in %+v", name, r.Signals)
	return Signal{}
}

func TestRollout(t *testing.T) {
	early, late := started.Add(time.Minute), started.Add(DefaultDeadline)
	for _, tc := range []struct {
		name    string
		edit    func(*Release)
		commits fakeCommits
		now     time.Time
		want    State
		reason  string
	}{
		{name: "complete starts the soak", edit: func(r *Release) {}, now: early, want: Verifying},
		{name: "a later commit that contains the release counts", edit: func(r *Release) { r.Argo.Revision = later }, commits: fakeCommits{in: true}, now: early, want: Verifying},
		{name: "complete is still accepted after the deadline", edit: func(r *Release) {}, now: late.Add(time.Hour), want: Verifying},

		{name: "not synced yet", edit: func(r *Release) { r.Argo.Sync = "OutOfSync" }, now: early, want: RollingOut},
		{name: "still on the old commit", edit: func(r *Release) { r.Argo.Revision = older }, now: early, want: RollingOut},
		{name: "not healthy yet", edit: func(r *Release) { r.Argo.Health = "Progressing" }, now: early, want: RollingOut},
		{name: "workload progressing", edit: func(r *Release) { r.Workloads = workload(PhaseProgressing) }, now: early, want: RollingOut},
		{name: "unknown workload phase is not complete", edit: func(r *Release) { r.Workloads = workload("paused") }, now: early, want: RollingOut},

		{name: "not synced at the deadline", edit: func(r *Release) { r.Argo.Sync = "OutOfSync" }, now: late, want: Failed, reason: "OutOfSync"},
		{name: "old commit at the deadline", edit: func(r *Release) { r.Argo.Revision = older }, now: late, want: Failed, reason: "does not contain aaaaaaa"},
		{name: "not healthy at the deadline", edit: func(r *Release) { r.Argo.Health = "Progressing" }, now: late, want: Failed, reason: "Progressing"},
		{name: "workload progressing at the deadline", edit: func(r *Release) { r.Workloads = workload(PhaseProgressing) }, now: late, want: Failed, reason: "demo is progressing"},
		{name: "just before the deadline", edit: func(r *Release) { r.Workloads = workload(PhaseProgressing) }, now: late.Add(-time.Second), want: RollingOut},
		{name: "the release's own deadline wins", edit: func(r *Release) {
			r.Workloads, r.Deadline = workload(PhaseProgressing), 20*time.Minute
		}, now: late, want: RollingOut},

		{name: "a crash in the first minutes may recover", edit: func(r *Release) { r.Workloads = workload(PhaseFailed, "CrashLoopBackOff") }, now: early, want: RollingOut},
		{name: "a crash that lasts fails before the deadline", edit: func(r *Release) { r.Workloads = workload(PhaseFailed, "CrashLoopBackOff") }, now: started.Add(FailureGrace), want: Failed, reason: "CrashLoopBackOff"},
		{name: "a failure left by the previous release does not count", edit: func(r *Release) {
			r.Argo.Revision, r.Argo.Health, r.Workloads = older, "Degraded", workload(PhaseFailed, "ImagePullBackOff")
		}, now: started.Add(FailureGrace), want: RollingOut},

		{name: "no answer from Argo CD keeps waiting", edit: func(r *Release) { r.Argo = nil }, now: early, want: RollingOut},
		{name: "no answer from Argo CD at the deadline", edit: func(r *Release) { r.Argo = nil }, now: late, want: Unverifiable, reason: "Argo CD gave no answer"},
		{name: "commit comparison fails at the deadline", edit: func(r *Release) { r.Argo.Revision = later }, commits: fakeCommits{err: errDown}, now: late, want: Unverifiable, reason: "could not tell"},
		{name: "a missing start time is never a failure", edit: func(r *Release) { r.StartedAt, r.Workloads = time.Time{}, workload(PhaseFailed) }, now: late, want: Unverifiable, reason: "start time"},

		{name: "docker needs no Argo CD", edit: func(r *Release) { r.App, r.Compose, r.Argo = dockerApp, true, nil }, now: early, want: Verifying},
		{name: "docker without containers at the deadline", edit: func(r *Release) { r.App, r.Compose, r.Argo, r.Workloads = dockerApp, true, nil, nil }, now: late, want: Unverifiable, reason: "no containers"},
		{name: "docker trouble is timed by who reports it", edit: func(r *Release) {
			r.App, r.Compose, r.Argo, r.Workloads = dockerApp, true, nil, workload(PhaseProgressing)
		}, now: late, want: RollingOut},
		{name: "a k3s app may have only CronJobs", edit: func(r *Release) { r.Workloads = nil }, now: early, want: Verifying},
		{name: "unknown environment", edit: func(r *Release) { r.Env = "staging' OR 'a'='a" }, now: early, want: Unverifiable, reason: "environment"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := release()
			tc.edit(&r)
			c := checker(healthy(), mapped)
			c.Commits = tc.commits
			got := c.Check(context.Background(), r, tc.now)
			expect(t, got, tc.want, tc.reason)
			if tc.want == Verifying {
				if !got.RolledOutAt.Equal(tc.now) || !got.SoakEndsAt.Equal(tc.now.Add(15*time.Minute)) {
					t.Fatalf("rolled out %v, soak ends %v, want the soak to start at %v", got.RolledOutAt, got.SoakEndsAt, tc.now)
				}
			} else if !got.RolledOutAt.IsZero() {
				t.Fatalf("rolled out at %v before the rollout finished", got.RolledOutAt)
			}
		})
	}
}

func TestSoak(t *testing.T) {
	mid := rolled.Add(5 * time.Minute)
	for _, tc := range []struct {
		name     string
		health   func(*fakeHealth)
		release  func(*Release)
		contract *Contract
		now      time.Time
		want     State
		reason   string
	}{
		{name: "clean but not over", now: mid, want: Verifying},
		{name: "over but the last samples may still arrive", now: judgedAt.Add(-time.Second), want: Verifying},
		{name: "clean", now: judgedAt, want: Good},
		{name: "clean, checked hours later", now: judgedAt.Add(5 * time.Hour), want: Good},

		{name: "error lines fail at once", health: func(h *fakeHealth) { h.errors = 3 }, now: mid, want: Failed, reason: "3 error log lines"},
		{name: "monitor down fails at once", health: func(h *fakeHealth) {
			h.steps = steps(rolled, mid, map[int]metrics.MonitorStatus{3: metrics.MonitorDown})
		}, now: mid, want: Failed, reason: "demo-testing"},
		{name: "pending counts as down", health: func(h *fakeHealth) {
			h.steps = steps(rolled, soakEnd, map[int]metrics.MonitorStatus{9: metrics.MonitorPending})
		}, now: judgedAt, want: Failed, reason: "1 step"},
		{name: "a down state left over from the rollout does not count", health: func(h *fakeHealth) {
			h.steps = steps(rolled, soakEnd, map[int]metrics.MonitorStatus{0: metrics.MonitorDown, 1: metrics.MonitorPending})
		}, now: judgedAt, want: Good},
		{name: "maintenance inside the soak is not a fault", health: func(h *fakeHealth) {
			h.steps = steps(rolled, soakEnd, map[int]metrics.MonitorStatus{7: metrics.MonitorMaintenance})
		}, now: judgedAt, want: Good},
		{name: "ending in maintenance is not up", health: func(h *fakeHealth) {
			h.steps = steps(rolled, soakEnd, map[int]metrics.MonitorStatus{14: metrics.MonitorMaintenance})
		}, now: overdue, want: Unverifiable, reason: "maintenance"},
		{name: "a minute when every monitor was down is not this app's fault", health: func(h *fakeHealth) {
			h.steps = shared(steps(rolled, soakEnd, nil), 9, 10)
		}, now: judgedAt, want: Good},
		{name: "a minute when every monitor was down does not fail the release early", health: func(h *fakeHealth) {
			h.steps = shared(steps(rolled, mid, nil), 4, 5)
		}, now: mid, want: Verifying},
		{name: "the app's own outage still counts beside a shared one", health: func(h *fakeHealth) {
			h.steps = shared(steps(rolled, soakEnd, map[int]metrics.MonitorStatus{11: metrics.MonitorDown}), 9, 10)
		}, now: judgedAt, want: Failed, reason: "down for 1 step"},
		{name: "every monitor down at the end proves nothing", health: func(h *fakeHealth) {
			h.steps = shared(steps(rolled, soakEnd, nil), 14, 15)
		}, now: overdue, want: Unverifiable, reason: "every monitor was down at the end"},
		{name: "every monitor down for half the soak still leaves half to judge", health: func(h *fakeHealth) {
			h.steps = shared(steps(rolled, soakEnd.Add(-time.Minute), nil), 3, 9)
		}, now: overdue, want: Good},
		{name: "every monitor down for most of the soak proves nothing", health: func(h *fakeHealth) {
			h.steps = shared(steps(rolled, soakEnd, nil), 3, 10)
		}, now: overdue, want: Unverifiable, reason: "every monitor was down for 7 of 13"},
		{name: "samples that stop early prove nothing", health: func(h *fakeHealth) { h.steps = steps(rolled, mid, nil) }, now: overdue, want: Unverifiable, reason: "stopped"},

		{name: "workload crashes in the soak", release: func(r *Release) { r.Workloads = workload(PhaseFailed, "CrashLoopBackOff") }, now: mid, want: Failed, reason: "CrashLoopBackOff"},
		{name: "Argo CD degraded in the soak", release: func(r *Release) { r.Argo.Health = "Degraded" }, now: mid, want: Failed, reason: "Degraded"},
		{name: "Argo CD missing in the soak", release: func(r *Release) { r.Argo.Health = "Missing" }, now: mid, want: Failed, reason: "Missing"},
		{name: "a pod moving node may finish", release: func(r *Release) { r.Workloads = workload(PhaseProgressing) }, now: judgedAt, want: Verifying},
		{name: "still not ready long after the soak", release: func(r *Release) { r.Workloads = workload(PhaseProgressing) }, now: overdue, want: Failed, reason: "demo is progressing"},
		{name: "still not healthy long after the soak", release: func(r *Release) { r.Argo.Health = "Progressing" }, now: overdue, want: Failed, reason: "Progressing"},
		{name: "a newer commit waiting to sync is not this release's fault", release: func(r *Release) { r.Argo.Sync = "OutOfSync" }, now: overdue, want: Unverifiable, reason: "OutOfSync"},
		{name: "Argo CD silent after the soak", release: func(r *Release) { r.Argo = nil }, now: overdue, want: Unverifiable, reason: "no answer"},

		{name: "a workload has less time to recover than a missing answer", release: func(r *Release) { r.Workloads = workload(PhaseProgressing) }, now: soakEnd.Add(AnswerGrace), want: Failed, reason: "demo is progressing"},
		{name: "an unmapped app is not waited for", contract: &Contract{}, now: soakEnd.Add(AnswerGrace), want: Unverifiable, reason: "no health mapping"},
		{name: "an app that logs hourly gets time to log", health: func(h *fakeHealth) { h.total = 0 }, now: overdue.Add(-time.Second), want: Verifying},
		{name: "no log lines at all is no answer", health: func(h *fakeHealth) { h.total = 0 }, now: overdue, want: Unverifiable, reason: "no log lines"},
		{name: "log total unavailable", health: func(h *fakeHealth) { h.totalErr = errDown }, now: overdue, want: Unverifiable, reason: "SigNoz gave no answer"},
		{name: "error count unavailable", health: func(h *fakeHealth) { h.errorsErr = errDown }, now: overdue, want: Unverifiable, reason: "SigNoz gave no answer"},
		{name: "monitor unavailable", health: func(h *fakeHealth) { h.stepsErr = errDown }, now: overdue, want: Unverifiable, reason: "Uptime Kuma gave no answer"},
		{name: "an outage at the end of the soak gets time to clear", health: func(h *fakeHealth) { h.stepsErr = errDown }, now: overdue.Add(-time.Second), want: Verifying},
		{name: "a fault outweighs a missing answer", health: func(h *fakeHealth) { h.stepsErr, h.errors = errDown, 1 }, now: overdue, want: Failed, reason: "1 error log line"},

		{name: "unmapped app", contract: &Contract{}, now: overdue, want: Unverifiable, reason: "no health mapping"},
		{name: "manual app", contract: &Contract{Manual: "routes only"}, now: overdue, want: Unverifiable, reason: "routes only"},
		{name: "unmapped app that crashes", contract: &Contract{}, release: func(r *Release) { r.Workloads = workload(PhaseFailed, "OOM") }, now: mid, want: Failed, reason: "OOM"},
		{name: "broken monitor template", contract: &Contract{Slug: "demo", Monitor: "fixed"}, now: overdue, want: Unverifiable, reason: "monitor"},
		{name: "no monitor mapped", contract: &Contract{Slug: "demo"}, health: func(h *fakeHealth) { h.stepsErr = errDown }, now: judgedAt, want: Good},

		{name: "own soak window", release: func(r *Release) { r.Soak = time.Hour }, now: judgedAt, want: Verifying},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, r, c := healthy(), soaking(), mapped
			if tc.health != nil {
				tc.health(h)
			}
			if tc.release != nil {
				tc.release(&r)
			}
			if tc.contract != nil {
				c = *tc.contract
			}
			got := checker(h, c).Check(context.Background(), r, tc.now)
			expect(t, got, tc.want, tc.reason)
			if !got.RolledOutAt.Equal(rolled) {
				t.Fatalf("rolled out at %v, want the recorded %v", got.RolledOutAt, rolled)
			}
		})
	}
}

func TestProductionSoaksTwiceAsLongUnderItsOwnNames(t *testing.T) {
	r := soaking()
	r.Env = "production"
	h := healthy()
	h.steps = steps(rolled, rolled.Add(30*time.Minute), nil)
	c := checker(h, mapped)
	expect(t, c.Check(context.Background(), r, judgedAt), Verifying, "")
	expect(t, c.Check(context.Background(), r, rolled.Add(31*time.Minute)), Good, "")
	if h.monitors[0] != "demo" {
		t.Fatalf("monitor = %q, want the production name", h.monitors[0])
	}
	if h.envs[0] != "production" {
		t.Fatalf("compared with the monitors of %q, want production", h.envs[0])
	}
	if _, ok := h.asked["service.name = 'demo' AND deployment.environment = 'production'"]; !ok {
		t.Fatalf("asked %v", h.asked)
	}
}

func TestSoakLooksOnlyAtTheSoakWindow(t *testing.T) {
	h := healthy()
	c := mapped
	c.Slug = `de'mo`
	checker(h, c).Check(context.Background(), soaking(), judgedAt.Add(time.Hour))
	scope := `service.name = 'de\'mo' AND deployment.environment = 'testing'`
	for filter, want := range map[string]window{
		scope: {rolled, soakEnd},
		scope + " AND (" + DefaultErrorFilter + ")": {rolled, soakEnd},
		"demo-testing": {rolled.Add(MonitorSettle), soakEnd},
	} {
		if got, ok := h.asked[filter]; !ok || got != want {
			t.Errorf("%s: asked %v (%v), want %v", filter, got, ok, want)
		}
	}

	c.ErrorFilter = "body CONTAINS 'boom'"
	checker(h, c).Check(context.Background(), soaking(), judgedAt)
	if _, ok := h.asked[scope+" AND (body CONTAINS 'boom')"]; !ok {
		t.Errorf("the app's own error filter was not used: %v", h.asked)
	}
}

func TestAQuietAppIsJudgedOnItsFirstLinesAfterTheSoak(t *testing.T) {
	h := healthy()
	h.quietUntil = soakEnd.Add(30 * time.Minute)
	c := checker(h, mapped)
	expect(t, c.Check(context.Background(), soaking(), h.quietUntil), Verifying, "")
	expect(t, c.Check(context.Background(), soaking(), h.quietUntil.Add(time.Minute)), Good, "")
	h.errors = 1
	expect(t, c.Check(context.Background(), soaking(), h.quietUntil.Add(time.Minute)), Failed, "1 error log line")
	expect(t, c.Check(context.Background(), soaking(), overdue.Add(24*time.Hour)), Failed, "1 error log line")
	scope := "service.name = 'demo' AND deployment.environment = 'testing'"
	if got, want := h.asked[scope], (window{rolled, overdue}); got != want {
		t.Fatalf("asked %v, want %v", got, want)
	}
}

func TestTolerancesAreHonoured(t *testing.T) {
	h := healthy()
	h.errors = 2
	h.steps = steps(rolled, soakEnd, map[int]metrics.MonitorStatus{5: metrics.MonitorDown})
	c := checker(h, mapped)
	c.MaxErrorLines, c.MaxDownSteps = 2, 1
	expect(t, c.Check(context.Background(), soaking(), judgedAt), Good, "")

	h.steps = steps(rolled, soakEnd, map[int]metrics.MonitorStatus{14: metrics.MonitorDown})
	expect(t, c.Check(context.Background(), soaking(), judgedAt), Failed, "down at the end")
}

func TestAnIgnoredOutageIsNamed(t *testing.T) {
	h := healthy()
	h.steps = shared(steps(rolled, soakEnd, nil), 9, 10)
	got := signal(t, checker(h, mapped).Check(context.Background(), soaking(), judgedAt), "monitor")
	if want := "Uptime Kuma demo-testing up, ignoring 1 step(s) when every monitor was down"; got.State != SignalOK || got.Detail != want {
		t.Fatalf("monitor = %+v, want %q", got, want)
	}
}

func TestMissingBackendsAreNeverGood(t *testing.T) {
	for name, tc := range map[string]struct {
		edit   func(*Checker)
		reason string
	}{
		"no metrics backend": {func(c *Checker) { c.Health = nil }, "SigNoz is not configured"},
		"no policy source":   {func(c *Checker) { c.Policies = nil }, "policy.json"},
		"policy unreadable":  {func(c *Checker) { c.Policies = fakePolicies{err: errDown} }, "policy.json"},
	} {
		c := checker(healthy(), mapped)
		tc.edit(c)
		t.Run(name, func(t *testing.T) {
			expect(t, c.Check(context.Background(), soaking(), overdue), Unverifiable, tc.reason)
		})
	}
	r := release()
	r.Argo.Revision = later
	c := checker(healthy(), mapped)
	c.Commits = nil
	expect(t, c.Check(context.Background(), r, started.Add(DefaultDeadline)), Unverifiable, "could not tell")
}

func TestRunProof(t *testing.T) {
	jobs := Contract{Slug: "demo", ErrorFilter: "body CONTAINS 'FAILED'", RunProof: proof}
	nextRun, gaveUp := rolled.Add(20*time.Hour), rolled.Add(ProofWindow)
	for _, tc := range []struct {
		name   string
		health func(*fakeHealth)
		now    time.Time
		want   State
		reason string
	}{
		{name: "a run on a new pod, still soaking", now: rolled.Add(5 * time.Minute), want: Verifying},
		{name: "a run on a new pod", now: judgedAt, want: Good},
		{name: "quiet logs do not matter", health: func(h *fakeHealth) { h.total = 0 }, now: judgedAt, want: Good},
		{name: "a new pod among old ones", health: func(h *fakeHealth) { h.proofs = map[string]int64{oldPod: 1, newPod: 1} }, now: judgedAt, want: Good},
		{name: "waits past the soak for the next run", health: func(h *fakeHealth) { h.proofs = nil }, now: nextRun, want: Verifying},
		{name: "no run in time", health: func(h *fakeHealth) { h.proofs = nil }, now: gaveUp, want: Unverifiable, reason: "no successful run"},
		{name: "a zero count is not a run", health: func(h *fakeHealth) { h.proofs = map[string]int64{newPod: 0} }, now: gaveUp, want: Unverifiable, reason: "no successful run"},
		{name: "only the old version ran", health: func(h *fakeHealth) { h.proofs = map[string]int64{oldPod: 1} }, now: gaveUp, want: Unverifiable, reason: "before the rollout"},
		{name: "a failed run", health: func(h *fakeHealth) { h.errors = 1 }, now: nextRun, want: Failed, reason: "1 error log line"},
		{name: "runs unavailable for a while", health: func(h *fakeHealth) { h.proofsErr = errDown }, now: nextRun, want: Verifying},
		{name: "runs unavailable", health: func(h *fakeHealth) { h.proofsErr = errDown }, now: gaveUp, want: Unverifiable, reason: "SigNoz gave no answer"},
		{name: "pod history unavailable", health: func(h *fakeHealth) { h.beforeErr = errDown }, now: gaveUp, want: Unverifiable, reason: "SigNoz gave no answer"},
		{name: "errors unavailable", health: func(h *fakeHealth) { h.errorsErr = errDown }, now: gaveUp, want: Unverifiable, reason: "SigNoz gave no answer"},
		{name: "not a pod id", health: func(h *fakeHealth) { h.proofs = map[string]int64{"x' OR '1'='1": 5} }, now: gaveUp, want: Unverifiable, reason: "no successful run"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := healthy()
			if tc.health != nil {
				tc.health(h)
			}
			expect(t, checker(h, jobs).Check(context.Background(), soaking(), tc.now), tc.want, tc.reason)
			for filter := range h.asked {
				if strings.Contains(filter, "'1'='1") {
					t.Fatalf("an unchecked pod id reached the query %q", filter)
				}
			}
		})
	}

	h := healthy()
	checker(h, jobs).Check(context.Background(), soaking(), nextRun)
	scope := "service.name = 'demo' AND deployment.environment = 'testing' AND "
	for filter, want := range map[string]window{
		scope + "(body CONTAINS 'FAILED')":       {rolled, nextRun},
		scope + "(" + proof + ")":                {rolled, nextRun},
		scope + "k8s.pod.uid = '" + newPod + "'": {started.Add(-ProofLookback), started},
	} {
		if got, ok := h.asked[filter]; !ok || got != want {
			t.Errorf("%s: asked %v (%v), want %v", filter, got, ok, want)
		}
	}
}

func TestRunProofWithoutAStartTimeLooksBackFromTheRollout(t *testing.T) {
	h, r := healthy(), soaking()
	r.StartedAt = time.Time{}
	checker(h, Contract{Slug: "demo", RunProof: proof}).Check(context.Background(), r, judgedAt)
	filter := "service.name = 'demo' AND deployment.environment = 'testing' AND k8s.pod.uid = '" + newPod + "'"
	if got, want := h.asked[filter], (window{rolled.Add(-ProofLookback), rolled}); got != want {
		t.Fatalf("asked %v, want %v", got, want)
	}
}

func TestResultShowsEachSignalAndHidesBackendErrors(t *testing.T) {
	h := healthy()
	h.stepsErr = fmt.Errorf("%w: %w", metrics.ErrNoAnswer, errDown)
	got := checker(h, mapped).Check(context.Background(), soaking(), rolled.Add(5*time.Minute))
	expect(t, got, Verifying, "")
	for name, want := range map[string]SignalState{"rollout": SignalOK, "errors": SignalOK, "monitor": SignalUnknown} {
		if s := signal(t, got, name); s.State != want || s.Detail == "" {
			t.Errorf("%s = %+v, want %s", name, s, want)
		}
	}
	if !errors.Is(got.Err, errDown) {
		t.Errorf("Err = %v, want the backend error for the log", got.Err)
	}
	raw, err := json.Marshal(got)
	if err != nil || strings.Contains(string(raw), "internal.example") {
		t.Errorf("json = %s, %v: internal hostnames must stay out of the UI", raw, err)
	}

	got = checker(healthy(), mapped).Check(context.Background(), soaking(), rolled.Add(time.Minute))
	if s := signal(t, got, "monitor"); s.State != SignalWaiting {
		t.Errorf("monitor just after the rollout = %+v, want waiting", s)
	}
}

func TestTheFirstCheckOfASoakAsksForNoEmptyWindow(t *testing.T) {
	h := healthy()
	c := mapped
	c.RunProof = proof
	got := checker(h, c).Check(context.Background(), release(), rolled)
	expect(t, got, Verifying, "")
	if len(h.asked) != 0 {
		t.Fatalf("asked %v for a window that has not started", h.asked)
	}
	for _, name := range []string{"errors", "monitor", "run"} {
		if s := signal(t, got, name); s.State != SignalWaiting {
			t.Errorf("%s = %+v, want waiting", name, s)
		}
	}
}

func ruled(h metrics.Health, rule Contract) *Checker {
	c := checker(h, Contract{Manual: "a person promotes it"})
	c.Policies = fakePolicies{contract: Contract{Manual: "a person promotes it"}, releases: map[string]Contract{k3sApp: rule}}
	return c
}

func names(r Result) string {
	var out []string
	for _, s := range r.Signals {
		out = append(out, s.Name)
	}
	return strings.Join(out, " ")
}

func TestAReleaseRuleSaysWhatIsChecked(t *testing.T) {
	down := func() *fakeHealth {
		h := healthy()
		h.steps = steps(rolled, soakEnd, map[int]metrics.MonitorStatus{5: metrics.MonitorDown})
		return h
	}
	silent := healthy()
	silent.total, silent.errors = 0, 9
	broken := soaking()
	broken.Workloads = workload(PhaseFailed, "CrashLoopBackOff")
	noRun := healthy()
	noRun.proofs = nil
	noisy := healthy()
	noisy.errors = 3
	for name, tc := range map[string]struct {
		health  metrics.Health
		rule    Contract
		release Release
		at      time.Time
		want    State
		reason  string
		signals string
	}{
		"up, and silent in the logs":            {silent, Contract{Monitor: "{app}-{env}"}, soaking(), judgedAt, Good, "", "rollout monitor"},
		"still watched":                         {silent, Contract{Monitor: "{app}-{env}"}, soaking(), soakEnd, Verifying, "", "rollout monitor"},
		"down":                                  {down(), Contract{Monitor: "{app}-{env}"}, soaking(), judgedAt, Failed, "was down", "rollout monitor"},
		"rollout only":                          {nil, Contract{}, soaking(), judgedAt, Good, "", "rollout"},
		"rollout only, broken":                  {nil, Contract{}, broken, judgedAt, Failed, "CrashLoopBackOff", "rollout"},
		"monitor without SigNoz":                {nil, Contract{Monitor: "{app}-{env}"}, soaking(), overdue, Unverifiable, "SigNoz is not configured", "rollout monitor"},
		"a run is enough":                       {noisy, Contract{Slug: "demo", RunProof: proof}, soaking(), judgedAt, Good, "", "rollout run"},
		"no run yet":                            {noRun, Contract{Slug: "demo", RunProof: proof}, soaking(), judgedAt, Verifying, "", "rollout run"},
		"a run, and its own error filter":       {noisy, Contract{Slug: "demo", RunProof: proof, ErrorFilter: "body CONTAINS 'FAILED'"}, soaking(), judgedAt, Failed, "3 error log lines", "rollout errors run"},
		"only a slug, so the usual error check": {noisy, Contract{Slug: "demo"}, soaking(), judgedAt, Failed, "3 error log lines", "rollout errors"},
		"only an error filter":                  {healthy(), Contract{Slug: "demo", ErrorFilter: "body CONTAINS 'FAILED'"}, soaking(), judgedAt, Good, "", "rollout errors"},
	} {
		t.Run(name, func(t *testing.T) {
			got := ruled(tc.health, tc.rule).Check(context.Background(), tc.release, tc.at)
			expect(t, got, tc.want, tc.reason)
			if names(got) != tc.signals {
				t.Fatalf("signals = %q, want %q", names(got), tc.signals)
			}
		})
	}
}

func TestTheFirstCheckUnderAReleaseRuleAsksOnlyForWhatItNames(t *testing.T) {
	h := healthy()
	got := ruled(h, Contract{Slug: "demo", RunProof: proof}).Check(context.Background(), soaking(), rolled)
	expect(t, got, Verifying, "")
	if names(got) != "rollout run" || len(h.asked) != 0 {
		t.Fatalf("signals = %q, asked = %v", names(got), h.asked)
	}
}

func TestAReleaseRuleWithOnlyASlugAwaitsErrorLinesFromTheStart(t *testing.T) {
	got := ruled(healthy(), Contract{Slug: "demo"}).Check(context.Background(), soaking(), rolled)
	expect(t, got, Verifying, "")
	if names(got) != "rollout errors" {
		t.Fatalf("signals = %q", names(got))
	}
}

func TestAnAppThatRunsNothingHasNothingToCheck(t *testing.T) {
	inert := []string{"rbac.authorization.k8s.io/ClusterRole", "/ResourceQuota"}
	for name, tc := range map[string]struct {
		change func(*Release)
		want   State
	}{
		"only settings":                 {func(r *Release) { r.Kinds = inert }, NothingToCheck},
		"only Argo CD applications":     {func(r *Release) { r.Kinds = []string{"argoproj.io/Application", "argoproj.io/AppProject"} }, NothingToCheck},
		"kinds not known":               {func(r *Release) { r.Kinds = nil }, Verifying},
		"one kind that can break":       {func(r *Release) { r.Kinds = append([]string{"traefik.io/IngressRoute"}, inert...) }, Verifying},
		"a kind of the same name":       {func(r *Release) { r.Kinds = []string{"example.com/ClusterRole"} }, Verifying},
		"a webhook":                     {func(r *Release) { r.Kinds = []string{"admissionregistration.k8s.io/ValidatingWebhookConfiguration"} }, Verifying},
		"a workload nobody listed":      {func(r *Release) { r.Kinds = inert; r.Workloads = workload(PhaseComplete) }, Verifying},
		"only settings, not synced yet": {func(r *Release) { r.Kinds = inert; r.Argo.Sync = "OutOfSync" }, RollingOut},
	} {
		t.Run(name, func(t *testing.T) {
			r := release()
			r.Workloads = nil
			tc.change(&r)
			h := healthy()
			got := checker(h, mapped).Check(context.Background(), r, rolled)
			expect(t, got, tc.want, "")
			if tc.want == NothingToCheck && (len(h.asked) != 0 || !got.RolledOutAt.Equal(rolled) || signal(t, got, "rollout").State != SignalOK) {
				t.Fatalf("result = %+v, asked = %v", got, h.asked)
			}
		})
	}
}

func TestAParkedAppIsNotCalledUnverifiable(t *testing.T) {
	parked := func(idle ...bool) Release {
		r := soaking()
		r.Workloads = nil
		for _, i := range idle {
			r.Workloads = append(r.Workloads, Workload{Name: "deployment/w", Phase: PhaseComplete, Idle: i})
		}
		r.Managed = len(idle)
		return r
	}
	with := func(change func(*Release)) Release {
		r := parked(true)
		change(&r)
		return r
	}
	silent := func() *fakeHealth { return &fakeHealth{} }
	down := silent()
	down.steps = steps(rolled, soakEnd, map[int]metrics.MonitorStatus{5: metrics.MonitorDown})
	manual := Contract{Manual: "parked"}
	for name, tc := range map[string]struct {
		health   *fakeHealth
		contract Contract
		release  Release
		at       time.Time
		want     State
		reason   string
	}{
		"all scaled to zero, no rule":      {silent(), manual, parked(true, true), judgedAt, Parked, ""},
		"all scaled to zero, silent":       {silent(), mapped, parked(true), judgedAt, Parked, ""},
		"never while it is still watched":  {silent(), mapped, parked(true), judgedAt.Add(-time.Second), Verifying, ""},
		"one still runs":                   {silent(), manual, parked(true, false), overdue, Unverifiable, "parked"},
		"no workloads known":               {silent(), manual, parked(), overdue, Unverifiable, "parked"},
		"scaled to zero by mistake":        {down, mapped, parked(true), judgedAt, Failed, "was down"},
		"never checks passed without pods": {healthy(), mapped, parked(true), judgedAt, Parked, ""},
		"something else still settles":     {silent(), mapped, with(func(r *Release) { r.Argo.Health = "Progressing" }), judgedAt, Verifying, ""},
		"something else never settled":     {silent(), mapped, with(func(r *Release) { r.Argo.Health = "Progressing" }), overdue, Failed, "Progressing"},
		"scaled by hand":                   {silent(), manual, with(func(r *Release) { r.Argo.Sync = "OutOfSync" }), overdue, Unverifiable, "OutOfSync"},
		"a run is still awaited":           {&fakeHealth{total: 5}, Contract{Slug: "demo", RunProof: proof}, parked(true), judgedAt, Verifying, ""},
		"one in a namespace nobody read":   {silent(), manual, with(func(r *Release) { r.Managed = 2 }), overdue, Unverifiable, "parked"},
		"more read than Argo CD lists":     {silent(), manual, with(func(r *Release) { r.Managed = 0 }), judgedAt, Parked, ""},
		"only jobs, suspended":             {silent(), manual, with(func(r *Release) { r.Workloads[0].Name = "cronjob/w" }), overdue, Unverifiable, "parked"},
		"a daemon set runs":                {silent(), manual, with(func(r *Release) { r.Kinds = []string{"apps/DaemonSet"} }), overdue, Unverifiable, "parked"},
	} {
		t.Run(name, func(t *testing.T) {
			got := checker(tc.health, tc.contract).Check(context.Background(), tc.release, tc.at)
			expect(t, got, tc.want, tc.reason)
			if tc.want == Parked && !strings.Contains(signal(t, got, "parked").Detail, "scaled to zero") {
				t.Fatalf("signals = %+v", got.Signals)
			}
		})
	}
}

func TestACompleteRolloutOfNothingIsNotAPass(t *testing.T) {
	r := soaking()
	r.Kinds, r.Managed = []string{"apps/Deployment", "batch/CronJob"}, 2
	r.Workloads = []Workload{{Name: "deployment/web", Phase: PhaseComplete, Idle: true}, {Name: "cronjob/backup", Phase: PhaseComplete, Idle: true}}
	got := ruled(nil, Contract{}).Check(context.Background(), r, judgedAt)
	if expect(t, got, Parked, ""); names(got) != "rollout parked" {
		t.Fatalf("signals = %q", names(got))
	}
	r.Workloads[1].Idle = false
	expect(t, ruled(nil, Contract{}).Check(context.Background(), r, judgedAt), Good, "")
}

func TestWhatRunsNothingThatWasReadIsNeverAPassByRolloutAlone(t *testing.T) {
	idle := func(name string) []Workload { return []Workload{{Name: name, Phase: PhaseComplete, Idle: true}} }
	for name, change := range map[string]func(*Release){
		"another namespace was not read": func(r *Release) { r.Workloads, r.Managed = idle("deployment/web"), 2 },
		"only a suspended job":           func(r *Release) { r.Workloads, r.Managed = idle("cronjob/backup"), 1 },
	} {
		r := soaking()
		change(&r)
		c := ruled(nil, Contract{})
		if got := c.Check(context.Background(), r, judgedAt); got.State != Verifying {
			t.Errorf("%s: %s after the soak, want it still open", name, got.State)
		}
		expect(t, c.Check(context.Background(), r, overdue), Unverifiable, "scaled to zero")
		up := ruled(healthy(), Contract{Monitor: "{app}-{env}"})
		expect(t, up.Check(context.Background(), r, judgedAt), Good, "")
	}
}

func TestADaemonSetThatRolledOutIsEnoughBesideAnIdleDeployment(t *testing.T) {
	r := soaking()
	r.Workloads, r.Managed, r.Kinds = []Workload{{Name: "deployment/web", Phase: PhaseComplete, Idle: true}}, 1, []string{"apps/DaemonSet"}
	expect(t, ruled(nil, Contract{}).Check(context.Background(), r, judgedAt), Good, "")
}

func TestConfigurationAloneIsConfigOnlyAndNeverAPass(t *testing.T) {
	config := func(change func(*Release)) Release {
		r := soaking()
		r.Workloads, r.Managed, r.Kinds = nil, 0, []string{"/Service", "example.com/Route"}
		if change != nil {
			change(&r)
		}
		return r
	}
	kind := func(k string) Release { return config(func(r *Release) { r.Kinds = append(r.Kinds, k) }) }
	for name, tc := range map[string]struct {
		release Release
		at      time.Time
		want    State
		reason  string
	}{
		"after the watch":              {config(nil), judgedAt, ConfigOnly, ""},
		"never while it is watched":    {config(nil), judgedAt.Add(-time.Second), Verifying, ""},
		"it broke during the watch":    {config(func(r *Release) { r.Argo.Health = "Degraded" }), judgedAt, Failed, "Degraded"},
		"it has not settled":           {config(func(r *Release) { r.Argo.Health = "Progressing" }), judgedAt, Verifying, ""},
		"changed by hand":              {config(func(r *Release) { r.Argo.Sync = "OutOfSync" }), overdue, Unverifiable, "OutOfSync"},
		"Argo CD is silent":            {config(func(r *Release) { r.Argo = nil }), overdue, Unverifiable, "no answer"},
		"its parts are not known":      {config(func(r *Release) { r.Kinds = nil }), overdue, Unverifiable, "what it consists of"},
		"a workload was read":          {config(func(r *Release) { r.Workloads = workload(PhaseComplete) }), overdue, Unverifiable, "runs a program"},
		"a workload was not read":      {config(func(r *Release) { r.Managed = 1 }), overdue, Unverifiable, "runs a program"},
		"it has a daemon set":          {kind("apps/DaemonSet"), overdue, Unverifiable, "runs a program"},
		"it has a job":                 {kind("batch/Job"), overdue, Unverifiable, "runs a program"},
		"it has a pod":                 {kind("/Pod"), overdue, Unverifiable, "runs a program"},
		"it has a replica set":         {kind("apps/ReplicaSet"), overdue, Unverifiable, "runs a program"},
		"it has a progressive rollout": {kind("argoproj.io/Rollout"), overdue, Unverifiable, "runs a program"},
	} {
		t.Run(name, func(t *testing.T) {
			got := ruled(nil, Contract{ConfigOnly: "routes to other apps"}).Check(context.Background(), tc.release, tc.at)
			expect(t, got, tc.want, tc.reason)
			if tc.want == ConfigOnly && !strings.Contains(signal(t, got, "config").Detail, "routes to other apps") {
				t.Fatalf("signals = %+v", got.Signals)
			}
		})
	}
	expect(t, ruled(nil, Contract{}).Check(context.Background(), config(nil), judgedAt), Good, "")
}
