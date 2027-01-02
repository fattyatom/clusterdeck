package verify

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/fattyatom/clusterdeck/internal/metrics"
)

const (
	DefaultSoakTesting    = 15 * time.Minute
	DefaultSoakProduction = 30 * time.Minute
	DefaultDeadline       = 10 * time.Minute
	FailureGrace          = 2 * time.Minute
	MonitorSettle         = 2 * time.Minute
	IngestLag             = time.Minute
	AnswerGrace           = 10 * time.Minute
	QuietWindow           = 75 * time.Minute
	ProofWindow           = 26 * time.Hour
	ProofLookback         = 24 * time.Hour
)

type State string

const (
	RollingOut   State = "rolling-out"
	Verifying    State = "verifying"
	Good         State = "good"
	Failed       State = "failed"
	Unverifiable State = "unverifiable"
	// NothingToCheck and Parked are no verdict on the version: nothing runs it.
	NothingToCheck State = "nothing"
	Parked         State = "parked"
	// ConfigOnly is no pass either: it was applied, and no program of its own can prove it works.
	ConfigOnly State = "config-only"
)

type SignalState string

const (
	SignalOK      SignalState = "ok"
	SignalBad     SignalState = "bad"
	SignalWaiting SignalState = "waiting"
	SignalUnknown SignalState = "unknown"
)

type Phase string

const (
	PhaseProgressing Phase = "progressing"
	PhaseComplete    Phase = "complete"
	PhaseFailed      Phase = "failed"
)

type Workload struct {
	Name     string
	Phase    Phase
	Problems []string
	// Idle says that it is scaled to zero, or suspended.
	Idle bool
}

// inertKinds run nothing and carry no traffic, so once applied there is nothing to watch.
var inertKinds = map[string]bool{
	"/LimitRange": true, "/Namespace": true, "/ResourceQuota": true, "/ServiceAccount": true,
	"admissionregistration.k8s.io/ValidatingAdmissionPolicy":        true,
	"admissionregistration.k8s.io/ValidatingAdmissionPolicyBinding": true,
	"argoproj.io/AppProject":                                        true,
	"argoproj.io/Application":                                       true,
	"rbac.authorization.k8s.io/ClusterRole":                         true,
	"rbac.authorization.k8s.io/ClusterRoleBinding":                  true,
	"rbac.authorization.k8s.io/Role":                                true,
	"rbac.authorization.k8s.io/RoleBinding":                         true,
}

type Argo struct {
	Application string
	Sync        string
	Health      string
	Revision    string
}

// Release is one applied commit of one app, as its controller reports it now.
// StartedAt is when the apply began after any backup hook, or a slow backup
// would use up the rollout deadline. The caller stores Result.RolledOutAt and
// passes it back on the next check.
type Release struct {
	App         string
	Env         string
	Revision    string
	StartedAt   time.Time
	RolledOutAt time.Time
	Soak        time.Duration
	Deadline    time.Duration
	Argo        *Argo
	Workloads   []Workload
	// Kinds are those the app consists of, as group/kind. Empty means not known.
	Kinds []string
	// Managed counts the workloads it has anywhere. More than Workloads means that some were not read.
	Managed int
	// Compose says no Argo CD deploys the app, so none is waited for. The caller
	// then decides how long trouble may last, and reports a workload as failed after that.
	Compose bool
}

func (r Release) inert() bool {
	return len(r.Workloads) == 0 && len(r.Kinds) > 0 && !slices.ContainsFunc(r.Kinds, func(kind string) bool { return !inertKinds[kind] })
}

var programKinds = []string{
	"/Pod", "apps/DaemonSet", "apps/Deployment", "apps/ReplicaSet", "apps/StatefulSet",
	"argoproj.io/Rollout", "batch/CronJob", "batch/Job",
}

func (r Release) runsPrograms() bool {
	return len(r.Workloads) > 0 || r.Managed > 0 ||
		slices.ContainsFunc(r.Kinds, func(kind string) bool { return slices.Contains(programKinds, kind) })
}

// idle says that none of the workloads that were read runs. Argo CD judges a
// DaemonSet, which always runs and is not among them.
func (r Release) idle() bool {
	return len(r.Workloads) > 0 &&
		!slices.ContainsFunc(r.Workloads, func(w Workload) bool { return !w.Idle }) &&
		!slices.Contains(r.Kinds, "apps/DaemonSet")
}

