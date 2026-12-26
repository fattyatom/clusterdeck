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
	"github.com/fattyatom/clusterdeck/internal/platform"
	"github.com/fattyatom/clusterdeck/internal/verify"
)

func with(r Release, change func(*Release)) Release { change(&r); return r }

func saved(file string) func(*Release) {
	return func(r *Release) { r.Backup = &Backup{State: BackupSaved, File: file, TakenAt: r.StartedAt} }
}

func backup(s BackupState) func(*Release) { return func(r *Release) { r.Backup = &Backup{State: s} } }

func check(s verify.State) func(*Release) { return func(r *Release) { r.Check = &Check{State: s} } }

var undo = &Merge{SHA: "u", Kind: KindRollback}

func TestPlanForARollback(t *testing.T) {
	good := rel(rev1, StateApplied, 3*time.Hour, nil)
	bad := func(changes ...func(*Release)) Release {
		r := rel(rev3, StateFailed, time.Hour, nil)
		for _, c := range changes {
			c(&r)
		}
		return r
	}
	mid := func(s State, changes ...func(*Release)) Release {
		r := rel(rev2, s, 2*time.Hour, nil)
		for _, c := range changes {
			c(&r)
		}
		return r
	}
	for name, tc := range map[string]struct {
		list     []Release
		to       string
		snapshot string
		noData   string
		withData bool
		refused  string
	}{
		"its own snapshot":                   {list: []Release{good, bad(saved("c"))}, to: rev1, snapshot: "c", withData: true},
		"no release needed a backup":         {list: []Release{good, bad(backup(BackupNotNeeded))}, to: rev1, noData: "changed the app's image"},
		"no hook":                            {list: []Release{good, bad(backup(BackupNoHook))}, to: rev1, noData: "takes no backup"},
		"a backup nobody read":               {list: []Release{good, bad()}, to: rev1, noData: "no backup is known from before testing-shop-3333333"},
		"over a failed release":              {list: []Release{good, mid(StateFailed, saved("b")), bad(saved("c"))}, to: rev1, snapshot: "b", withData: true},
		"over one whose checks failed":       {list: []Release{good, mid(StateApplied, check(verify.Failed), saved("b")), bad(saved("c"))}, to: rev1, snapshot: "b", withData: true},
		"over one whose backup is not known": {list: []Release{good, mid(StateSuperseded), bad(saved("c"))}, to: rev1, noData: "testing-shop-2222222"},
		"over one its backup stopped":        {list: []Release{good, mid(StateSuperseded, backup(BackupFailed)), bad(saved("c"))}, to: rev1, snapshot: "c", withData: true},
		"over one that changed no data":      {list: []Release{good, mid(StateSuperseded, backup(BackupNotNeeded)), bad(saved("c"))}, to: rev1, snapshot: "c", withData: true},
		"one that could not be verified ran": {list: []Release{good, mid(StateApplied, check(verify.Unverifiable)), bad(saved("c"))}, to: rev2, snapshot: "c", withData: true},
		"a blocked one: data is a choice":    {list: []Release{good, bad(saved("c"), func(r *Release) { r.State = StateBlocked })}, to: rev1, snapshot: "c"},
		"while backing up":                   {list: []Release{good, bad(func(r *Release) { r.State = StateBackingUp })}, refused: "still running"},
		"a rollback itself":                  {list: []Release{good, bad(func(r *Release) { r.Merged = undo })}, refused: "rollback itself"},
		"a data restore":                     {list: []Release{good, bad(func(r *Release) { r.Merged = &Merge{Kind: KindRestore} })}, refused: "rollback itself"},
		"nothing earlier":                    {list: []Release{bad()}, refused: "no earlier release"},
		"nothing earlier that ran":           {list: []Release{mid(StateFailed), bad()}, refused: "no earlier release"},
	} {
		t.Run(name, func(t *testing.T) {
			p, err := planFor(tc.list, len(tc.list)-1)
			if tc.refused != "" {
				if !errors.Is(err, kube.ErrInvalid) || !strings.Contains(err.Error(), tc.refused) {
					t.Fatalf("err = %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got := ""
			if p.Snapshot != nil {
				got = p.Snapshot.File
			}
			if p.Kind != PlanRollback || p.To.Revision != tc.to || got != tc.snapshot || p.WithData != tc.withData || p.Confirm != "testing/shop" || p.from != rev3 {
				t.Fatalf("plan = %+v (snapshot %q)", p, got)
			}
			if tc.noData == "" != (p.NoData == "") || !strings.Contains(p.NoData, tc.noData) {
				t.Fatalf("no data because %q", p.NoData)
			}
		})
	}
	if _, err := planFor([]Release{good, mid(StateApplied), bad()}, 1); !errors.Is(err, kube.ErrInvalid) {
		t.Fatalf("an older release: %v", err)
	}
	if p, _ := planFor([]Release{with(good, check(verify.Good)), bad()}, 1); p.Checked != verify.Good {
		t.Fatalf("checked = %q", p.Checked)
	}
}

func TestPlanForADataRestore(t *testing.T) {
	good := rel(rev1, StateApplied, 3*time.Hour, nil)
	reverted := with(rel(rev2, StateReverted, 2*time.Hour, nil), saved("b"))
	rolled := rel(rev3, StateApplied, time.Hour, undo)
	p, err := planFor([]Release{good, reverted, rolled}, 1)
	if err != nil || p.Kind != PlanRestore || p.To.ID != rolled.ID || p.from != rev3 || p.Snapshot.File != "b" || !p.WithData || p.Release != reverted.ID {
		t.Fatalf("plan = %+v, %v", p, err)
	}
	starting := with(with(rolled, saved("c")), func(r *Release) { r.State, r.Message = StateRollingOut, notHealthyYet+"Progressing" })
	if p, err := planFor([]Release{good, reverted, starting}, 1); err != nil || p.Snapshot.File != "b" {
		t.Fatalf("an older version that does not start must not have to time out first: %+v, %v", p, err)
	}
	skipped := with(rel("4444444", StateFailed, 150*time.Minute, nil), saved("skipped"))
	for name, tc := range map[string]struct {
		backTo string
		last   Release
		want   string
	}{
		"over a failed one":      {rev1[:7], reverted, "skipped"},
		"the last had no backup": {rev1[:7], with(reverted, backup(BackupNotNeeded)), "skipped"},
		"only the last":          {"4444444", reverted, "b"},
		"by pin-promoter":        {"", reverted, "b"},
		"no longer recorded":     {"9999999", reverted, ""},
	} {
		undone := with(rolled, func(r *Release) { r.Merged = &Merge{Kind: KindRollback, BackTo: tc.backTo} })
		p, err := planFor([]Release{with(good, saved("first")), skipped, tc.last, undone}, 2)
		got := ""
		if err == nil {
			got = p.Snapshot.File
		}
		if got != tc.want {
			t.Errorf("%s: snapshot %q, want %q (%v)", name, got, tc.want, err)
		}
	}
	folded := with(good, func(r *Release) { r.Revisions = []string{"5555555eeeeeeeeeeeee"} })
	undone := with(rolled, func(r *Release) { r.Merged = &Merge{Kind: KindRollback, BackTo: "5555555"} })
	if p, err := planFor([]Release{folded, skipped, reverted, undone}, 2); err != nil || p.Snapshot.File != "skipped" {
		t.Errorf("back to a later sync of the same release: %+v, %v", p, err)
	}

	for name, list := range map[string][]Release{
		"restored already":      {good, with(reverted, func(r *Release) { r.Restored = &Restored{} }), rolled},
		"restored by rollback":  {good, reverted, with(rolled, backup(BackupReplaced))},
		"no snapshot":           {good, with(reverted, backup(BackupNotNeeded)), rolled},
		"nothing known":         {good, with(reverted, func(r *Release) { r.Backup = nil }), rolled},
		"still rolling back":    {good, reverted, with(rolled, func(r *Release) { r.State = StateRollingOut })},
		"still syncing":         {good, reverted, with(with(rolled, saved("c")), func(r *Release) { r.State = StateRollingOut })},
		"its copy not read yet": {good, reverted, with(rolled, func(r *Release) { r.State, r.Message = StateRollingOut, notHealthyYet+"Progressing" })},
		"brought data back":     {good, reverted, with(with(rolled, backup(BackupReplaced)), func(r *Release) { r.State, r.Message = StateRollingOut, notHealthyYet+"Progressing" })},
		"not a rollback":        {good, reverted, with(rolled, func(r *Release) { r.Merged = nil })},
		"rolled back earlier":   {good, reverted, rel("4444444", StateReverted, 90*time.Minute, nil), rolled},
		"a release since":       {good, reverted, rolled, rel("4444444", StateApplied, time.Minute, nil)},
	} {
		if p, err := planFor(list, 1); !errors.Is(err, kube.ErrInvalid) {
			t.Errorf("%s: %+v, %v", name, p, err)
		}
	}
}

type fakeGit struct {
	rollbacks []gitops.Request
	restores  []gitops.RestoreRequest
	merged    []*gitops.PullRequest
	existing  bool
	openErr   error
	mergeErr  error
	during    func()
}

func (f *fakeGit) opened() (*gitops.PullRequest, error) {
	if f.during != nil {
		f.during()
	}
	if f.openErr != nil {
		return nil, f.openErr
	}
	return &gitops.PullRequest{Number: 9, URL: "https://github.com/x/y/pull/9", Existing: f.existing}, nil
}

func (f *fakeGit) RollBack(_ context.Context, req gitops.RestoreRequest) (*gitops.PullRequest, error) {
	if req.Snapshot == "" {
		f.rollbacks = append(f.rollbacks, req.Request)
	} else {
		f.restores = append(f.restores, req)
	}
	pr, err := f.opened()
	if err != nil || pr.Existing {
		return pr, err
	}
	f.merged = append(f.merged, pr)
	if f.mergeErr != nil {
		pr.Unmerged = f.mergeErr.Error()
	}
	return pr, nil
}

type rollable struct {
	*checked
	git     *fakeGit
	cluster *fakeCluster
	api     *commitsAPI
}

const goodID, currentID = "testing-shop-2222222", "testing-shop-1111111"

// rollableRecorder runs rev1 with a saved snapshot, an hour after rev2 ran well.
func rollableRecorder(t *testing.T) *rollable {
	t.Helper()
	c, f := hookedRecorder(t)
	f.backup(115*time.Second, snapshotLine(dump(now.Add(-110*time.Second)), "release"))
	if err := c.Store.Save(ctx, c.Namespace, rel(rev2, StateApplied, time.Hour, &Merge{SHA: sha2, PR: 7}), nil); err != nil {
		t.Fatal(err)
	}
	x := &rollable{checked: c, git: &fakeGit{}, cluster: f, api: c.Promotions.GitHub.(*commitsAPI)}
	x.api.other = map[string]any{}
	c.Git = x.git
	c.Pass(ctx)
	return x
}

func (x *rollable) request(data bool) platform.RollbackRequest {
	req := platform.RollbackRequest{To: goodID, Confirm: "testing/shop"}
	if data {
		req.Data = dump(now.Add(-110 * time.Second))
	}
	return req
}

func TestRollbackMergesWhatWasConfirmed(t *testing.T) {
	x := rollableRecorder(t)
	msg, err := x.Rollback(ctx, currentID, x.request(true), "me@example.com")
	if err != nil || !strings.Contains(msg, "Merged pull request #9") {
		t.Fatalf("%q, %v", msg, err)
	}
	want := gitops.RestoreRequest{ReleaseID: currentID, Snapshot: dump(now.Add(-110 * time.Second)),
		Request: gitops.Request{App: "shop-testing", Source: *x.argo.apps[0].Source, FromRevision: rev1, ToRevision: rev2, User: "me@example.com"}}
	if len(x.git.restores) != 1 || x.git.restores[0] != want || len(x.git.rollbacks) != 0 || len(x.git.merged) != 1 || x.git.merged[0].Number != 9 {
		t.Fatalf("git = %+v", x.git)
	}
	if !slices.Contains(x.cluster.asked, "may act in shop-testing") {
		t.Fatalf("asked %v", x.cluster.asked)
	}
	x.Pass(ctx)
	r := x.latest(t)
	last := r.Events[len(r.Events)-1]
	if last.State != EventRollbackAsked || last.Actor != "me@example.com" || !strings.HasPrefix(last.Detail, "#9 merged: back to 2222222, with the data from /backups/") {
		t.Fatalf("event = %+v", last)
	}
	n := len(r.Events)
	x.Pass(ctx)
	if len(x.latest(t).Events) != n {
		t.Fatal("the event was added twice")
	}
}

// A commit that changes nothing in the cluster, such as a moved file, never becomes a release.
func TestACommitArgoCDHasNothingToApplyForDoesNotStopARollback(t *testing.T) {
	for name, tc := range map[string]struct {
		sync, compared string
		refused        string
	}{
		"in sync with it":     {sync: "Synced", compared: "head"},
		"has yet to apply it": {sync: "OutOfSync", compared: "head", refused: "newer change"},
		"has not looked yet":  {sync: "Synced", compared: "before", refused: "newer change"},
	} {
		x := rollableRecorder(t)
		x.api.byPath[shopDir+"/testing"] = gitCommit("newer", 0, "me")
		x.api.byPath["before:"+shopDir+"/testing"] = gitCommit(sha1, 5*time.Minute, "me")
		x.argo.apps[0].Sync, x.argo.apps[0].Revision = tc.sync, tc.compared
		x.Pass(ctx)
		_, err := x.Rollback(ctx, currentID, x.request(true), "me")
		if tc.refused == "" && err != nil || tc.refused != "" && (!errors.Is(err, kube.ErrInvalid) || !strings.Contains(err.Error(), tc.refused)) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestRollbackWithoutDataLeavesItAlone(t *testing.T) {
	x := rollableRecorder(t)
	if _, err := x.Rollback(ctx, currentID, x.request(false), "me"); err != nil {
		t.Fatal(err)
	}
	want := gitops.Request{App: "shop-testing", Source: *x.argo.apps[0].Source, FromRevision: rev1, ToRevision: rev2, User: "me"}
	if len(x.git.rollbacks) != 1 || x.git.rollbacks[0] != want || len(x.git.restores) != 0 {
		t.Fatalf("git = %+v", x.git)
	}
}

func TestRollbackIsRefused(t *testing.T) {
	pullFrom := func(extra map[string]any) []any {
		p := map[string]any{"number": 12, "html_url": "https://github.com/x/y/pull/12"}
		for k, v := range extra {
			p[k] = v
		}
		return []any{p}
	}
	for name, tc := range map[string]struct {
		setup func(*rollable, *platform.RollbackRequest)
		user  string
		is    error
		says  string
	}{
		"nobody asked":          {user: "-", is: kube.ErrForbidden, says: "person"},
		"not confirmed":         {setup: func(_ *rollable, q *platform.RollbackRequest) { q.Confirm = "shop" }, says: "type testing/shop"},
		"another target":        {setup: func(_ *rollable, q *platform.RollbackRequest) { q.To = "testing-shop-0000000" }, says: "changed since"},
		"another snapshot":      {setup: func(_ *rollable, q *platform.RollbackRequest) { q.Data = "/backups/other" }, says: "changed since"},
		"namespace not allowed": {setup: func(x *rollable, _ *platform.RollbackRequest) { x.cluster.denied = kube.ErrForbidden }, is: kube.ErrForbidden, says: ""},
		"git moved on": {setup: func(x *rollable, _ *platform.RollbackRequest) {
			x.api.byPath[shopDir+"/testing"] = gitCommit("newer", 0, "me")
			x.api.byPath[x.argo.apps[0].Revision+":"+shopDir+"/testing"] = gitCommit(sha1, 5*time.Minute, "me")
		}, says: "newer change"},
		"git unreadable":   {setup: func(x *rollable, _ *platform.RollbackRequest) { x.api.fail = "/commits" }, is: errAny, says: "newest change could not be read"},
		"pulls unreadable": {setup: func(x *rollable, _ *platform.RollbackRequest) { x.api.fail = "/pulls" }, is: errAny, says: "open pull requests could not be read"},
		"pin-promoter rolls back": {setup: func(x *rollable, _ *platform.RollbackRequest) {
			x.api.other["/pulls"] = pullFrom(map[string]any{"labels": labels(LabelRollback), "body": footer(map[string]any{"path": shopDir + "/testing/kustomization.yaml"})})
		}, says: "#12 already"},
		"clusterdeck has one open": {setup: func(x *rollable, _ *platform.RollbackRequest) {
			x.api.other["/pulls"] = pullFrom(map[string]any{"head": map[string]any{"ref": gitops.BranchFor("shop-testing", rev1) + "0000000"}})
		}, says: "#12 already"},
		"git refuses": {setup: func(x *rollable, _ *platform.RollbackRequest) {
			x.git.openErr = fmt.Errorf("%w: same", gitops.ErrNoChange)
		}, says: "same"},
		"never on main": {setup: func(x *rollable, _ *platform.RollbackRequest) {
			x.git.openErr = fmt.Errorf("%w: not on main", gitops.ErrInvalid)
		}, says: "not on main"},
		"github fails": {setup: func(x *rollable, _ *platform.RollbackRequest) { x.git.openErr = errors.New("boom") }, is: errAny, says: "boom"},
	} {
		t.Run(name, func(t *testing.T) {
			x := rollableRecorder(t)
			q, user := x.request(true), "me"
			if tc.setup != nil {
				tc.setup(x, &q)
			}
			if tc.user == "-" {
				user = ""
			}
			_, err := x.Rollback(ctx, currentID, q, user)
			switch {
			case err == nil || !strings.Contains(err.Error(), tc.says):
				t.Fatalf("err = %v", err)
			case tc.is == errAny && errors.Is(err, kube.ErrInvalid), tc.is == nil && !errors.Is(err, kube.ErrInvalid), tc.is != nil && tc.is != errAny && !errors.Is(err, tc.is):
				t.Fatalf("wrong kind of error: %v", err)
			}
			if len(x.git.merged) != 0 || x.git.openErr == nil && len(x.git.restores)+len(x.git.rollbacks) != 0 {
				t.Fatalf("git was changed: %+v", x.git)
			}
		})
	}
}

var errAny = errors.New("not the user's fault")

func TestAnotherAppsPullRequestIsNoObstacle(t *testing.T) {
	x := rollableRecorder(t)
	x.api.other["/pulls"] = []any{
		map[string]any{"number": 1, "labels": labels(LabelRollback), "body": footer(map[string]any{"path": shopDir + "/production/kustomization.yaml"})},
		map[string]any{"number": 2, "labels": labels(LabelPromotion), "body": footer(map[string]any{"path": shopDir + "/testing/kustomization.yaml"})},
		map[string]any{"number": 3, "head": map[string]any{"ref": gitops.BranchFor("shop-testing-worker", rev1) + "0000000"}},
	}
	if _, err := x.Rollback(ctx, currentID, x.request(true), "me"); err != nil {
		t.Fatal(err)
	}
}

func TestOnlyOneRollbackAtATime(t *testing.T) {
	x := rollableRecorder(t)
	x.git.during = func() {
		x.git.during = nil
		if _, err := x.Rollback(ctx, currentID, x.request(true), "me"); !errors.Is(err, kube.ErrInvalid) || !strings.Contains(err.Error(), "another rollback") {
			t.Errorf("second click: %v", err)
		}
	}
	if _, err := x.Rollback(ctx, currentID, x.request(true), "me"); err != nil || len(x.git.merged) != 1 {
		t.Fatalf("%v, merged %d", err, len(x.git.merged))
	}
}

func TestAPullRequestThatExistedIsNotMerged(t *testing.T) {
	x := rollableRecorder(t)
	x.git.existing = true
	msg, err := x.Rollback(ctx, currentID, x.request(true), "me")
	if err != nil || len(x.git.merged) != 0 || !strings.Contains(msg, "nothing was merged") || !strings.Contains(msg, "/pull/9") {
		t.Fatalf("%q, %v, merged %d", msg, err, len(x.git.merged))
	}
}

func TestAMergeGitHubRefusesIsSaid(t *testing.T) {
	x := rollableRecorder(t)
	x.git.mergeErr = errors.New("checks are required")
	msg, err := x.Rollback(ctx, currentID, x.request(true), "me")
	if err != nil || !strings.Contains(msg, "not merged") || !strings.Contains(msg, "checks are required") || !strings.Contains(msg, "/pull/9") {
		t.Fatalf("%q, %v", msg, err)
	}
	x.Pass(ctx)
	r := x.latest(t)
	if last := r.Events[len(r.Events)-1]; !strings.HasPrefix(last.Detail, "#9 opened, not merged") {
		t.Fatalf("event = %+v", last)
	}
}

func TestAnUnattributedReleaseIsNotRolledBack(t *testing.T) {
	x := rollableRecorder(t)
	x.mu.Lock()
	x.view[0].Merged = nil
	x.mu.Unlock()
	if _, err := x.Rollback(ctx, currentID, x.request(true), "me"); !errors.Is(err, kube.ErrInvalid) || !strings.Contains(err.Error(), "not known yet") {
		t.Fatal(err)
	}
}

func TestRestoringOnlyTheData(t *testing.T) {
	x := rollableRecorder(t)
	x.mu.Lock()
	x.view[0].Merged.Kind = KindRollback
	saved("/backups/testing/shop/b.gz")(&x.view[1])
	x.view[1].State = StateReverted
	x.mu.Unlock()
	q := platform.RollbackRequest{To: currentID, Confirm: "testing/shop"}
	if _, err := x.Rollback(ctx, goodID, q, "me"); !errors.Is(err, kube.ErrInvalid) {
		t.Fatalf("without data: %v", err)
	}
	q.Data = "/backups/testing/shop/b.gz"
	if _, err := x.Rollback(ctx, goodID, q, "me"); err != nil {
		t.Fatal(err)
	}
	got := x.git.restores[0]
	if !got.DataOnly || got.ReleaseID != goodID || got.FromRevision != rev1 || got.ToRevision != "" || got.Snapshot != q.Data {
		t.Fatalf("request = %+v", got)
	}
}

func TestOffersNameOnlyWhatCanBeDone(t *testing.T) {
	x := rollableRecorder(t)
	offers := func() map[string]Offer { return x.Releases([]string{"shop-testing"}).Offers }
	if got := offers(); len(got) != 1 || got[currentID] != (Offer{Kind: PlanRollback, To: rev2, Namespace: "shop-testing"}) {
		t.Fatalf("offers = %+v", got)
	}
	if offers()[currentID].CanAct {
		t.Error("the recorder does not know who asks, so it must not say that they may act")
	}
	if got := x.Releases([]string{"other"}).Offers; got == nil || len(got) != 0 {
		t.Fatalf("another app: %+v", got)
	}
	if p, err := x.Plan(currentID); err != nil || p.To.ID != goodID {
		t.Fatalf("plan = %+v, %v", p, err)
	}
	if _, err := x.Plan("testing-shop-nope"); !errors.Is(err, kube.ErrInvalid) {
		t.Fatalf("unknown release: %v", err)
	}
	peer := with(rel(rev1, StateApplied, time.Minute, nil), func(r *Release) { r.Env, r.ID = EnvProduction, "production-shop-1111111" })
	x.mu.Lock()
	x.view = append(x.view, peer)
	x.mu.Unlock()
	if _, err := x.Plan(peer.ID); !errors.Is(err, kube.ErrInvalid) {
		t.Fatalf("the other environment's release: %v", err)
	}
	x.argo.apps[0].Source = &gitops.Source{RepoURL: "https://github.com/else/where", Path: "shop/testing"}
	x.Pass(ctx)
	if got := offers(); len(got) != 0 {
		t.Fatalf("a repository clusterdeck does not follow: %+v", got)
	}
	x.Git = nil
	if _, err := x.Plan(currentID); !errors.Is(err, kube.ErrInvalid) || len(offers()) != 0 {
		t.Fatalf("without git: %v", err)
	}
}

func TestADataRestoreDoesNotRevertTheRollback(t *testing.T) {
	var m Merge
	var p pull
	p.Head.Ref = gitops.BranchFor("shop-testing", rev1) + "data"
	m.classify(p)
	if m.Kind != KindRestore {
		t.Fatalf("kind = %q", m.Kind)
	}
	p.Head.Ref = gitops.BranchFor("shop-testing", rev1) + "2222222-data"
	m.classify(p)
	if m.Kind != KindRollback || m.BackTo != "2222222" {
		t.Fatalf("a rollback with data: %+v", m)
	}
	p.Head.Ref = gitops.BranchFor("shop-testing", rev1) + "3333333"
	if m.classify(p); m.BackTo != "3333333" {
		t.Fatalf("a rollback: %+v", m)
	}
	list := []Release{rel(rev1, StateApplied, time.Hour, undo), rel(rev2, StateApplied, time.Minute, &Merge{Kind: KindRestore})}
	Settle(list)
	if list[0].State != StateApplied {
		t.Fatalf("the rollback became %s", list[0].State)
	}
}

func TestTheDialogOfARollback(t *testing.T) {
	at := now.Add(-time.Hour)
	p := Plan{Kind: PlanRollback, Confirm: "testing/shop", To: Target{ID: goodID, Revision: rev2 + "2222222", Images: []string{"example/shop:1"}},
		Snapshot: &Snapshot{File: "/backups/a.gz", TakenAt: at}, WithData: true, Checked: verify.Good}
	ask := p.Ask()
	v := ask.Versions[0]
	if ask.Title != "Roll back" || ask.Confirm != "testing/shop" || v.ID != goodID || v.Name != "2222222" || !v.Chosen || v.Warning != "" || !strings.Contains(v.Merge, "merges it right away") {
		t.Errorf("%+v", ask)
	}
	keep, old := v.Data[0], v.Data[1]
	if keep.ID != "" || keep.Chosen || old.ID != "/backups/a.gz" || !old.Chosen || !old.At.Equal(at) || !strings.Contains(old.Warnings[0], "is lost") {
		t.Errorf("data = %+v", v.Data)
	}

	p.WithData = false
	if d := p.Ask().Versions[0].Data; !d[0].Chosen || d[1].Chosen {
		t.Errorf("a blocked release must leave the data alone unless asked: %+v", d)
	}
	p.Snapshot, p.NoData, p.Checked = nil, "this app takes no backup before a release", ""
	v = p.Ask().Versions[0]
	if len(v.Data) != 1 || !v.Data[0].Chosen || v.DataNote != "Its data can't go back: this app takes no backup before a release." || v.Warning != "The health checks never confirmed that 2222222 ran well." {
		t.Errorf("without a snapshot, never checked: %+v", v)
	}
}

func TestTheDialogOfADataRestore(t *testing.T) {
	p := Plan{Kind: PlanRestore, To: Target{ID: goodID, Revision: "v1.2.3"}, Snapshot: &Snapshot{File: "/backups/a.gz", TakenAt: now}, WithData: true}
	ask := p.Ask()
	v := ask.Versions[0]
	if ask.Title != "Restore data" || v.Name != "Stay on v1.2.3" || v.Warning != "" || len(v.Data) != 1 || !v.Data[0].Chosen || v.DataNote != "" {
		t.Errorf("%+v", ask)
	}
	if strings.Contains(v.Data[0].Warnings[0], "version and settings") {
		t.Errorf("only the data goes back: %v", v.Data[0].Warnings)
	}
}
