package release

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fattyatom/clusterdeck/internal/gitops"
	"github.com/fattyatom/clusterdeck/internal/kube"
	"github.com/fattyatom/clusterdeck/internal/verify"
)

var (
	sha1 = strings.Repeat("1", 40)
	sha2 = strings.Repeat("2", 40)
)

type fakeChecker struct {
	result verify.Result
	asked  []verify.Release
	hang   bool
}

func (f *fakeChecker) Check(ctx context.Context, r verify.Release, _ time.Time) verify.Result {
	f.asked = append(f.asked, r)
	if f.hang {
		<-ctx.Done()
	}
	return f.result
}

type fakeWorkloads struct {
	list []kube.WorkloadState
	err  error
}

func (f fakeWorkloads) ArgoWorkloads(context.Context, string, string) ([]kube.WorkloadState, error) {
	return f.list, f.err
}

type published struct {
	sha string
	gitops.ReleaseStatus
}

type fakeStatuses struct {
	sent []published
	err  error
}

func (f *fakeStatuses) PublishReleaseStatus(_ context.Context, _ gitops.Source, sha string, st gitops.ReleaseStatus) error {
	f.sent = append(f.sent, published{sha, st})
	return f.err
}

type checked struct {
	*Recorder
	argo     *fakeArgo
	checker  *fakeChecker
	statuses *fakeStatuses
	clock    time.Time
}

// checkedRecorder follows shop-testing, synced a minute ago by the merge sha1.
func checkedRecorder(t *testing.T) *checked {
	t.Helper()
	a := shopTesting(ended("Succeeded", rev1, time.Minute), "Healthy")
	a.Sync, a.Revision = "Synced", rev1
	c := &checked{argo: &fakeArgo{apps: []kube.ArgoApplication{a}}, checker: &fakeChecker{result: verify.Result{State: verify.Verifying}}, statuses: &fakeStatuses{}, clock: now}
	c.Recorder, _ = recorder(c.argo, &commitsAPI{byPath: map[string]any{shopDir + "/testing": gitCommit(sha1, 5*time.Minute, "me")}})
	c.Now = func() time.Time { return c.clock }
	c.Checker, c.Statuses, c.PublicURL = c.checker, c.statuses, "https://deck.example.com"
	return c
}

func (c *checked) latest(t *testing.T) Release {
	t.Helper()
	list := c.Releases([]string{"shop-testing"}).Releases
	if len(list) == 0 {
		t.Fatal("no releases")
	}
	return list[0].Release
}

func TestAnAppliedReleaseIsCheckedUntilAVerdict(t *testing.T) {
	c := checkedRecorder(t)
	c.Workloads = fakeWorkloads{list: []kube.WorkloadState{{Name: "deployment/web", Phase: "complete"}, {Name: "deployment/old", Phase: "paused", Problems: []string{"p"}}}}
	rolled := now.Add(-10 * time.Second)
	c.checker.result = verify.Result{State: verify.Verifying, RolledOutAt: rolled, SoakEndsAt: now.Add(15 * time.Minute), Signals: []verify.Signal{{Name: "errors", State: verify.SignalOK, Detail: "0 lines"}}}
	c.Pass(ctx)
	r := c.latest(t)
	if r.State != StateApplied || r.Check == nil || r.Check.State != verify.Verifying || !r.Check.RolledOutAt.Equal(rolled) || len(r.Check.Signals) != 1 {
		t.Fatalf("release = %+v, check = %+v", r, r.Check)
	}
	got := c.checker.asked[0]
	if got.App != "apps/shop" || got.Env != EnvTesting || got.Revision != rev1 || !got.StartedAt.Equal(r.LastSyncAt) || !got.RolledOutAt.IsZero() {
		t.Fatalf("asked about %+v", got)
	}
	if got.Argo == nil || *got.Argo != (verify.Argo{Application: "shop-testing", Sync: "Synced", Health: "Healthy", Revision: rev1}) {
		t.Fatalf("argo = %+v", got.Argo)
	}
	if len(got.Workloads) != 2 || got.Workloads[0].Phase != verify.PhaseComplete || got.Workloads[1].Phase != "paused" || got.Workloads[1].Problems[0] != "p" {
		t.Fatalf("workloads = %+v", got.Workloads)
	}

	c.clock = now.Add(checkInterval - time.Second)
	c.Pass(ctx)
	if len(c.checker.asked) != 1 {
		t.Fatal("asked again before the interval was over")
	}
	c.clock = now.Add(16 * time.Minute)
	c.checker.result = verify.Result{State: verify.Good, RolledOutAt: rolled}
	c.Pass(ctx)
	if !c.checker.asked[1].RolledOutAt.Equal(rolled) {
		t.Fatal("the rollout time must be passed back, or the soak starts again on each check")
	}
	r = c.latest(t)
	last := r.Events[len(r.Events)-1]
	if r.Check.State != verify.Good || last.State != EventCheckGood || last.Actor != ActorClusterdeck {
		t.Fatalf("check = %+v, last event = %+v", r.Check, last)
	}
	c.clock = now.Add(time.Hour)
	c.Pass(ctx)
	if len(c.checker.asked) != 2 {
		t.Fatal("a verdict is final")
	}
}

