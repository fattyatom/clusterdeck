package release

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fattyatom/clusterdeck/internal/gitops"
	"github.com/fattyatom/clusterdeck/internal/kube"
)

const (
	rev1 = "1111111aaaaaaaaaaaaa"
	rev2 = "2222222bbbbbbbbbbbbb"
	rev3 = "3333333ccccccccccccc"
)

func before(d time.Duration) *time.Time { t := now.Add(-d); return &t }

func shopTesting(op *kube.ArgoOperation, health string) kube.ArgoApplication {
	return kube.ArgoApplication{
		Name: "shop-testing", Destination: "shop-testing", Health: health, Images: []string{"shop:2"}, Operation: op,
		Source: &gitops.Source{RepoURL: "https://github.com/acme/infra.git", Path: "apps/shop/testing"},
	}
}

func running(rev string) *kube.ArgoOperation {
	return &kube.ArgoOperation{Phase: "Running", Revision: rev, StartedAt: before(time.Minute), RetryLimit: 10}
}

func ended(phase, rev string, ago time.Duration) *kube.ArgoOperation {
	return &kube.ArgoOperation{Phase: phase, Revision: rev, StartedAt: before(ago + time.Minute), FinishedAt: before(ago), RetryLimit: 10}
}

func states(r Release) string {
	var out []string
	for _, e := range r.Events {
		out = append(out, e.State)
	}
	return strings.Join(out, " ")
}

func rel(rev string, state State, ago time.Duration, m *Merge) Release {
	return Release{ID: ID(EnvTesting, "shop", rev), Env: EnvTesting, App: "shop", Application: "shop-testing", Revision: rev,
		State: state, StartedAt: *before(ago), LastSyncAt: *before(ago), UpdatedAt: *before(ago),
		Events: []Event{{At: *before(ago), State: string(state), Actor: ActorArgo}}, Merged: m}
}

func TestIdentify(t *testing.T) {
	src := func(p string) *gitops.Source { return &gitops.Source{Path: p} }
	for _, tc := range []struct {
		name     string
		in       kube.ArgoApplication
		app, env string
	}{
		{"from the folder", kube.ArgoApplication{Name: "x", Source: src("manifests/shop/testing")}, "shop", "testing"},
		{"production folder", kube.ArgoApplication{Name: "shop", Source: src("manifests/shop/production")}, "shop", "production"},
		{"name suffix", kube.ArgoApplication{Name: "blog-testing"}, "blog", "testing"},
		{"namespace suffix", kube.ArgoApplication{Name: "deck-testing-actions", Destination: "deck-testing", Source: src("manifests/deck/testing-actions")}, "deck-testing-actions", "testing"},
		{"folder prefix", kube.ArgoApplication{Name: "deck-testing-actions", Destination: "argocd", Source: src("manifests/deck/testing-actions")}, "deck-testing-actions", "testing"},
		{"app named like the folder", kube.ArgoApplication{Name: "testing-tools", Destination: "testing-tools", Source: src("manifests/testing-tools")}, "testing-tools", "production"},
		{"name alone", kube.ArgoApplication{Name: "load-testing-tools", Destination: "load", Source: src("manifests/load-testing-tools")}, "load-testing-tools", "production"},
		{"folder above", kube.ArgoApplication{Name: "lab", Destination: "lab", Source: src("manifests/testing-tools/lab")}, "lab", "production"},
		{"platform app", kube.ArgoApplication{Name: "cert-manager", Destination: "cert-manager"}, "cert-manager", "production"},
	} {
		if app, env := Identify(tc.in); app != tc.app || env != tc.env {
			t.Errorf("%s: %s/%s, want %s/%s", tc.name, env, app, tc.env, tc.app)
		}
	}
}

func TestIDIsAConfigMapName(t *testing.T) {
	for in, want := range map[[3]string]string{
		{"testing", "shop", rev1}:                "testing-shop-1111111",
		{"production", "Cert_Manager", "v1.2+3"}: "production-cert-manager-v1.2-3",
	} {
		if got := ID(in[0], in[1], in[2]); got != want {
			t.Errorf("ID(%v) = %q, want %q", in, got, want)
		}
	}
}

