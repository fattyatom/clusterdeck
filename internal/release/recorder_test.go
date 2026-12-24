package release

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/fattyatom/clusterdeck/internal/kube"
)

type fakeArgo struct {
	apps []kube.ArgoApplication
	err  error
}

func (f *fakeArgo) ArgoApplications(context.Context) ([]kube.ArgoApplication, error) {
	return f.apps, f.err
}

var ctx = context.Background()

func recorder(argo *fakeArgo, api GitHub) (*Recorder, *fake.Clientset) {
	cs := fake.NewSimpleClientset()
	r := &Recorder{Argo: argo, Store: ConfigMaps{cs}, Env: EnvTesting, Namespace: "deck-testing", PeerNamespace: "deck", Now: func() time.Time { return now }}
	if api != nil {
		r.Promotions = withAPI(api)
	}
	return r, cs
}

func records(t *testing.T, cs *fake.Clientset, ns string) []string {
	t.Helper()
	list, err := cs.CoreV1().ConfigMaps(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, cm := range list.Items {
		out = append(out, cm.Name)
	}
	return out
}

func writes(cs *fake.Clientset) int {
	n := 0
	for _, a := range cs.Actions() {
		if a.GetVerb() != "list" {
			n++
		}
	}
	return n
}

func TestPassRecordsOnlyItsOwnEnvironment(t *testing.T) {
	prod := shopTesting(ended("Succeeded", rev2, time.Minute), "Healthy")
	prod.Name, prod.Source = "shop", nil
	prod.Destination = "shop"
	r, cs := recorder(&fakeArgo{apps: []kube.ArgoApplication{shopTesting(ended("Succeeded", rev1, time.Minute), "Healthy"), prod}}, nil)
	r.Pass(ctx)
	if got := records(t, cs, ""); !slices.Equal(got, []string{"release-testing-shop-1111111"}) {
		t.Fatalf("records = %v", got)
	}
	cm, _ := cs.CoreV1().ConfigMaps("deck-testing").Get(ctx, "release-testing-shop-1111111", metav1.GetOptions{})
	if cm.Labels[RoleLabel] != RoleRelease || cm.Labels["app.kubernetes.io/instance"] != "" || len(cm.Annotations) != 0 {
		t.Fatalf("labels = %v, annotations = %v; a record must not look like Argo CD's own", cm.Labels, cm.Annotations)
	}
	before := writes(cs)
	r.Pass(ctx)
	if writes(cs) != before {
		t.Fatal("a pass that changed nothing wrote to the cluster")
	}
}

func TestPassShowsThePeersReleasesWithoutWritingThem(t *testing.T) {
	r, cs := recorder(&fakeArgo{apps: []kube.ArgoApplication{shopTesting(ended("Succeeded", rev1, time.Minute), "Healthy")}}, nil)
	peer := rel(rev2, StateRollingOut, time.Hour, nil)
	peer.ID, peer.Env, peer.Application = "production-shop-2222222", EnvProduction, "shop"
	lying := rel(rev3, StateApplied, time.Hour, nil)
	store := ConfigMaps{cs}
	store.Save(ctx, "deck", peer, nil)
	store.Save(ctx, "deck", lying, nil)
	before := writes(cs)
	r.Pass(ctx)
	got := r.Releases([]string{"shop", "shop-testing"})
	if len(got.Releases) != 2 || got.Releases[0].Env != EnvTesting || got.Releases[1].ID != peer.ID || got.Releases[1].State != StateRollingOut || got.Env != EnvTesting {
		t.Fatalf("releases = %+v, want its own then the peer's production record, untouched", got.Releases)
	}
	if writes(cs) != before+1 {
		t.Fatal("the peer's records must not be written")
	}
	if got := r.Releases([]string{"shop"}); len(got.Releases) != 1 {
		t.Fatalf("releases of one application = %+v", got.Releases)
	}
}

func TestPassSurvivesARestart(t *testing.T) {
	argo := &fakeArgo{apps: []kube.ArgoApplication{shopTesting(running(rev1), "Healthy")}}
	r, cs := recorder(argo, nil)
	r.Pass(ctx)
	argo.apps[0].Operation = ended("Succeeded", rev1, time.Minute)
	again := &Recorder{Argo: argo, Store: ConfigMaps{cs}, Env: EnvTesting, Namespace: "deck-testing", Now: r.Now}
	again.Pass(ctx)
	got := again.Releases([]string{"shop-testing"}).Releases
	if len(got) != 1 || states(got[0].Release) != "rolling-out applied" {
		t.Fatalf("releases = %+v, want the timeline to continue", got)
	}
}

func TestPassKeepsWhatItCannotSave(t *testing.T) {
	argo := &fakeArgo{apps: []kube.ArgoApplication{shopTesting(running(rev1), "Healthy")}}
	r, cs := recorder(argo, nil)
	refuse := true
	tries := 0
	cs.PrependReactor("create", "configmaps", func(k8stesting.Action) (bool, runtime.Object, error) {
		tries++
		return refuse, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "configmaps"}, "x", errors.New("no"))
	})
	r.Pass(ctx)
	got := r.Releases([]string{"shop-testing"})
	if len(got.Releases) != 1 || !strings.Contains(strings.Join(got.Notices, " "), "records not saved") {
		t.Fatalf("list = %+v, want the release and a notice", got)
	}
	argo.apps[0].Operation = ended("Succeeded", rev1, time.Minute)
	refuse = false
	r.Pass(ctx)
	got = r.Releases([]string{"shop-testing"})
	if len(got.Releases) != 1 || states(got.Releases[0].Release) != "rolling-out applied" || len(got.Notices) != 0 || len(records(t, cs, "deck-testing")) != 1 {
		t.Fatalf("list = %+v, want the unsaved timeline continued and saved", got)
	}
}