func TestAVerdictSaysWhyInTheTimeline(t *testing.T) {
	for state, event := range map[verify.State]string{verify.Failed: EventCheckFailed, verify.Unverifiable: EventCheckUnverifiable} {
		c := checkedRecorder(t)
		c.checker.result = verify.Result{State: state, Reasons: []string{"3 error lines", "monitor down"}}
		c.Pass(ctx)
		r := c.latest(t)
		last := r.Events[len(r.Events)-1]
		if r.State != StateApplied || last.State != event || last.Detail != "3 error lines; monitor down" {
			t.Errorf("%s: state %s, last event = %+v; the version runs whatever the checks say", state, r.State, last)
		}
	}
}

func TestACheckSurvivesARestart(t *testing.T) {
	c := checkedRecorder(t)
	rolled := now.Add(-10 * time.Second)
	c.checker.result = verify.Result{State: verify.Verifying, RolledOutAt: rolled, SoakEndsAt: now.Add(15 * time.Minute)}
	c.Pass(ctx)
	again := &Recorder{Argo: c.argo, Promotions: c.Promotions, Store: c.Store, Env: EnvTesting, Namespace: c.Namespace, Checker: c.checker, Now: func() time.Time { return now.Add(3 * time.Hour) }}
	again.Pass(ctx)
	if len(c.checker.asked) != 2 || !c.checker.asked[1].RolledOutAt.Equal(rolled) {
		t.Fatalf("asked = %+v, want the same soak continued", c.checker.asked)
	}
}

func TestWhatIsNotChecked(t *testing.T) {
	for name, change := range map[string]func(*checked){
		"no checker":                   func(c *checked) { c.Checker = nil },
		"not applied yet":              func(c *checked) { c.argo.apps[0].Operation = running(rev1) },
		"applied long ago":             func(c *checked) { c.argo.apps[0].Operation = ended("Succeeded", rev1, checkStartWindow+time.Minute) },
		"another repository's app":     func(c *checked) { c.argo.apps[0].Source.RepoURL = "https://github.com/other/repo" },
		"a chart, which has no folder": func(c *checked) { c.argo.apps[0].Source = nil },
	} {
		c := checkedRecorder(t)
		change(c)
		c.Pass(ctx)
		if r := c.latest(t); len(c.checker.asked) != 0 || r.Check != nil {
			t.Errorf("%s: asked %d times, check = %+v", name, len(c.checker.asked), r.Check)
		}
	}
}