// scaledToZero says that nothing of the app runs. Without a Deployment or a
// StatefulSet at zero it stays unsaid: an app whose only workload here is a
// suspended CronJob may run through an operator.
func (r Release) scaledToZero() bool {
	return r.idle() && len(r.Workloads) >= r.Managed &&
		slices.ContainsFunc(r.Workloads, func(w Workload) bool { return !strings.HasPrefix(w.Name, "cronjob/") })
}

type Signal struct {
	Name   string      `json:"name"`
	State  SignalState `json:"state"`
	Detail string      `json:"detail"`
}

// Result is safe to show in the UI. Err holds the backend errors behind an
// "unknown" signal; it can name internal hosts, so log it and never render it.
type Result struct {
	State       State     `json:"state"`
	RolledOutAt time.Time `json:"rolledOutAt,omitzero"`
	SoakEndsAt  time.Time `json:"soakEndsAt,omitzero"`
	Signals     []Signal  `json:"signals"`
	Reasons     []string  `json:"reasons"`
	Err         error     `json:"-"`
}

type PolicySource interface {
	Policy(ctx context.Context) (Policy, error)
}

type Commits interface {
	Contains(ctx context.Context, commit, revision string) (bool, error)
}

type Checker struct {
	Health        metrics.Health
	Policies      PolicySource
	Commits       Commits
	MaxErrorLines int64
	MaxDownSteps  int
}

func (c *Checker) Check(ctx context.Context, r Release, now time.Time) Result {
	k := &check{Checker: c, ctx: ctx, r: r, now: now}
	if r.Env != "testing" && r.Env != "production" {
		k.add("rollout", SignalUnknown, fmt.Sprintf("unknown environment %q", r.Env))
		return k.result(Unverifiable)
	}
	if r.RolledOutAt.IsZero() {
		if state := k.rollout(); state != Verifying {
			return k.result(state)
		}
		k.r.RolledOutAt = now
		k.signals = nil
	}
	if r.inert() {
		k.add("rollout", SignalOK, "applied, and nothing in it runs or carries traffic")
		return k.result(NothingToCheck)
	}
	return k.result(k.soak())
}

type check struct {
	*Checker
	ctx     context.Context
	r       Release
	now     time.Time
	soakEnd time.Time
	signals []Signal
	errs    []error
}

func (k *check) add(name string, state SignalState, detail string) {
	k.signals = append(k.signals, Signal{Name: name, State: state, Detail: detail})
}

func (k *check) noAnswer(name, detail string, err error) {
	k.add(name, SignalUnknown, detail)
	k.errs = append(k.errs, fmt.Errorf("%s: %w", name, err))
}

func (k *check) any(state SignalState) bool {
	return slices.ContainsFunc(k.signals, func(s Signal) bool { return s.State == state })
}

func (k *check) settled() bool {
	return slices.ContainsFunc(k.signals, func(s Signal) bool { return s.Name == "rollout" && s.State == SignalOK })
}

func (k *check) result(state State) Result {
	res := Result{State: state, RolledOutAt: k.r.RolledOutAt, SoakEndsAt: k.soakEnd, Signals: k.signals, Reasons: []string{}, Err: errors.Join(k.errs...)}
	for _, s := range k.signals {
		if (state == Failed && s.State == SignalBad) || (state == Unverifiable && s.State != SignalOK) {
			res.Reasons = append(res.Reasons, s.Detail)
		}
	}
	return res
}

func (k *check) rollout() State {
	deadline := k.r.Deadline
	if deadline <= 0 {
		deadline = DefaultDeadline
	}
	overdue := !k.now.Before(k.r.StartedAt.Add(deadline))
	state, detail := k.applied()
	if state == SignalOK {
		state, detail = k.running()
		if state == SignalBad && k.now.Before(k.r.StartedAt.Add(FailureGrace)) {
			state = SignalWaiting
		}
	}
	switch {
	case state == SignalOK:
		return Verifying
	case k.r.StartedAt.IsZero():
		state, detail = SignalUnknown, "the rollout's start time is unknown"
	case overdue && state == SignalWaiting && !k.r.Compose:
		state, detail = SignalBad, fmt.Sprintf("not rolled out after %s: %s", deadline, detail)
	}
	k.add("rollout", state, detail)
	switch {
	case state == SignalBad:
		return Failed
	case state == SignalUnknown && overdue:
		return Unverifiable
	}
	return RollingOut
}