func TestPassStopsWritingAfterARefusal(t *testing.T) {
	a, b := shopTesting(running(rev1), "Healthy"), shopTesting(running(rev2), "Healthy")
	b.Name, b.Source = "web-testing", nil
	r, cs := recorder(&fakeArgo{apps: []kube.ArgoApplication{a, b}}, nil)
	tries := 0
	cs.PrependReactor("create", "configmaps", func(k8stesting.Action) (bool, runtime.Object, error) {
		tries++
		return true, nil, errors.New("no")
	})
	r.Pass(ctx)
	if tries != 1 || len(r.unsaved) != 2 {
		t.Fatalf("%d tries, %d unsaved; want one try and both kept", tries, len(r.unsaved))
	}
}

func TestPassAConflictIsReadAgain(t *testing.T) {
	argo := &fakeArgo{apps: []kube.ArgoApplication{shopTesting(running(rev1), "Healthy")}}
	r, cs := recorder(argo, nil)
	r.Pass(ctx)
	argo.apps[0].Operation = ended("Succeeded", rev1, time.Minute)
	conflict := true
	cs.PrependReactor("update", "configmaps", func(k8stesting.Action) (bool, runtime.Object, error) {
		return conflict, nil, apierrors.NewConflict(schema.GroupResource{Resource: "configmaps"}, "x", errors.New("changed"))
	})
	r.Pass(ctx)
	if len(r.unsaved) != 0 || len(r.Releases([]string{"shop-testing"}).Notices) != 0 {
		t.Fatal("a conflict means someone else wrote: read again, do not insist")
	}
	conflict = false
	r.Pass(ctx)
	if s, _ := r.Store.List(ctx, "deck-testing"); s[0].Release.State != StateApplied {
		t.Fatalf("stored = %+v", s)
	}
}