func TestASlowBackupDoesNotUseUpTheRolloutDeadline(t *testing.T) {
	c := checkedRecorder(t)
	started, backedUp := now.Add(-25*time.Minute), now.Add(-2*time.Minute)
	r := rel(rev1, StateRollingOut, 25*time.Minute, nil)
	r.Events = []Event{{At: started, State: string(StateBackingUp)}, {At: backedUp, State: string(StateRollingOut)}, {At: now.Add(-time.Minute), State: string(StateRollingOut)}}
	c.Store.Save(ctx, c.Namespace, r, nil)
	c.argo.apps[0].Operation = &kube.ArgoOperation{Phase: "Succeeded", Revision: rev1, StartedAt: &started, FinishedAt: before(time.Minute)}
	c.Pass(ctx)
	got := c.checker.asked[0]
	if want := backedUp.Add(-DefaultInterval); !got.StartedAt.Equal(want) {
		t.Fatalf("started at %s, want %s: when the backup ended, less one look", got.StartedAt, want)
	}
	if end := got.StartedAt.Add(got.Deadline); !end.Equal(now.Add(verify.DefaultDeadline)) {
		t.Fatalf("deadline %s, want %s after the first check", end, verify.DefaultDeadline)
	}
}

func TestSuspendedAppsAndSeveralSourcesCanBeJudged(t *testing.T) {
	for _, health := range []string{"", "Suspended"} {
		c := checkedRecorder(t)
		c.argo.apps[0].Health, c.argo.apps[0].Revision = health, ""
		c.Pass(ctx)
		if got := c.checker.asked[0].Argo; got.Health != "Healthy" || got.Revision != rev1 {
			t.Errorf("health %q: argo = %+v, want healthy at the synced revision, as the recorder judged it", health, got)
		}
	}
}

func TestLongChecksSlowDown(t *testing.T) {
	c := checkedRecorder(t)
	c.checker.result = verify.Result{State: verify.Verifying, RolledOutAt: now, SoakEndsAt: now.Add(-verify.AnswerGrace)}
	c.Pass(ctx)
	c.clock = now.Add(slowCheckInterval - time.Second)
	c.Pass(ctx)
	if len(c.checker.asked) != 1 {
		t.Fatal("a job's 26 hours of waiting must not ask every minute")
	}
	c.clock = now.Add(slowCheckInterval)
	c.Pass(ctx)
	if len(c.checker.asked) != 2 {
		t.Fatal("still has to ask")
	}
}

func TestAReplacedReleaseIsNoLongerChecked(t *testing.T) {
	c := checkedRecorder(t)
	c.Pass(ctx)
	c.Promotions = withAPI(&commitsAPI{byPath: map[string]any{shopDir + "/testing": gitCommit(sha2, time.Minute, "me")}})
	c.clock = now.Add(5 * time.Minute)
	started := now.Add(4 * time.Minute)
	c.argo.apps[0].Operation = &kube.ArgoOperation{Phase: "Running", Revision: rev2, StartedAt: &started}
	c.Pass(ctx)
	list := c.Releases([]string{"shop-testing"}).Releases
	if len(list) != 2 || list[1].Check.State != CheckReplaced || len(c.checker.asked) != 1 {
		t.Fatalf("releases = %+v", list)
	}
	if list[1].State != StateApplied {
		t.Fatalf("state = %s; it did run", list[1].State)
	}
}

func TestFoldKeepsTheCheckThatIsStillGoing(t *testing.T) {
	m := &Merge{SHA: sha1}
	a, b := rel(rev1, StateApplied, 2*time.Hour, m), rel(rev2, StateApplied, time.Hour, m)
	a.Check, b.Check = &Check{State: CheckReplaced}, &Check{State: verify.Verifying}
	if list, _ := Fold([]Release{a, b}); list[0].Check != b.Check {
		t.Fatalf("check = %+v", list[0].Check)
	}
	b.Check = nil
	if list, _ := Fold([]Release{a, b}); list[0].Check != nil {
		t.Fatal("it runs after all, so it can be checked")
	}
	a.Check = &Check{State: verify.Good}
	if list, _ := Fold([]Release{a, b}); list[0].Check != a.Check {
		t.Fatal("a sync that changed nothing takes no verdict away")
	}
}