func (k *check) applied() (SignalState, string) {
	if k.r.Compose {
		return SignalOK, ""
	}
	a := k.r.Argo
	if a == nil {
		return SignalUnknown, "Argo CD gave no answer"
	}
	if a.Sync != "Synced" {
		return SignalWaiting, fmt.Sprintf("Argo CD %s is %s, not Synced", a.Application, orUnknown(a.Sync))
	}
	if a.Revision == k.r.Revision && a.Revision != "" {
		return SignalOK, ""
	}
	unsure := fmt.Sprintf("could not tell whether Argo CD %s at %s contains %s", a.Application, short(a.Revision), short(k.r.Revision))
	if k.Commits == nil {
		return SignalUnknown, unsure
	}
	in, err := k.Commits.Contains(k.ctx, k.r.Revision, a.Revision)
	if err != nil {
		k.errs = append(k.errs, fmt.Errorf("rollout: %w", err))
		return SignalUnknown, unsure
	}
	if !in {
		return SignalWaiting, fmt.Sprintf("Argo CD %s is at %s, which does not contain %s", a.Application, short(a.Revision), short(k.r.Revision))
	}
	return SignalOK, ""
}

func (k *check) running() (SignalState, string) {
	if k.r.Compose && len(k.r.Workloads) == 0 {
		return SignalUnknown, "no containers reported"
	}
	var failed, unfinished []string
	for _, w := range k.r.Workloads {
		switch w.Phase {
		case PhaseComplete:
		case PhaseFailed:
			failed = append(failed, strings.TrimSuffix(w.Name+" failed: "+strings.Join(w.Problems, ", "), ": "))
		default:
			unfinished = append(unfinished, fmt.Sprintf("%s is %s", w.Name, orUnknown(string(w.Phase))))
		}
	}
	if len(failed) > 0 {
		return SignalBad, strings.Join(failed, "; ")
	}
	if a := k.r.Argo; a != nil && a.Health != "Healthy" {
		detail := fmt.Sprintf("Argo CD %s is %s, not Healthy", a.Application, orUnknown(a.Health))
		if a.Health == "Degraded" || a.Health == "Missing" {
			return SignalBad, detail
		}
		unfinished = append(unfinished, detail)
	}
	if len(unfinished) > 0 {
		return SignalWaiting, strings.Join(unfinished, "; ")
	}
	return SignalOK, "rolled out and healthy"
}

func (k *check) soak() State {
	window := k.r.Soak
	if window <= 0 {
		window = DefaultSoakTesting
		if k.r.Env == "production" {
			window = DefaultSoakProduction
		}
	}
	k.soakEnd = k.r.RolledOutAt.Add(window)
	recoverBy := k.soakEnd.Add(AnswerGrace)
	giveUpAt := recoverBy

	contract, ok := k.contract()
	if ok {
		wait := QuietWindow
		if contract.RunProof != "" {
			wait = ProofWindow
		}
		giveUpAt = latest(recoverBy, k.r.RolledOutAt.Add(wait))
	}
	k.stillRunning(!k.now.Before(recoverBy))
	if ok {
		k.signalsFor(contract, giveUpAt)
		k.configOnly(contract)
	}
	if len(k.signals) == 1 && k.settled() && k.r.idle() && !k.r.scaledToZero() {
		k.add("parked", SignalUnknown, "every workload that was read is scaled to zero or suspended, so the rollout proves nothing")
	}

	switch {
	case k.any(SignalBad):
		return Failed
	case k.now.Before(k.soakEnd.Add(IngestLag)):
		return Verifying
	case k.settled() && contract.RunProof == "" && k.r.scaledToZero():
		k.add("parked", SignalOK, "every workload is scaled to zero or suspended, so this version does not run")
		return Parked
	case !k.any(SignalUnknown) && !k.any(SignalWaiting):
		if contract.ConfigOnly != "" {
			return ConfigOnly
		}
		return Good
	case k.r.Compose && slices.ContainsFunc(k.signals, func(s Signal) bool { return s.Name == "rollout" && s.State == SignalWaiting }):
		return Verifying
	case !k.now.Before(giveUpAt):
		return Unverifiable
	}
	return Verifying
}