func TestPassKeepsTheViewWhenASourceFails(t *testing.T) {
	argo := &fakeArgo{apps: []kube.ArgoApplication{shopTesting(running(rev1), "Healthy")}}
	r, cs := recorder(argo, nil)
	r.Pass(ctx)
	argo.err = errors.New("argo down")
	r.Pass(ctx)
	if got := r.Releases([]string{"shop-testing"}); len(got.Releases) != 1 || !strings.Contains(got.Notices[0], "argo down") {
		t.Fatalf("list = %+v", got)
	}
	argo.err = nil
	cs.PrependReactor("list", "configmaps", func(a k8stesting.Action) (bool, runtime.Object, error) {
		return a.GetNamespace() == "deck", nil, errors.New("peer down")
	})
	r.Pass(ctx)
	if got := r.Releases([]string{"shop-testing"}); len(got.Releases) != 1 || !strings.Contains(got.Notices[0], "peer down") {
		t.Fatalf("list = %+v", got)
	}
	cs.PrependReactor("list", "configmaps", func(k8stesting.Action) (bool, runtime.Object, error) { return true, nil, errors.New("api down") })
	r.Pass(ctx)
	if got := r.Releases([]string{"shop-testing"}); len(got.Releases) != 1 || !strings.Contains(got.Notices[0], "api down") {
		t.Fatalf("list = %+v", got)
	}
}

func TestPassFoldsASyncThatChangedNothing(t *testing.T) {
	api := &commitsAPI{byPath: map[string]any{shopDir + "/testing": gitCommit("c1", 5*time.Hour, "me")}}
	argo := &fakeArgo{apps: []kube.ArgoApplication{shopTesting(ended("Succeeded", rev1, time.Hour), "Healthy")}}
	r, cs := recorder(argo, api)
	r.Pass(ctx)
	argo.apps[0].Operation = ended("Succeeded", rev2, time.Minute)
	r.Pass(ctx)
	r.Pass(ctx)
	got := r.Releases([]string{"shop-testing"}).Releases
	if len(got) != 1 || got[0].Revision != rev1 || states(got[0].Release) != "merged rolling-out applied synced-again" {
		t.Fatalf("releases = %+v, want one that notes the second sync", got)
	}
	if n := len(records(t, cs, "deck-testing")); n != 1 {
		t.Fatalf("%d records", n)
	}
}

func TestPassDoesNotRewriteAFailedReleaseWithoutImages(t *testing.T) {
	a := shopTesting(ended("Succeeded", rev1, time.Minute), "Degraded")
	a.Images = []string{}
	r, cs := recorder(&fakeArgo{apps: []kube.ArgoApplication{a}}, nil)
	r.Pass(ctx)
	before := writes(cs)
	r.Pass(ctx)
	if writes(cs) != before {
		t.Fatal("nothing changed, yet the record was written again")
	}
}

func TestPassDeletesWhatExpired(t *testing.T) {
	r, cs := recorder(&fakeArgo{}, nil)
	for i := range KeepPerApp + 1 {
		x := rel(strings.Repeat(string(rune('a'+i)), 5), StateApplied, time.Duration(50-i)*time.Hour, nil)
		ConfigMaps{cs}.Save(ctx, "deck-testing", x, nil)
	}
	r.Pass(ctx)
	got := records(t, cs, "deck-testing")
	if len(got) != KeepPerApp || slices.Contains(got, "release-testing-shop-aaaaa") {
		t.Fatalf("records = %v, want the oldest gone", got)
	}
}

func TestLookupsAreBoundedAndRetriedLater(t *testing.T) {
	a := shopTesting(ended("Succeeded", rev1, time.Minute), "Healthy")
	for i := range lookupsPerPass + 2 {
		a.History = append(a.History, kube.SyncRecord{Revision: strings.Repeat(string(rune('a'+i)), 12), DeployedAt: before(time.Duration(i+1) * time.Hour)})
	}
	api := &commitsAPI{fail: "/none"}
	r, _ := recorder(&fakeArgo{apps: []kube.ArgoApplication{a}}, api)
	r.Pass(ctx)
	if len(api.calls) != 2*lookupsPerPass || !strings.Contains(api.calls[0], "sha="+rev1) {
		t.Fatalf("%d calls starting %v, want %d releases asked about, newest first", len(api.calls), api.calls[0], lookupsPerPass)
	}
	r.Pass(ctx)
	r.Pass(ctx)
	n := len(api.calls)
	if n != 2*(lookupsPerPass+3) {
		t.Fatalf("%d calls, want each release asked about once", n)
	}
	r.Now = func() time.Time { return now.Add(lookupRetry) }
	r.Pass(ctx)
	if len(api.calls) == n {
		t.Fatal("a release without a merge is never asked about again")
	}
}

