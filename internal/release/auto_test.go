package release

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/fattyatom/clusterdeck/internal/gitops"
	"github.com/fattyatom/clusterdeck/internal/kube"
	"github.com/fattyatom/clusterdeck/internal/verify"
)

// failing runs rev1, whose checks failed a minute ago, after rev2, which passed.
func failing(t *testing.T) *rollable {
	t.Helper()
	x := rollableRecorder(t)
	x.Auto = []string{"shop-testing"}
	x.edit(func(current, good *Release) {
		current.Check = &Check{State: verify.Failed, Reasons: []string{"3 error lines", "monitor down"}}
		current.addEvent(Event{At: now.Add(-time.Minute), State: EventCheckFailed, Actor: ActorClusterdeck})
		good.Check = &Check{State: verify.Good}
	})
	return x
}

// edit changes the two releases, both as shown and as stored.
func (x *rollable) edit(change func(current, good *Release)) {
	x.mu.Lock()
	defer x.mu.Unlock()
	change(&x.view[0], &x.view[1])
	stored, _ := x.Store.List(ctx, x.Namespace)
	for _, s := range stored {
		for _, r := range x.view[:2] {
			if r.ID == s.Release.ID {
				x.Store.Save(ctx, x.Namespace, r, &s)
			}
		}
	}
}

func (x *rollable) held() string {
	for _, e := range x.notes[currentID] {
		if e.State == EventRollbackHeld {
			return e.Detail
		}
	}
	return ""
}

func (x *rollable) writes() int { return len(x.git.rollbacks) + len(x.git.restores) }

func TestAReleaseWhoseChecksFailedIsRolledBackWithItsData(t *testing.T) {
	x := failing(t)
	x.RollBackFailed(ctx)
	want := gitops.RestoreRequest{ReleaseID: currentID, Snapshot: dump(now.Add(-110 * time.Second)),
		Request: gitops.Request{App: "shop-testing", Source: *x.argo.apps[0].Source, FromRevision: rev1, ToRevision: rev2, User: ActorClusterdeck, Auto: true, Reason: "3 error lines; monitor down"}}
	if len(x.git.restores) != 1 || x.git.restores[0] != want || x.writes() != 1 {
		t.Fatalf("git = %+v, want %+v", x.git, want)
	}
	if !slices.Contains(x.cluster.asked, "may act in shop-testing") {
		t.Fatalf("asked %v", x.cluster.asked)
	}
	e := x.notes[currentID]
	if len(e) != 1 || e[0].State != EventRollbackAsked || e[0].Actor != ActorClusterdeck || !strings.HasPrefix(e[0].Detail, "#9 merged: back to 2222222, with the data") {
		t.Fatalf("notes = %+v", e)
	}
	x.clock = now.Add(30 * time.Minute)
	x.Pass(ctx)
	x.RollBackFailed(ctx)
	if x.writes() != 1 {
		t.Fatal("rolled back twice")
	}
}

func TestAReleaseThatDoesNotRunIsGivenTimeFirst(t *testing.T) {
	x := failing(t)
	x.edit(func(c, _ *Release) {
		c.State, c.Check, c.Message, c.Backup = StateFailed, nil, "Argo CD reports Degraded", &Backup{State: BackupNoHook}
		c.addEvent(Event{At: now, State: string(StateFailed), Actor: ActorArgo})
	})
	x.clock = now.Add(autoGrace - time.Second)
	x.RollBackFailed(ctx)
	if x.writes() != 0 || x.held() != "" {
		t.Fatalf("after less than the grace: %+v", x.git)
	}
	x.clock = now.Add(autoGrace)
	x.RollBackFailed(ctx)
	if len(x.git.rollbacks) != 1 || x.git.rollbacks[0].Reason != "Argo CD reports Degraded" || len(x.git.restores) != 0 {
		t.Fatalf("git = %+v, want it back without data: the app has no backup hook", x.git)
	}
}

