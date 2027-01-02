package release

import (
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/fattyatom/clusterdeck/internal/doco"
	"github.com/fattyatom/clusterdeck/internal/gitops"
	"github.com/fattyatom/clusterdeck/internal/kube"
	"github.com/fattyatom/clusterdeck/internal/verify"
)

const (
	// StackCheckInterval is how often the Docker apps are looked at.
	StackCheckInterval = time.Minute
	// stackBroken is how long an app may be unhealthy before that counts: autoheal
	// and doco-cd's own retries come first.
	stackBroken = 10 * time.Minute
	// stackRecovered ends a failure. An app that crashes in a loop looks healthy between two crashes.
	stackRecovered = 2 * time.Minute
	// stackGap is the most that one look may add to either: nobody saw what happened in between.
	stackGap         = 2 * time.Minute
	stackCheckBudget = 20 * time.Second

	stackChecksKey = "docker-checks.json"
)

type DockerApps interface {
	Report(ctx context.Context) (*doco.Report, error)
}

type Folders interface {
	StackFolders(ctx context.Context, from gitops.Stacks) (map[string]string, error)
}

// StackCheck is the health check of the version a Docker app runs.
type StackCheck struct {
	Stack    string `json:"stack"`
	App      string `json:"app"`
	Revision string `json:"revision"`
	Check    Check  `json:"check"`
	// Trouble is how long the app was seen in trouble, with the short recoveries in it, and
	// Well how long it has been healthy since. Troubled says that it is not over.
	Troubled bool          `json:"troubled,omitempty"`
	Trouble  time.Duration `json:"trouble,omitempty"`
	Well     time.Duration `json:"well,omitempty"`
	// Fine and SeenAt are of the last look.
	Fine   bool      `json:"fine,omitempty"`
	SeenAt time.Time `json:"seenAt,omitzero"`
	// Deployed says that doco-cd finished deploying this version. What fails after that is another.
	Deployed bool `json:"deployed,omitempty"`
	// Broken is why doco-cd's run for this version failed.
	Broken *string `json:"broken,omitempty"`
	// Last is the failure of the same version, shown until it has a new verdict.
	Last *Check `json:"last,omitempty"`
	// Told says that the log has the failure of this version already.
	Told bool `json:"told,omitempty"`
}

// StackChecks watches each Docker app of one environment after a deployment. It
// only reports: nothing is rolled back because of it.
type StackChecks struct {
	Env     string
	From    gitops.Stacks
	Docker  DockerApps
	Folders Folders
	Checker Checker
	Store   StackStore
	// Namespace holds the results, and PeerNamespace those of the other environment.
	Namespace     string
	PeerNamespace string
	Logger        *slog.Logger
	Now           func() time.Time

	loaded  bool
	saved   *SavedChecks
	checks  map[string]*StackCheck
	folders map[string]string

	mu    sync.Mutex // guards shown, which pages read
	shown map[string]StackCheck
}