func (k *check) contract() (Contract, bool) {
	if k.Policies == nil {
		k.add("contract", SignalUnknown, "no policy.json is configured: set HEALTH_POLICY_PATH")
		return Contract{}, false
	}
	policy, err := k.Policies.Policy(k.ctx)
	if err != nil {
		k.noAnswer("contract", "policy.json could not be read", err)
		return Contract{}, false
	}
	contract := policy.For(k.r.App)
	if why := contract.Unverifiable(); why != "" {
		k.add("contract", SignalUnknown, why)
		return contract, false
	}
	return contract, true
}

func (k *check) stillRunning(overdue bool) {
	if !k.r.Compose && k.r.Argo == nil {
		k.add("rollout", SignalUnknown, "Argo CD gave no answer")
		return
	}
	state, detail := k.running()
	if state == SignalWaiting && overdue && !k.r.Compose {
		state = SignalBad
	}
	if a := k.r.Argo; state == SignalOK && a != nil && a.Sync != "Synced" {
		state, detail = SignalUnknown, fmt.Sprintf("Argo CD %s is %s, not Synced", a.Application, orUnknown(a.Sync))
	}
	k.add("rollout", state, detail)
}

func (k *check) signalsFor(contract Contract, giveUpAt time.Time) {
	if contract.Slug == "" && contract.Monitor == "" {
		return
	}
	if k.Health == nil {
		name := "errors"
		if contract.Slug == "" {
			name = "monitor"
		}
		k.add(name, SignalUnknown, "SigNoz is not configured")
		return
	}
	if contract.Slug != "" {
		k.logs(contract, giveUpAt)
	}
	k.monitor(contract)
}

func (k *check) configOnly(contract Contract) {
	switch {
	case contract.ConfigOnly == "":
	case k.r.runsPrograms():
		k.add("config", SignalUnknown, "policy.json calls it config only, but it runs a program")
	case len(k.r.Kinds) == 0:
		k.add("config", SignalUnknown, "policy.json calls it config only, but Argo CD did not say what it consists of")
	default:
		k.add("config", SignalOK, "only its sync and health were checked, because it is config only: "+contract.ConfigOnly)
	}
}

func (k *check) logs(contract Contract, giveUpAt time.Time) {
	scope := fmt.Sprintf("service.name = %s AND deployment.environment = %s", metrics.Quote(contract.Slug), metrics.Quote(k.r.Env))
	if since := k.r.RolledOutAt; !since.Before(k.now) {
		if contract.judgesErrors() {
			k.add("errors", SignalWaiting, "the soak has just started")
		}
		if contract.RunProof != "" {
			k.add("run", SignalWaiting, "the soak has just started")
		}
	} else if contract.RunProof != "" {
		until := earliest(k.now, giveUpAt)
		if contract.judgesErrors() {
			k.errorLines(contract, scope, until, nil)
		}
		k.runProof(contract, scope, until)
	} else {
		until, silent := k.logged(contract, scope, giveUpAt)
		k.errorLines(contract, scope, until, silent)
	}
}

func (k *check) logged(contract Contract, scope string, giveUpAt time.Time) (time.Time, *Signal) {
	until := earliest(k.now, k.soakEnd)
	for {
		total, err := k.Health.CountLogs(k.ctx, scope, k.r.RolledOutAt, until)
		if err != nil {
			k.errs = append(k.errs, fmt.Errorf("errors: %w", err))
			return until, &Signal{Name: "errors", State: SignalUnknown, Detail: "SigNoz gave no answer about log lines of " + contract.Slug}
		}
		if total > 0 {
			return until, nil
		}
		longer := earliest(k.now, giveUpAt)
		if !until.Before(longer) {
			return until, &Signal{Name: "errors", State: SignalUnknown, Detail: fmt.Sprintf("no log lines at all from %s since the rollout, so zero errors proves nothing", contract.Slug)}
		}
		until = longer
	}
}

func (k *check) errorLines(contract Contract, scope string, until time.Time, silent *Signal) {
	filter := contract.ErrorFilter
	if filter == "" {
		filter = DefaultErrorFilter
	}
	n, err := k.Health.CountLogs(k.ctx, scope+" AND ("+filter+")", k.r.RolledOutAt, until)
	if err != nil {
		k.noAnswer("errors", "SigNoz gave no answer about error lines of "+contract.Slug, err)
		return
	}
	detail := fmt.Sprintf("%d error log lines from %s since the rollout", n, contract.Slug)
	if n == 1 {
		detail = fmt.Sprintf("1 error log line from %s since the rollout", contract.Slug)
	}
	switch {
	case n > k.MaxErrorLines:
		k.add("errors", SignalBad, detail)
	case silent != nil:
		k.signals = append(k.signals, *silent)
	default:
		k.add("errors", SignalOK, detail)
	}
}