func TestAnOldReleaseAppliedAgainIsCheckedAfresh(t *testing.T) {
	old, newer := rel(rev1, StateApplied, 5*time.Hour, nil), rel(rev2, StateApplied, 2*time.Hour, nil)
	old.Check = &Check{State: verify.Good}
	list := Observe(shopTesting(ended("Succeeded", rev1, time.Minute), "Healthy"), []Release{old, newer}, now)
	if last := list[len(list)-1]; last.Revision != rev1 || last.Check != nil {
		t.Fatalf("last = %+v", last)
	}
}

func TestAHangingBackendCannotFakeAVerdictOrStallThePass(t *testing.T) {
	c := checkedRecorder(t)
	b := shopTesting(ended("Succeeded", rev2, time.Minute), "Healthy")
	b.Name = "web-testing"
	b.Source = &gitops.Source{RepoURL: b.Source.RepoURL, Path: "apps/web/testing"}
	c.argo.apps = append(c.argo.apps, b)
	c.checker.hang, c.checker.result = true, verify.Result{State: verify.Unverifiable}
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	c.runChecks(short, now, map[string]kube.ArgoApplication{"shop-testing": c.argo.apps[0], "web-testing": b}, map[string][]Release{
		"shop-testing": {rel(rev1, StateApplied, time.Minute, nil)}, "web-testing": {rel(rev2, StateApplied, time.Minute, nil)},
	})
	if len(c.checker.asked) != 1 {
		t.Fatalf("asked %d times after the budget was gone", len(c.checker.asked))
	}
}

func TestAPassChecksOnlyAFewLongestWaitingFirst(t *testing.T) {
	c := checkedRecorder(t)
	owned, lists := map[string]kube.ArgoApplication{}, map[string][]Release{}
	for i := range checksPerPass + 2 {
		name := fmt.Sprintf("app%d-testing", i)
		owned[name] = kube.ArgoApplication{Name: name, Source: &gitops.Source{RepoURL: "https://github.com/acme/infra", Path: fmt.Sprintf("m/app%d/testing", i)}}
		r := rel(rev1, StateApplied, time.Minute, nil)
		r.Application = name
		r.Check = &Check{State: verify.Verifying, CheckedAt: now.Add(-time.Duration(i+1) * time.Hour)}
		lists[name] = []Release{r}
	}
	c.runChecks(ctx, now, owned, lists)
	if len(c.checker.asked) != checksPerPass || c.checker.asked[0].App != fmt.Sprintf("m/app%d", checksPerPass+1) {
		t.Fatalf("asked %d, first %s", len(c.checker.asked), c.checker.asked[0].App)
	}
}

func TestAWorkloadReadFailureLeavesItToArgoCD(t *testing.T) {
	c := checkedRecorder(t)
	c.Workloads = fakeWorkloads{err: errors.New("no")}
	c.Pass(ctx)
	if len(c.checker.asked) != 1 || c.checker.asked[0].Workloads != nil {
		t.Fatalf("asked = %+v", c.checker.asked)
	}
}

func TestStatusFollowsTheRelease(t *testing.T) {
	c := checkedRecorder(t)
	c.Pass(ctx)
	want := published{sha1, gitops.ReleaseStatus{Env: EnvTesting, State: "pending", Description: "shop: applied, checking its health", TargetURL: "https://deck.example.com/#releases/shop-testing"}}
	if len(c.statuses.sent) != 1 || c.statuses.sent[0] != want {
		t.Fatalf("sent %+v, want %+v", c.statuses.sent, want)
	}
	c.clock = now.Add(time.Minute)
	c.Pass(ctx)
	if len(c.statuses.sent) != 1 {
		t.Fatal("the same status was sent twice")
	}
	c.checker.result = verify.Result{State: verify.Good}
	c.clock = now.Add(2 * time.Minute)
	c.Pass(ctx)
	if len(c.statuses.sent) != 2 || c.statuses.sent[1].State != "success" {
		t.Fatalf("sent %+v", c.statuses.sent)
	}
}