func TestObserveFirstSyncOfARevision(t *testing.T) {
	retrying := running(rev2)
	retrying.RetryCount, retrying.Message = 3, "hook failed"
	hook := running(rev2)
	hook.BackingUp = true
	failed := ended("Failed", rev2, time.Minute)
	failed.Message = "one or more objects failed to apply"
	for _, tc := range []struct {
		name   string
		op     *kube.ArgoOperation
		health string
		want   State
		msg    string
	}{
		{"applying", running(rev2), "Healthy", StateRollingOut, ""},
		{"backup hook running", hook, "Healthy", StateBackingUp, ""},
		{"retrying", retrying, "Healthy", StateRetrying, "hook failed"},
		{"retries used up", failed, "Healthy", StateBlocked, "one or more objects failed to apply"},
		{"errored", ended("Error", rev2, time.Minute), "Healthy", StateBlocked, ""},
		{"health is not trusted right after the sync", ended("Succeeded", rev2, SettleDelay-time.Second), "Healthy", StateRollingOut, "waiting for Argo CD"},
		{"healthy", ended("Succeeded", rev2, SettleDelay), "Healthy", StateApplied, ""},
		{"no health to report", ended("Succeeded", rev2, time.Minute), "", StateApplied, ""},
		{"suspended CronJob", ended("Succeeded", rev2, time.Minute), "Suspended", StateApplied, ""},
		{"degraded", ended("Succeeded", rev2, time.Minute), "Degraded", StateFailed, "Degraded"},
		{"progressing", ended("Succeeded", rev2, RolloutTimeout), "Progressing", StateRollingOut, "Progressing"},
		{"progressing too long", ended("Succeeded", rev2, RolloutTimeout+time.Second), "Progressing", StateFailed, "10 minutes"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := Observe(shopTesting(tc.op, tc.health), []Release{rel(rev1, StateApplied, time.Hour, nil)}, now)
			if len(got) != 2 {
				t.Fatalf("releases = %+v, want the old one and a new one", got)
			}
			r := got[1]
			if r.ID != "testing-shop-2222222" || r.State != tc.want || !strings.Contains(r.Message, tc.msg) {
				t.Fatalf("release = %s %s %q, want %s %q", r.ID, r.State, r.Message, tc.want, tc.msg)
			}
			if r.Events[0].State != string(StateRollingOut) || !r.Events[0].At.Equal(*tc.op.StartedAt) {
				t.Fatalf("events = %+v, want the sync's start first", r.Events)
			}
		})
	}
}

func TestObserveDatesASyncItDidNotWatch(t *testing.T) {
	got := Observe(shopTesting(ended("Succeeded", rev1, 72*time.Hour), "Healthy"), nil, now)[0]
	if e := got.Events[1]; !e.At.Equal(*before(72 * time.Hour)) || got.UpdatedAt.After(e.At) {
		t.Fatalf("applied at %s, want when the sync ended and not the time of the first look", e.At)
	}
}

func TestObserveKeepsImagesOfWhatRan(t *testing.T) {
	r := Observe(shopTesting(ended("Succeeded", rev1, time.Minute), "Healthy"), nil, now)[0]
	if !reflect.DeepEqual(r.Images, []string{"shop:2"}) {
		t.Fatalf("images = %v", r.Images)
	}
	if r := Observe(shopTesting(running(rev1), "Healthy"), nil, now)[0]; r.Images != nil {
		t.Fatalf("images = %v while the old version still runs", r.Images)
	}
}

func TestObserveFollowsRetriesThenBlocks(t *testing.T) {
	op := running(rev1)
	list := Observe(shopTesting(op, "Healthy"), nil, now)
	for n := int64(1); n <= 2; n++ {
		op.RetryCount = n
		list = Observe(shopTesting(op, "Healthy"), list, now)
		list = Observe(shopTesting(op, "Healthy"), list, now)
	}
	if r := list[0]; states(r) != "rolling-out retrying retrying" || *r.Retry != (Retry{2, 10}) {
		t.Fatalf("events = %s, retry = %+v; want one event per attempt", states(r), r.Retry)
	}
	op.Phase, op.FinishedAt = "Failed", &now
	list = Observe(shopTesting(op, "Healthy"), list, now)
	if len(list) != 1 || list[0].State != StateBlocked {
		t.Fatalf("releases = %+v, want one, blocked", list)
	}
}