func (c *StackChecks) Run(ctx context.Context, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		c.Pass(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (c *StackChecks) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Pass looks at every app once.
func (c *StackChecks) Pass(ctx context.Context) {
	if !c.load(ctx) {
		return
	}
	now := c.now()
	apps, known := c.apps(ctx)
	if known {
		c.follow(apps, now)
	}
	for _, name := range slices.Sorted(maps.Keys(c.checks)) {
		s := c.checks[name]
		if !s.Check.open() {
			continue
		}
		s.look(apps[name], now)
		c.judge(ctx, s, apps[name], now)
	}
	c.save(ctx)
	c.show(ctx)
}

// apps returns those of this environment, and false when doco-cd did not list them.
func (c *StackChecks) apps(ctx context.Context) (map[string]*doco.AppReport, bool) {
	ctx, cancel := context.WithTimeout(ctx, stackCheckBudget)
	defer cancel()
	rep, err := c.Docker.Report(ctx)
	if err != nil {
		c.Logger.Warn("docker apps could not be read for their checks", "error", err.Error())
		return nil, false
	}
	if rep.Apps == nil {
		c.Logger.Warn("docker apps could not be read for their checks", "error", strings.Join(rep.Notices, "; "))
		return nil, false
	}
	out := map[string]*doco.AppReport{}
	for i, a := range rep.Apps {
		if a.Env == c.Env {
			out[a.Stack] = &rep.Apps[i]
		}
	}
	return out, true
}

// follow begins a check for each version deployed since, and forgets the apps that are gone.
func (c *StackChecks) follow(apps map[string]*doco.AppReport, now time.Time) {
	for name, s := range c.checks {
		if apps[name] == nil && !s.Check.open() {
			delete(c.checks, name)
		}
	}
	for name, a := range apps {
		if a.Revision == "" || a.DeployedAt == nil {
			continue
		}
		old := c.checks[name]
		same := old != nil && old.Revision == a.Revision
		// The same version deployed again starts over only once it had a verdict, or
		// a deployment that is retried for ever would never get one.
		if same && (old.Check.open() || !a.DeployedAt.After(old.Check.RolloutAt)) {
			continue
		}
		if now.Sub(*a.DeployedAt) > checkStartWindow {
			if !same {
				delete(c.checks, name)
			}
			continue
		}
		s := &StackCheck{Stack: name, App: a.App.App, Revision: a.Revision, Check: Check{BeganAt: now, RolloutAt: *a.DeployedAt}}
		if same {
			s.Told = old.Told
			if old.Check.State == verify.Failed {
				s.Last = &old.Check
			}
		}
		c.checks[name] = s
	}
}

// look keeps track of how long the app has been in trouble. An app that is not there is not judged.
func (s *StackCheck) look(a *doco.AppReport, now time.Time) {
	if a == nil {
		s.Fine, s.Well = false, 0
		return
	}
	var since time.Duration
	if !s.SeenAt.IsZero() {
		since = min(now.Sub(s.SeenAt), stackGap)
	}
	s.SeenAt = now
	if a.DeployedRun != nil && !endOf(a.DeployedRun).Before(s.Check.RolloutAt) {
		s.Deployed = true
	}
	if s.deploys(a.FailedRun) {
		s.Broken = &a.FailedRun.Reason
	}
	if s.Troubled {
		s.Trouble += since
	}
	if !s.healthy(a) {
		s.Troubled, s.Fine, s.Well = true, false, 0
		return
	}
	if s.Fine {
		s.Well += since
	}
	if s.Fine = true; s.Well >= stackRecovered {
		s.Troubled, s.Trouble = false, 0
	}
}

func (s *StackCheck) healthy(a *doco.AppReport) bool {
	return a.Health == doco.Healthy && !s.undeployed()
}

func endOf(r *doco.Run) time.Time {
	if r.FinishedAt != nil {
		return *r.FinishedAt
	}
	return r.CreatedAt
}

// deploys says that a run put this version on a container. One that began later
// may be for the next version, which doco-cd does not tell.
func (s *StackCheck) deploys(r *doco.Run) bool {
	return r != nil && !r.CreatedAt.After(s.Check.RolloutAt) && !endOf(r).Before(s.Check.RolloutAt)
}

// undeployed says that doco-cd failed to get the whole app to this version, although
// some of its containers may have it.
func (s *StackCheck) undeployed() bool {
	return !s.Deployed && s.Broken != nil
}

func (s *StackCheck) workloads(a *doco.AppReport) []verify.Workload {
	if a == nil {
		return nil
	}
	bad := verify.PhaseProgressing
	if s.Trouble >= stackBroken {
		bad = verify.PhaseFailed
	}
	var out []verify.Workload
	for _, svc := range a.Services {
		w := verify.Workload{Name: svc.Name, Phase: verify.PhaseComplete}
		if svc.Condition() != doco.Healthy {
			w.Phase, w.Problems = bad, []string{svc.Status.Text}
		}
		out = append(out, w)
	}
	if s.undeployed() {
		out = append(out, verify.Workload{Name: "the last deployment", Phase: bad, Problems: []string{*s.Broken}})
	}
	if s.Troubled && s.healthy(a) {
		out = append(out, verify.Workload{Name: "the app", Phase: verify.PhaseProgressing})
	}
	return out
}

func (c *StackChecks) judge(ctx context.Context, s *StackCheck, a *doco.AppReport, now time.Time) {
	ctx, cancel := context.WithTimeout(ctx, stackCheckBudget)
	defer cancel()
	folder, ok := c.folder(ctx, s.Stack)
	if !ok {
		return
	}
	k := &s.Check
	res := c.Checker.Check(ctx, verify.Release{
		App: policyKey(s.App, folder), Env: c.Env, Revision: s.Revision, Compose: true,
		StartedAt: k.RolloutAt, RolledOutAt: k.RolledOutAt, Deadline: k.BeganAt.Sub(k.RolloutAt) + verify.DefaultDeadline,
		Workloads: s.workloads(a),
	}, now)
	if res.Err != nil {
		c.Logger.Warn("docker app check got no answer", "stack", s.Stack, "error", res.Err.Error())
	}
	k.State, k.RolledOutAt, k.SoakEndsAt, k.CheckedAt = res.State, res.RolledOutAt, res.SoakEndsAt, now
	k.Signals, k.Reasons = res.Signals, res.Reasons
	if k.State == verify.Good && !s.Deployed {
		c.unconfirmed(k, now)
	}
	if k.State == verify.Failed && !s.Told {
		s.Told = true
		c.Logger.Error("a Docker app failed its checks after a deployment", "stack", s.Stack, "revision", s.Revision, "reason", strings.Join(k.Reasons, "; "))
	}
}

// unconfirmed holds back a pass that only the containers speak for. doco-cd forgets
// its runs when it restarts, and the next one tells again.
func (c *StackChecks) unconfirmed(k *Check, now time.Time) {
	const why = "doco-cd has not said that it finished the deployment"
	sig := verify.Signal{Name: "deployment", State: verify.SignalWaiting, Detail: why}
	k.State = verify.Verifying
	if !now.Before(k.SoakEndsAt.Add(verify.AnswerGrace)) {
		k.State, sig.State, k.Reasons = verify.Unverifiable, verify.SignalUnknown, []string{why}
	}
	k.Signals = append(k.Signals, sig)
}

// folder is that of a stack in the repository, as last read when git does not
// answer. False means it was never read, so the check waits.
func (c *StackChecks) folder(ctx context.Context, stack string) (string, bool) {
	folders, err := c.Folders.StackFolders(ctx, c.From)
	if err != nil {
		c.Logger.Warn("folders of the docker apps could not be read from git", "error", err.Error())
	} else {
		c.folders = folders
	}
	return c.folders[stack], c.folders != nil
}

func (c *StackChecks) load(ctx context.Context) bool {
	if c.loaded {
		return true
	}
	saved, err := c.Store.Load(ctx, c.Namespace, c.Env)
	if err != nil {
		c.Logger.Warn("docker app checks not read", "error", err.Error())
		return false
	}
	c.checks, c.saved, c.loaded = parseStackChecks(saved), saved, true
	return true
}

func parseStackChecks(saved *SavedChecks) map[string]*StackCheck {
	out := map[string]*StackCheck{}
	var list []StackCheck
	if saved == nil || json.Unmarshal([]byte(saved.Raw), &list) != nil {
		return out
	}
	for i := range list {
		out[list[i].Stack] = &list[i]
	}
	return out
}

func (c *StackChecks) save(ctx context.Context) {
	list := []StackCheck{}
	for _, name := range slices.Sorted(maps.Keys(c.checks)) {
		list = append(list, *c.checks[name])
	}
	raw, err := json.Marshal(list)
	if err != nil || (c.saved != nil && string(raw) == c.saved.Raw) {
		return
	}
	saved, err := c.Store.Save(ctx, c.Namespace, c.Env, string(raw), c.saved)
	if err != nil {
		c.Logger.Warn("docker app checks not saved", "error", err.Error())
		c.adopt(ctx)
		return
	}
	c.saved = saved
}

// adopt goes on from what another copy wrote in between, as during a rollout.
func (c *StackChecks) adopt(ctx context.Context) {
	saved, err := c.Store.Load(ctx, c.Namespace, c.Env)
	if err != nil {
		return
	}
	if saved != nil && (c.saved == nil || *saved != *c.saved) {
		c.checks = parseStackChecks(saved)
	}
	c.saved = saved
}

// show hands the results to the pages, with those of the other environment.
func (c *StackChecks) show(ctx context.Context) {
	out := map[string]StackCheck{}
	if c.PeerNamespace != "" {
		peer := EnvTesting
		if c.Env == EnvTesting {
			peer = EnvProduction
		}
		saved, err := c.Store.Load(ctx, c.PeerNamespace, peer)
		if err != nil {
			c.Logger.Warn("docker app checks of the other environment not read", "error", err.Error())
		}
		for name, s := range parseStackChecks(saved) {
			out[name] = *s
		}
	}
	for name, s := range c.checks {
		out[name] = *s
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.shown = out
}

// Shown is the check of the version that a stack runs, or nil when that one was not watched.
func (c *StackChecks) Shown(stack, revision string) *kube.StackCheck {
	c.mu.Lock()
	s, ok := c.shown[stack]
	c.mu.Unlock()
	if !ok || s.Revision != revision {
		return nil
	}
	check := &s.Check
	if check.open() && s.Last != nil {
		check = s.Last
	}
	m, ok := checkMarks[check.State]
	if !ok {
		m = checkMarks[verify.RollingOut]
	}
	out := &kube.StackCheck{Status: m.Status, Icon: m.Icon, Text: check.text(c.now()), Signals: []kube.StackSignal{}}
	for _, sig := range check.Signals {
		out.Signals = append(out.Signals, kube.StackSignal{Name: sig.Name, State: string(sig.State), Detail: sig.Detail})
	}
	return out
}

// SavedChecks are the checks of one environment, with the version they were read at.
type SavedChecks struct{ Raw, Version string }

type StackStore interface {
	// Load returns nil when nothing was saved yet.
	Load(ctx context.Context, namespace, env string) (*SavedChecks, error)
	// Save replaces what was read as old, or creates it.
	Save(ctx context.Context, namespace, env, raw string, old *SavedChecks) (*SavedChecks, error)
}

// StackConfigMap is the ConfigMap the checks are in. It is named and labelled like a release,
// because an installation may let clusterdeck write no others; ConfigMaps.List skips it.
type StackConfigMap struct{ Core kubernetes.Interface }

func stackChecksName(env string) string { return namePrefix + env + "-docker-checks" }

func (s StackConfigMap) Load(ctx context.Context, namespace, env string) (*SavedChecks, error) {
	cm, err := s.Core.CoreV1().ConfigMaps(namespace).Get(ctx, stackChecksName(env), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &SavedChecks{Raw: cm.Data[stackChecksKey], Version: cm.ResourceVersion}, nil
}

func (s StackConfigMap) Save(ctx context.Context, namespace, env, raw string, old *SavedChecks) (*SavedChecks, error) {
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name: stackChecksName(env), Namespace: namespace,
			Labels: map[string]string{RoleLabel: RoleRelease, envLabel: env},
		},
		Data: map[string]string{stackChecksKey: raw},
	}
	var err error
	if old == nil {
		cm, err = s.Core.CoreV1().ConfigMaps(namespace).Create(ctx, cm, metav1.CreateOptions{})
	} else {
		cm.ResourceVersion = old.Version
		cm, err = s.Core.CoreV1().ConfigMaps(namespace).Update(ctx, cm, metav1.UpdateOptions{})
	}
	if err != nil {
		return nil, err
	}
	return &SavedChecks{Raw: raw, Version: cm.ResourceVersion}, nil
}