func TestStatusOf(t *testing.T) {
	check := func(s verify.State) *Check { return &Check{State: s, Reasons: []string{"why"}} }
	for _, tc := range []struct {
		state State
		check *Check
		want  string
	}{
		{StateBackingUp, nil, "pending: backing up"},
		{StateRollingOut, nil, "pending: rolling out"},
		{StateRetrying, nil, "pending: retrying the sync"},
		{StateBlocked, nil, "failure: the sync failed"},
		{StateFailed, nil, "failure: not healthy after the sync"},
		{StateReverted, check(verify.Good), "failure: rolled back"},
		{StateSuperseded, nil, "error: replaced before it finished"},
		{StateApplied, nil, ""},
		{StateApplied, check(verify.RollingOut), "pending: applied, checking its health"},
		{StateApplied, check(verify.Good), "success: checks passed"},
		{StateApplied, check(verify.Failed), "failure: checks failed: why"},
		{StateApplied, check(verify.Unverifiable), "error: can't be verified: why"},
		{StateApplied, &Check{State: verify.NothingToCheck}, "success: nothing to check"},
		{StateApplied, &Check{State: verify.Parked}, "success: parked, so not checked"},
		{StateApplied, &Check{State: verify.ConfigOnly}, "success: config only, so there is no program to check"},
		{StateApplied, check(CheckReplaced), "error: replaced before its checks finished"},
	} {
		state, text := statusOf(Release{State: tc.state, Check: tc.check})
		got := ""
		if state != "" {
			got = state + ": " + text
		}
		if got != tc.want {
			t.Errorf("%s %+v = %q, want %q", tc.state, tc.check, got, tc.want)
		}
	}
}

func TestOneCommitOneStatusWithTheWorstFirst(t *testing.T) {
	c := checkedRecorder(t)
	m := &Merge{SHA: sha1}
	good, bad := rel(rev1, StateApplied, time.Minute, m), rel(rev1, StateBlocked, time.Minute, m)
	good.Check = &Check{State: verify.Good}
	bad.ID, bad.App, bad.Application = "testing-web-1111111", "web", "web-testing"
	src := gitops.Source{RepoURL: "https://github.com/acme/infra"}
	owned := map[string]kube.ArgoApplication{"shop-testing": {Source: &src}, "web-testing": {Source: &src}}
	list := []Release{good, bad}
	c.publishStatuses(ctx, now, owned, list, &notices{})
	if len(c.statuses.sent) != 1 || c.statuses.sent[0].State != "failure" || c.statuses.sent[0].Description != "web: the sync failed; shop: checks passed" || !strings.HasSuffix(c.statuses.sent[0].TargetURL, "web-testing") {
		t.Fatalf("sent %+v", c.statuses.sent)
	}
	if list[0].Published == "" || list[0].Published != list[1].Published {
		t.Fatalf("both releases must remember what was sent: %q %q", list[0].Published, list[1].Published)
	}
}

func TestStatusesNotSent(t *testing.T) {
	src := gitops.Source{RepoURL: "https://github.com/acme/infra"}
	for name, change := range map[string]func(*Release){
		"no merge known":               func(r *Release) { r.Merged = nil },
		"read from history":            func(r *Release) { r.State, r.StartedAt = StateBlocked, now.Add(-2*time.Hour) },
		"long settled":                 func(r *Release) { r.Published, r.UpdatedAt = "x", now.Add(-statusRecentWindow-time.Minute) },
		"an app this one does not run": func(r *Release) { r.Application = "gone" },
	} {
		c := checkedRecorder(t)
		r := rel(rev1, StateBlocked, time.Minute, &Merge{SHA: sha1})
		change(&r)
		c.publishStatuses(ctx, now, map[string]kube.ArgoApplication{"shop-testing": {Source: &src}}, []Release{r}, &notices{})
		if len(c.statuses.sent) != 0 {
			t.Errorf("%s: sent %+v", name, c.statuses.sent)
		}
	}
}