func TestObserveRecoversAFailedRelease(t *testing.T) {
	op := ended("Succeeded", rev1, time.Minute)
	list := Observe(shopTesting(op, "Degraded"), nil, now)
	list = Observe(shopTesting(op, "Healthy"), list, now)
	if states(list[0]) != "rolling-out failed applied" {
		t.Fatalf("events = %s", states(list[0]))
	}
	list = Observe(shopTesting(op, "Degraded"), list, now)
	if list[0].State != StateApplied {
		t.Fatalf("state = %s: a crash after the release settled is not the release's", list[0].State)
	}
}

func TestObserveSyncAgainAtTheSameRevision(t *testing.T) {
	known := []Release{rel(rev1, StateApplied, time.Hour, nil)}
	byUser := ended("Succeeded", rev1, time.Minute)
	byUser.User = "me@example.com"
	for _, tc := range []struct {
		name string
		op   *kube.ArgoOperation
		want State
		evs  string
	}{
		{"self-heal running", running(rev1), StateApplied, "applied"},
		{"self-heal done", ended("Succeeded", rev1, time.Minute), StateApplied, "applied"},
		{"asked for by a person", byUser, StateApplied, "applied synced-again"},
		{"failing", ended("Failed", rev1, time.Minute), StateBlocked, "applied blocked"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := Observe(shopTesting(tc.op, "Healthy"), known, now)
			got = Observe(shopTesting(tc.op, "Healthy"), got, now)
			if len(got) != 1 || got[0].State != tc.want || states(got[0]) != tc.evs {
				t.Fatalf("releases = %+v, want one %s with events %q", got, tc.want, tc.evs)
			}
		})
	}
	if len(known[0].Events) != 1 {
		t.Fatal("Observe changed its input")
	}
}

func TestObserveGoingBackToAnOlderRevisionMakesItCurrent(t *testing.T) {
	known := []Release{rel(rev1, StateSuperseded, 2*time.Hour, nil), rel(rev2, StateApplied, time.Hour, nil)}
	got := Observe(shopTesting(ended("Succeeded", rev1, time.Minute), "Healthy"), known, now)
	if len(got) != 2 || got[1].Revision != rev1 || got[1].State != StateApplied {
		t.Fatalf("releases = %+v, want %s last and applied", got, rev1)
	}
}

func TestObserveReadsSyncsItMissed(t *testing.T) {
	a := shopTesting(ended("Succeeded", rev3, time.Minute), "Healthy")
	a.History = []kube.SyncRecord{{Revision: rev3, DeployedAt: before(time.Minute)}, {Revision: rev2, DeployedAt: before(time.Hour)}, {Revision: rev1, DeployedAt: before(5 * time.Hour)}, {Revision: ""}}
	got := Observe(a, nil, now)
	if len(got) != 3 || got[0].Revision != rev1 || got[1].Revision != rev2 || got[2].Revision != rev3 {
		t.Fatalf("releases = %+v, want all three, oldest first", got)
	}
	got = Observe(a, []Release{rel("4444444ddddddddddddd", StateApplied, 30*time.Minute, nil)}, now)
	if len(got) != 2 {
		t.Fatalf("releases = %+v: syncs older than the newest record were dropped on purpose", got)
	}
}

func TestObserveWithoutAnOperation(t *testing.T) {
	if got := Observe(shopTesting(nil, "Healthy"), nil, now); len(got) != 0 {
		t.Fatalf("releases = %+v", got)
	}
	old := ended("Succeeded", rev1, 3*time.Hour)
	if got := Observe(shopTesting(old, "Healthy"), []Release{rel(rev2, StateApplied, time.Hour, nil)}, now); len(got) != 1 {
		t.Fatalf("releases = %+v: an operation older than the newest record is not new", got)
	}
}