var podUID = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

func (k *check) runProof(contract Contract, scope string, until time.Time) {
	const name = "run"
	noAnswer := "SigNoz gave no answer about runs of " + contract.Slug
	since := k.r.RolledOutAt
	// A new pod logs its startup before the rollout is seen to be complete.
	started := k.r.StartedAt
	if started.IsZero() {
		started = since
	}
	pods, err := k.Health.CountLogsByPod(k.ctx, scope+" AND ("+contract.RunProof+")", since, until)
	if err != nil {
		k.noAnswer(name, noAnswer, err)
		return
	}
	ran := false
	for _, pod := range slices.Sorted(maps.Keys(pods)) {
		if pods[pod] <= 0 || !podUID.MatchString(pod) {
			continue
		}
		ran = true
		before, err := k.Health.CountLogs(k.ctx, scope+" AND k8s.pod.uid = "+metrics.Quote(pod), started.Add(-ProofLookback), started)
		if err != nil {
			k.noAnswer(name, noAnswer, err)
			return
		}
		if before == 0 {
			k.add(name, SignalOK, "a successful run on a pod started after the rollout")
			return
		}
	}
	if ran {
		k.add(name, SignalWaiting, fmt.Sprintf("every successful run of %s came from a pod started before the rollout", contract.Slug))
		return
	}
	k.add(name, SignalWaiting, fmt.Sprintf("no successful run of %s since the rollout", contract.Slug))
}

func (k *check) monitor(contract Contract) {
	const name = "monitor"
	monitor, err := contract.MonitorName(k.r.Env)
	if err != nil {
		k.add(name, SignalUnknown, "the Uptime Kuma monitor cannot be named: "+err.Error())
		return
	}
	if monitor == "" {
		return
	}
	// Kuma's status is a gauge, so the last beat of the rollout lingers after it.
	from, until := k.r.RolledOutAt.Add(MonitorSettle), earliest(k.now, k.soakEnd)
	if !from.Before(until) {
		k.add(name, SignalWaiting, fmt.Sprintf("waiting for the first Uptime Kuma samples of %s", monitor))
		return
	}
	all, err := k.Health.MonitorSteps(k.ctx, monitor, k.r.Env, from, until)
	if err != nil {
		k.noAnswer(name, "Uptime Kuma gave no answer for "+monitor, err)
		return
	}
	down, shared, judged := 0, 0, 0
	var last *metrics.MonitorStep
	for i, s := range all {
		if s.Start.Before(from) {
			continue
		}
		last = &all[i]
		judged++
		switch {
		case s.Shared:
			shared++
		case s.Status == metrics.MonitorDown || s.Status == metrics.MonitorPending:
			down++
		}
	}
	over := !k.now.Before(k.soakEnd.Add(IngestLag))
	switch {
	case last == nil:
		k.add(name, SignalWaiting, "no Uptime Kuma samples yet for "+monitor)
	case down > k.MaxDownSteps:
		k.add(name, SignalBad, fmt.Sprintf("Uptime Kuma %s was down for %d step(s) of the soak", monitor, down))
	case over && until.Sub(last.End) > 2*last.End.Sub(last.Start):
		k.add(name, SignalUnknown, fmt.Sprintf("Uptime Kuma samples for %s stopped before the soak ended", monitor))
	case over && last.Shared:
		k.add(name, SignalUnknown, "every monitor was down at the end of the soak, so "+monitor+" proves nothing")
	case over && 2*shared > judged:
		k.add(name, SignalUnknown, fmt.Sprintf("every monitor was down for %d of %d steps of the soak, so %s proves nothing", shared, judged, monitor))
	case over && last.Status == metrics.MonitorMaintenance:
		k.add(name, SignalUnknown, fmt.Sprintf("Uptime Kuma %s was in maintenance at the end of the soak", monitor))
	case over && last.Status != metrics.MonitorUp:
		k.add(name, SignalBad, fmt.Sprintf("Uptime Kuma %s was down at the end of the soak", monitor))
	case shared > 0:
		k.add(name, SignalOK, fmt.Sprintf("Uptime Kuma %s up, ignoring %d step(s) when every monitor was down", monitor, shared))
	default:
		k.add(name, SignalOK, "Uptime Kuma "+monitor+" up")
	}
}

func earliest(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func latest(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}