func TestARefusedStatusIsANoticeAndIsRetriedLater(t *testing.T) {
	c := checkedRecorder(t)
	c.statuses.err = errors.New("needs Commit statuses: write")
	c.Pass(ctx)
	notes := c.Releases([]string{"shop-testing"}).Notices
	if !slices.ContainsFunc(notes, func(n string) bool { return strings.Contains(n, "Commit statuses: write") }) || c.latest(t).Published != "" {
		t.Fatalf("notices = %v", notes)
	}
	c.clock = now.Add(time.Minute)
	c.Pass(ctx)
	if len(c.statuses.sent) != 1 || len(c.Releases([]string{"shop-testing"}).Notices) == 0 {
		t.Fatalf("%d tries; want one per %s, with the notice kept meanwhile", len(c.statuses.sent), statusRetry)
	}
	c.statuses.err = nil
	c.clock = now.Add(statusRetry)
	c.Pass(ctx)
	if len(c.statuses.sent) != 2 || len(c.Releases([]string{"shop-testing"}).Notices) != 0 {
		t.Fatalf("sent %+v", c.statuses.sent)
	}
}

func TestActivityKeepsWhatIsStillCheckedOrFailedItsChecks(t *testing.T) {
	r, _ := recorder(&fakeArgo{}, nil)
	var want []string
	for state, shown := range map[verify.State]bool{verify.Verifying: true, verify.RollingOut: true, verify.Failed: true, verify.Good: false, verify.Unverifiable: false, CheckReplaced: false} {
		x := rel(string(state), StateApplied, 25*time.Hour, nil)
		x.App, x.Application, x.Check = string(state), string(state), &Check{State: state}
		r.Store.Save(ctx, "deck-testing", x, nil)
		if shown {
			want = append(want, string(state))
		}
	}
	r.Pass(ctx)
	var got []string
	for _, x := range r.Activity(ctx).Releases {
		got = append(got, x.App)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("activity = %v, want %v", got, want)
	}
}

func TestAReleaseThatStoppedBeingAppliedIsNotChecked(t *testing.T) {
	c := checkedRecorder(t)
	c.Pass(ctx)
	started := now.Add(2 * time.Minute)
	c.clock = now.Add(5 * time.Minute)
	c.argo.apps[0].Operation = &kube.ArgoOperation{Phase: "Failed", Revision: rev1, StartedAt: &started, FinishedAt: &started}
	c.Pass(ctx)
	if r := c.latest(t); r.State != StateBlocked || len(c.checker.asked) != 1 {
		t.Fatalf("state %s, asked %d times", r.State, len(c.checker.asked))
	}
}

func TestAVerdictIsSaved(t *testing.T) {
	c := checkedRecorder(t)
	c.Pass(ctx)
	c.checker.result = verify.Result{State: verify.Verifying, Signals: []verify.Signal{{Name: "later"}}}
	c.clock = now.Add(checkInterval)
	c.Pass(ctx)
	stored, _ := c.Store.List(ctx, c.Namespace)
	if got := stored[0].Release.Check; len(got.Signals) != 1 || !got.CheckedAt.Equal(c.clock) {
		t.Fatalf("stored check = %+v", got)
	}
}

func TestOnlyAFewStatusesPerPass(t *testing.T) {
	c := checkedRecorder(t)
	src := gitops.Source{RepoURL: "https://github.com/acme/infra"}
	var list []Release
	for i := range statusesPerPass + 2 {
		list = append(list, rel(rev1, StateBlocked, time.Minute, &Merge{SHA: fmt.Sprint(i)}))
	}
	owned := map[string]kube.ArgoApplication{"shop-testing": {Source: &src}}
	c.publishStatuses(ctx, now, owned, list, &notices{})
	if len(c.statuses.sent) != statusesPerPass {
		t.Fatalf("sent %d", len(c.statuses.sent))
	}
	c.publishStatuses(ctx, now, owned, list, &notices{})
	if len(c.statuses.sent) != statusesPerPass+2 {
		t.Fatalf("sent %d, want the rest on the next pass", len(c.statuses.sent))
	}
}