func TestReleasesThatAreLeftAlone(t *testing.T) {
	for name, change := range map[string]func(*rollable){
		"an app that is not listed": func(x *rollable) { x.Auto = []string{"photos-testing"} },
		"no list":                   func(x *rollable) { x.Auto = nil },
		"production": func(x *rollable) {
			x.Env = EnvProduction
			x.edit(func(c, g *Release) { c.Env, g.Env = EnvProduction, EnvProduction })
		},
		"no access to git":         func(x *rollable) { x.Git = nil },
		"checks still open":        func(x *rollable) { x.edit(func(c, _ *Release) { c.Check.State = verify.Verifying }) },
		"checks without an answer": func(x *rollable) { x.edit(func(c, _ *Release) { c.Check.State = verify.Unverifiable }) },
		"a sync that failed":       func(x *rollable) { x.edit(func(c, _ *Release) { c.State = StateBlocked }) },
		"one that failed long ago": func(x *rollable) { x.clock = now.Add(autoWindow) },
		"one released long ago, whose failure was only noticed now": func(x *rollable) {
			x.edit(func(c, _ *Release) { c.StartedAt = now.Add(-autoWindow) })
		},
		"one that broke down after its checks passed": func(x *rollable) {
			x.edit(func(c, _ *Release) {
				c.State, c.Check, c.Message = StateFailed, &Check{State: verify.Good}, "Argo CD reports Degraded"
				c.addEvent(Event{At: now.Add(-autoGrace), State: string(StateFailed), Actor: ActorArgo})
			})
		},
		"a merge not known yet": func(x *rollable) { x.edit(func(c, _ *Release) { c.Merged = nil }) },
		"one a person rolled back": func(x *rollable) {
			x.edit(func(c, _ *Release) { c.addEvent(Event{At: now, State: EventRollbackAsked, Actor: "me"}) })
		},
	} {
		x := failing(t)
		change(x)
		x.RollBackFailed(ctx)
		if x.writes() != 0 || len(x.notes) != 0 {
			t.Errorf("%s: git = %+v, notes = %+v", name, x.git, x.notes)
		}
	}
}

func TestReleasesThatAreHeldForAPerson(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(current, good *Release)
		says   string
	}{
		"a rollback itself":                    {func(c, _ *Release) { c.Merged.Kind = KindRollback }, "rollback itself"},
		"nothing earlier ran well":             {func(_, g *Release) { g.State = StateFailed }, "no earlier release"},
		"the earlier one was never confirmed":  {func(_, g *Release) { g.Check = nil }, "never confirmed"},
		"the earlier one was only config":      {func(_, g *Release) { g.Check.State = verify.ConfigOnly }, "never confirmed"},
		"the earlier one was parked":           {func(_, g *Release) { g.Check.State = verify.Parked }, "never confirmed"},
		"the earlier one had nothing to check": {func(_, g *Release) { g.Check.State = verify.NothingToCheck }, "never confirmed"},
		"the earlier one could not be checked": {func(_, g *Release) { g.Check.State = verify.Unverifiable }, "never confirmed"},
		"its backup is not known":              {func(c, _ *Release) { c.Backup = &Backup{State: BackupUnknown} }, "no backup is known"},
		"a snapshot of hours ago":              {func(c, _ *Release) { c.Backup.TakenAt = now.Add(-autoMaxLoss - time.Second) }, "would be lost"},
		"its backup was not read":              {func(c, _ *Release) { c.Backup = nil }, "no backup is known"},
		"rolled back that day":                 {func(_, g *Release) { g.Merged.Kind, g.StartedAt = KindRollback, now.Add(-23*time.Hour) }, "24 hours"},
	} {
		x := failing(t)
		x.edit(tc.change)
		x.RollBackFailed(ctx)
		if x.writes() != 0 || !strings.Contains(x.held(), tc.says) {
			t.Errorf("%s: held because %q, git = %+v; want it to say %q", name, x.held(), x.git, tc.says)
		}
	}
	x := failing(t)
	x.edit(func(_, g *Release) { g.Merged.Kind, g.StartedAt = KindRollback, now.Add(-autoOnce) })
	x.RollBackFailed(ctx)
	if x.writes() != 1 {
		t.Errorf("rolled back a day before: held because %q", x.held())
	}
}

func TestWhyAReleaseIsHeldIsSaidOnce(t *testing.T) {
	x := failing(t)
	x.edit(func(_, g *Release) { g.Check.State = verify.Unverifiable })
	for range 3 {
		x.RollBackFailed(ctx)
		x.clock = x.clock.Add(autoRetry)
		x.Pass(ctx)
	}
	r := x.latest(t)
	if n := strings.Count(states(r), EventRollbackHeld); n != 1 || x.writes() != 0 {
		t.Fatalf("said %d times: %s", n, states(r))
	}
}