func TestLookupFailureIsANotice(t *testing.T) {
	r, _ := recorder(&fakeArgo{apps: []kube.ArgoApplication{shopTesting(running(rev1), "Healthy")}}, &commitsAPI{fail: "/commits"})
	r.Pass(ctx)
	if got := r.Releases([]string{"shop-testing"}); len(got.Releases) != 1 || len(got.Notices) != 1 || !strings.Contains(got.Notices[0], "who merged") {
		t.Fatalf("list = %+v", got)
	}
}

func TestActivityShowsWhatMovesOrJustDid(t *testing.T) {
	r, cs := recorder(&fakeArgo{}, nil)
	r.Promotions = promotions(baseAPI())
	for id, x := range map[string]Release{
		"new":        rel("new", StateApplied, time.Hour, nil),
		"old":        rel("old", StateApplied, 25*time.Hour, nil),
		"failed":     rel("failed", StateFailed, 48*time.Hour, nil),
		"superseded": rel("superseded", StateSuperseded, time.Hour, nil),
		"reverted":   rel("reverted", StateReverted, 2*time.Hour, nil),
	} {
		x.App, x.Application = id, id
		ConfigMaps{cs}.Save(ctx, "deck-testing", x, nil)
	}
	r.Pass(ctx)
	if first := r.Activity(ctx); len(first.Releases) != 3 || !first.Refreshing || first.PullsAt != nil || first.Queued == nil || first.Merged == nil {
		t.Fatalf("first view = %+v, want the releases at once and the pull requests on their way", first)
	}
	settle(r.Promotions)
	got := r.Activity(ctx)
	if got.Refreshing || got.PullsAt == nil || !got.PullsAt.Equal(now) {
		t.Fatalf("refreshing = %v, pulls read at %v; want them read at %v", got.Refreshing, got.PullsAt, now)
	}
	var ids []string
	for _, x := range got.Releases {
		ids = append(ids, x.App)
	}
	if !slices.Equal(ids, []string{"new", "reverted", "failed"}) {
		t.Fatalf("releases = %v", ids)
	}
	if len(got.Queued) != 1 || got.Queued[0].PR != 101 || len(got.Merged) != 1 || got.Merged[0].PR != 90 {
		t.Fatalf("queued = %+v, merged = %+v", got.Queued, got.Merged)
	}
	if want := []string{ID(EnvTesting, "shop", "failed"), "pr-90", "pr-101", ID(EnvTesting, "shop", "new"), ID(EnvTesting, "shop", "reverted")}; !slices.Equal(lineKeys(got), want) {
		t.Fatalf("lines = %v, want %v", lineKeys(got), want)
	}
}