type cancelOnSecond struct {
	n      int
	cancel context.CancelFunc
}

func (c *cancelOnSecond) Check(context.Context, verify.Release, time.Time) verify.Result {
	if c.n++; c.n == 2 {
		c.cancel()
	}
	return verify.Result{State: verify.Unverifiable}
}

func TestACheckCutShortByOthersProvesNothing(t *testing.T) {
	c := checkedRecorder(t)
	short, cancel := context.WithCancel(ctx)
	c.Checker = &cancelOnSecond{cancel: cancel}
	owned := map[string]kube.ArgoApplication{"a": c.argo.apps[0], "b": c.argo.apps[0]}
	lists := map[string][]Release{}
	for name, id := range map[string]string{"a": "1", "b": "2"} {
		r := rel(rev1, StateApplied, time.Minute, nil)
		r.ID, r.Application = id, name
		lists[name] = []Release{r}
	}
	c.runChecks(short, now, owned, lists)
	if lists["a"][0].Check.State != verify.Unverifiable || lists["b"][0].Check.State != "" {
		t.Fatalf("a = %+v, b = %+v", lists["a"][0].Check, lists["b"][0].Check)
	}
}

func TestTheQuestionNamesTheAppByItsFolder(t *testing.T) {
	for _, tc := range []struct{ name, folder, want string }{
		{"shop-testing", "apps/shop/testing", "apps/shop"},
		{"shop", "/apps/shop/production/", "apps/shop"},
		{"shop-testing-jobs", "apps/shop/testing-jobs", "apps/shop"},
		{"shop-jobs", "apps/shop/production-jobs", "apps/shop"},
		{"relay", "platform/relay", "platform/relay"},
		{"testing-tools", "apps/testing-tools", "apps/testing-tools"},
		{"root", "apps", "apps"},
	} {
		r := &Recorder{}
		a := kube.ArgoApplication{Name: tc.name, Source: &gitops.Source{Path: tc.folder}, Kinds: []string{"/Service"}, Workloads: 3}
		got := r.question(ctx, Release{Check: &Check{}}, a)
		if got.App != tc.want || !slices.Equal(got.Kinds, a.Kinds) || got.Managed != 3 {
			t.Errorf("%s at %s: app = %q, kinds = %q, want %q", tc.name, tc.folder, got.App, got.Kinds, tc.want)
		}
	}
}

func TestTheQuestionSaysWhichWorkloadsAreIdle(t *testing.T) {
	r := &Recorder{Workloads: fakeWorkloads{list: []kube.WorkloadState{{Name: "a", Idle: true}, {Name: "b"}}}}
	got := r.question(ctx, Release{Check: &Check{}}, kube.ArgoApplication{Source: &gitops.Source{Path: "apps/shop/testing"}}).Workloads
	if len(got) != 2 || !got[0].Idle || got[1].Idle {
		t.Fatalf("workloads = %+v", got)
	}
}

func TestNothingToCheckAndParkedEndTheCheck(t *testing.T) {
	for state, event := range map[verify.State]string{verify.NothingToCheck: EventCheckNothing, verify.Parked: EventCheckParked, verify.ConfigOnly: EventCheckConfigOnly} {
		c := checkedRecorder(t)
		c.checker.result = verify.Result{State: state}
		c.Pass(ctx)
		c.clock = now.Add(time.Hour)
		c.Pass(ctx)
		r := c.latest(t)
		if e, ok := r.lastEvent(event); !ok || e.Actor != ActorClusterdeck || len(c.checker.asked) != 1 {
			t.Errorf("%s: events = %+v, asked %d times", state, r.Events, len(c.checker.asked))
		}
	}
}