func TestAnAutomaticRollbackThatIsRefusedIsTriedAgainLater(t *testing.T) {
	x := failing(t)
	x.git.openErr = fmt.Errorf("%w: automatic rollback is not allowed for shop-testing", gitops.ErrInvalid)
	x.RollBackFailed(ctx)
	if x.writes() != 1 || !strings.Contains(x.held(), "not allowed for shop-testing") {
		t.Fatalf("held because %q", x.held())
	}
	x.git.openErr = errors.New("github: HTTP 502")
	x.clock = now.Add(autoRetry - time.Second)
	x.RollBackFailed(ctx)
	if x.writes() != 1 {
		t.Fatal("tried again at once")
	}
	x.clock = now.Add(autoRetry)
	x.RollBackFailed(ctx)
	x.git.openErr = nil
	x.clock = now.Add(2 * autoRetry)
	x.RollBackFailed(ctx)
	if x.writes() != 3 || len(x.git.merged) != 1 {
		t.Fatalf("git = %+v, want the third try merged", x.git)
	}
}

func TestAnAutomaticRollbackThatNeedsALookIsNotTriedAgain(t *testing.T) {
	x := failing(t)
	x.git.mergeErr = errors.New("it needs a look first: shared files changed")
	x.RollBackFailed(ctx)
	x.clock = now.Add(autoRetry)
	x.Pass(ctx)
	x.RollBackFailed(ctx)
	r := x.latest(t)
	if last := r.Events[len(r.Events)-1]; x.writes() != 1 || last.State != EventRollbackAsked || !strings.Contains(last.Detail, "opened, not merged") {
		t.Fatalf("last event %+v, %d writes", last, x.writes())
	}
}

func TestAnAutomaticRollbackWaitsForAPersonsToFinish(t *testing.T) {
	x := failing(t)
	x.acting.Lock()
	x.RollBackFailed(ctx)
	x.acting.Unlock()
	if x.writes() != 0 || len(x.notes) != 0 {
		t.Fatalf("meanwhile: %+v, %+v", x.git, x.notes)
	}
	x.cluster.denied = kube.ErrForbidden
	x.RollBackFailed(ctx)
	if x.writes() != 0 || x.held() == "" {
		t.Fatalf("a namespace without actions: %+v", x.git)
	}
}

func TestAFailureIsPutDownToAReleaseUntilAnHourAfterItsSoak(t *testing.T) {
	for wait, want := range map[time.Duration]int{autoWindow - time.Second: 1, autoWindow: 0} {
		x := failing(t)
		x.edit(func(c, _ *Release) { c.StartedAt, c.Check.SoakEndsAt = now.Add(-3*time.Hour), now.Add(-wait) })
		x.RollBackFailed(ctx)
		if x.writes() != want {
			t.Errorf("soaked until %s ago: %d rollbacks, want %d", wait, x.writes(), want)
		}
	}
}

func TestWhyAReleaseIsHeldNamesNoAddress(t *testing.T) {
	for want, err := range map[string]error{
		"files outside its folder changed": fmt.Errorf("%w: %w: files outside its folder changed", kube.ErrInvalid, gitops.ErrInvalid),
		"github: connection refused":       fmt.Errorf("github: %w", &url.Error{Op: "Get", URL: "https://git.internal/x", Err: syscall.ECONNREFUSED}),
	} {
		x := failing(t)
		x.git.openErr = err
		x.RollBackFailed(ctx)
		if x.held() != want {
			t.Errorf("held because %q, want %q", x.held(), want)
		}
	}
}

func TestNothingIsRolledBackOnOldNews(t *testing.T) {
	x := failing(t)
	x.argo.err = errors.New("no answer")
	x.pass(ctx)
	if x.writes() != 0 {
		t.Fatalf("rolled back without knowing how the app runs now: %+v", x.git)
	}
	x.argo.err = nil
	x.pass(ctx)
	if x.writes() != 1 {
		t.Fatalf("git = %+v, held because %q", x.git, x.held())
	}
}