func TestFoldJoinsSyncsOfTheSameCommit(t *testing.T) {
	m := &Merge{SHA: "c1", PR: 5}
	a, b, c := rel(rev1, StateApplied, 3*time.Hour, m), rel(rev2, StateRollingOut, time.Hour, m), rel(rev3, StateApplied, time.Minute, &Merge{SHA: "c2"})
	out, gone := Fold([]Release{a, b, c})
	if len(out) != 2 || !reflect.DeepEqual(gone, []string{b.ID}) {
		t.Fatalf("out = %+v, gone = %v", out, gone)
	}
	if r := out[0]; r.ID != a.ID || !r.has(rev2) || r.State != StateRollingOut || states(r) != "applied synced-again" || !r.LastSyncAt.Equal(b.LastSyncAt) {
		t.Fatalf("joined = %+v", r)
	}
	for name, other := range map[string]*Merge{"unknown merge": nil, "no commit": {}} {
		if out, gone := Fold([]Release{rel(rev1, StateApplied, time.Hour, other), rel(rev2, StateApplied, time.Minute, other)}); len(out) != 2 || gone != nil {
			t.Fatalf("%s: folded %v", name, gone)
		}
	}
}

func TestSettleSupersedesWhatDidNotFinish(t *testing.T) {
	for state, want := range map[State]State{
		StateRollingOut: StateSuperseded, StateBackingUp: StateSuperseded, StateRetrying: StateSuperseded, StateBlocked: StateSuperseded,
		StateApplied: StateApplied, StateFailed: StateFailed, StateReverted: StateReverted,
	} {
		list := []Release{rel(rev1, state, time.Hour, nil), rel(rev2, state, time.Minute, nil)}
		Settle(list)
		if list[0].State != want || list[1].State != state {
			t.Errorf("%s: %s then %s, want %s then %s", state, list[0].State, list[1].State, want, state)
		}
	}
}

func TestSettleMarksWhatARollbackReverted(t *testing.T) {
	back := &Merge{SHA: "c3", PR: 9, Kind: KindRollback, RollbackOf: 7, By: "pin-promoter", At: *before(2 * time.Minute)}
	build := func(m *Merge) []Release {
		return []Release{rel(rev1, StateApplied, 3*time.Hour, &Merge{SHA: "c1", PR: 7}), rel(rev2, StateApplied, time.Hour, &Merge{SHA: "c2", PR: 8}), rel(rev3, StateApplied, time.Minute, m)}
	}
	list := build(back)
	Settle(list)
	Settle(list)
	if list[0].State != StateReverted || list[1].State != StateApplied || states(list[0]) != "applied reverted" {
		t.Fatalf("list = %+v, want only #7 reverted, once", list)
	}
	if e := list[0].Events[1]; e.Actor != "pin-promoter" || e.Detail != "rolled back by #9" {
		t.Fatalf("event = %+v", e)
	}
	for name, m := range map[string]*Merge{"unnamed": {SHA: "c3", Kind: KindRollback}, "no record of it": {SHA: "c3", Kind: KindRollback, RollbackOf: 1}} {
		list := build(m)
		Settle(list)
		if list[0].State != StateApplied || list[1].State != StateReverted {
			t.Errorf("%s: want the release just before the rollback reverted, got %s, %s", name, list[0].State, list[1].State)
		}
	}
}

func TestAttributePutsTheMergeFirst(t *testing.T) {
	r := rel(rev1, StateApplied, time.Hour, nil)
	r.Attribute(Merge{SHA: "c1", PR: 7, Title: "bump shop", By: "me", At: *before(2 * time.Hour)})
	if states(r) != "merged applied" || r.Events[0].Detail != "#7 bump shop" || r.Events[0].Actor != "me" || r.Merged.PR != 7 {
		t.Fatalf("release = %+v", r)
	}
}

func TestExpiredKeepsTheNewest(t *testing.T) {
	var list []Release
	for i := range KeepPerApp + 2 {
		list = append(list, rel(fmt.Sprintf("r%d", i), StateApplied, time.Hour, nil))
	}
	keep, gone := Expired(list)
	if len(keep) != KeepPerApp || keep[0].Revision != "r2" || len(gone) != 2 {
		t.Fatalf("kept %d from %s, gone %v", len(keep), keep[0].Revision, gone)
	}
}

func TestEventsAndMessagesAreBounded(t *testing.T) {
	r := rel(rev1, StateApplied, time.Hour, nil)
	for range 2 * maxEvents {
		r.addEvent(Event{At: now, State: "x", Detail: strings.Repeat("é", maxMessage)})
	}
	if len(r.Events) != maxEvents || r.Events[0].State != string(StateApplied) || len(r.Events[1].Detail) > maxMessage+5 {
		t.Fatalf("%d events, first %q", len(r.Events), r.Events[0].State)
	}
}