func TestActivityNamesAppsArgoCDHasNotSettled(t *testing.T) {
	changed := *before(time.Minute)
	argo := &fakeArgo{apps: []kube.ArgoApplication{
		{Name: "drifted-testing", Namespace: "argocd", Sync: "OutOfSync", Health: "Healthy", Revision: "fedcba9876", Changed: &changed},
		{Name: "syncing-testing", Sync: "Synced", Health: "Healthy", OperationPhase: "Running"},
		{Name: "broken", Sync: "Synced", Health: "Degraded"},
		{Name: "fine", Sync: "Synced", Health: "Healthy"},
		{Name: "silent"},
		{Name: "parked-testing", Sync: "Synced", Health: "Suspended"},
		{Name: "parked-drifted-testing", Sync: "OutOfSync", Health: "Suspended"},
		{Name: "blocked-testing", Sync: "OutOfSync", Health: "Healthy"},
		{Name: "recovered-testing", Sync: "Synced", Health: "Degraded"},
	}}
	r, cs := recorder(argo, nil)
	save := func(app, rev string, state State, ago time.Duration) {
		x := rel(rev, state, ago, nil)
		x.ID, x.App, x.Application = ID(EnvTesting, app, rev), app, app+"-testing"
		ConfigMaps{cs}.Save(ctx, "deck-testing", x, nil)
	}
	save("drifted", "1", StateApplied, 48*time.Hour)
	save("blocked", "1", StateBlocked, time.Hour)
	save("recovered", "1", StateFailed, 50*time.Hour)
	save("recovered", "2", StateApplied, 48*time.Hour)
	if got := r.Activity(ctx); got.Unsettled == nil {
		t.Fatal("unsettled = null before the first pass, want an empty list")
	}
	r.Pass(ctx)
	got := map[string]Row{}
	for _, row := range r.Activity(ctx).Unsettled {
		got[row.Argo.Application] = row
	}
	want := map[string]Row{
		"drifted-testing":        {App: "drifted", Env: EnvTesting, WaitingOn: WaitSync, Health: "Healthy"},
		"syncing-testing":        {App: "syncing", Env: EnvTesting, WaitingOn: WaitSync, Health: "Healthy"},
		"parked-drifted-testing": {App: "parked-drifted", Env: EnvTesting, WaitingOn: WaitSync, Health: "Suspended"},
		"broken":                 {App: "broken", Env: EnvProduction, WaitingOn: WaitHealth, Health: "Degraded"},
		"recovered-testing":      {App: "recovered", Env: EnvTesting, WaitingOn: WaitHealth, Health: "Degraded"},
	}
	if len(got) != len(want) {
		t.Fatalf("unsettled = %+v, want %d: not the settled, the parked, the silent, or one its newest release already explains", got, len(want))
	}
	for name, w := range want {
		g := got[name]
		if g.App != w.App || g.Env != w.Env || g.WaitingOn != w.WaitingOn || g.Health != w.Health || g.Kind != KindSync {
			t.Errorf("%s = %+v, want %+v", name, g, w)
		}
	}
	if d := got["drifted-testing"]; d.Since == nil || !d.Since.Equal(changed) || d.Argo.Sync != "OutOfSync" || d.Argo.Namespace != "argocd" || d.To != "fedcba9" {
		t.Errorf("drifted = %+v, want its revision, sync state and when it changed", d)
	}
}

func TestActivityWithoutGitHub(t *testing.T) {
	r, _ := recorder(&fakeArgo{err: errors.New("x")}, nil)
	if got := r.Activity(ctx); got.Queued == nil || got.Merged == nil || got.Releases == nil || got.Lines == nil || got.Refreshing {
		t.Fatalf("activity = %+v, want empty lists, not null", got)
	}
}

func TestStoreSkipsWhatItCannotRead(t *testing.T) {
	cs := fake.NewSimpleClientset()
	for name, data := range map[string]string{"release-broken": "{", "release-renamed": `{"id":"other"}`} {
		cs.CoreV1().ConfigMaps("d").Create(ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{RoleLabel: RoleRelease}}, Data: map[string]string{recordKey: data}}, metav1.CreateOptions{})
	}
	if got, err := (ConfigMaps{cs}).List(ctx, "d"); err != nil || len(got) != 0 {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestRunRecordsUntilStopped(t *testing.T) {
	r, _ := recorder(&fakeArgo{apps: []kube.ArgoApplication{shopTesting(running(rev1), "Healthy")}}, nil)
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	r.Run(stopped, time.Hour)
	if len(r.Releases([]string{"shop-testing"}).Releases) != 1 {
		t.Fatal("Run must record at once, not after the first interval")
	}
}
