package release

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/fattyatom/clusterdeck/internal/platform"
	"github.com/fattyatom/clusterdeck/internal/verify"
)

func lineKeys(a Activity) []string {
	var out []string
	for _, l := range a.Lines {
		out = append(out, l.Key)
	}
	return out
}

// moved is a release of its own application, unless changed.
func moved(id string, state State, minutes int, change func(*Release)) Release {
	r := rel("0123456789abcdef", state, time.Duration(minutes)*time.Minute, nil)
	r.ID, r.App, r.Application, r.Events = id, id, id+"-testing", nil
	if change != nil {
		change(&r)
	}
	return r
}

func checkedAs(s verify.State) func(*Release) {
	return func(r *Release) { r.Check = &Check{State: s, Reasons: []string{"why"}} }
}

func activityOf(releases []Release, a Activity) Activity {
	a.Releases = shown(releases, now)
	a.Lines = a.lines()
	return a
}

func seconds(n int64) *int64 { return &n }

func TestLinesPutWhatMovesFirstAndWhatIsDoneLast(t *testing.T) {
	got := activityOf([]Release{
		moved("done", StateApplied, 1, nil), moved("good", StateApplied, 2, checkedAs(verify.Good)), moved("moving", StateRollingOut, 5, nil),
		moved("bad", StateApplied, 50, checkedAs(verify.Failed)), moved("checking", StateApplied, 60, checkedAs(verify.Verifying)),
		moved("undone", StateReverted, 70, nil), moved("stuck", StateBlocked, 90, nil),
	}, Activity{
		Merged:    []Row{{PR: 8, Since: before(9 * time.Minute)}, {PR: 9, Since: before(3 * time.Minute)}},
		Queued:    []Row{{PR: 5, Since: before(200 * time.Minute)}},
		Unsettled: []Row{{WaitingOn: WaitSync, Argo: &Argo{Namespace: "argocd", Application: "quiet"}}, {WaitingOn: WaitSync, Since: before(2 * time.Minute), Argo: &Argo{Namespace: "argocd", Application: "drifted"}}},
	})
	want := []string{"argo-argocd/drifted", "moving", "bad", "checking", "stuck", "argo-argocd/quiet", "pr-9", "pr-8", "pr-5", "done", "good", "undone"}
	if !slices.Equal(lineKeys(got), want) {
		t.Errorf("lines = %v\nwant    %v", lineKeys(got), want)
	}
}

func TestAFailureStaysOnTopUntilANewerReleaseWasApplied(t *testing.T) {
	shop := func(r Release) Release { r.Application = "shop"; return r }
	old := shop(moved("old", StateApplied, 60, checkedAs(verify.Failed)))
	for name, tc := range map[string]struct {
		newer *Release
		want  []string
	}{
		"alone":               {nil, []string{"old", "pr-9"}},
		"replaced by a good":  {ptr(shop(moved("new", StateApplied, 5, checkedAs(verify.Good)))), []string{"pr-9", "new", "old"}},
		"replaced by a bad":   {ptr(shop(moved("new", StateFailed, 5, nil))), []string{"new", "pr-9", "old"}},
		"newer is under way":  {ptr(shop(moved("new", StateRollingOut, 5, nil))), []string{"new", "old", "pr-9"}},
		"newer is blocked":    {ptr(shop(moved("new", StateBlocked, 5, nil))), []string{"new", "old", "pr-9"}},
		"another application": {ptr(moved("other", StateApplied, 5, nil)), []string{"old", "pr-9", "other"}},
	} {
		list := []Release{old}
		if tc.newer != nil {
			list = []Release{*tc.newer, old}
		}
		if got := lineKeys(activityOf(list, Activity{Merged: []Row{{PR: 9}}})); !slices.Equal(got, tc.want) {
			t.Errorf("%s = %v, want %v", name, got, tc.want)
		}
	}
}

func ptr[T any](v T) *T { return &v }

func TestAReleaseLineSaysWhatChangedAndWhy(t *testing.T) {
	m := &Merge{PR: 7, URL: "https://github.com/acme/infra/pull/7", By: "alex", From: "1", To: "2", Title: "bump"}
	watch := []Row{{PR: 7, WatchRemainingS: seconds(2280)}}
	merged := func(r *Release) { r.Merged = m }
	got := activityOf([]Release{moved("a", StateApplied, 1, merged)}, Activity{Merged: watch}).Lines
	want := []Line{{Key: "a", Status: mark("✓", "applied", platform.Good), App: "a", Env: EnvTesting, Application: "a-testing", Revision: "0123456",
		Change: "1 → 2", PR: 7, URL: m.URL, By: "alex", Detail: "watch · 38m left", part: partSettled, At: before(time.Minute)}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("line = %+v\nwant   %+v", got, want)
	}
	for name, tc := range map[string]struct {
		change func(*Release)
		want   string
	}{
		"its message first":               {func(r *Release) { merged(r); checkedAs(verify.Failed)(r); r.Message = "Degraded" }, "Degraded"},
		"then its check":                  {func(r *Release) { merged(r); checkedAs(verify.Failed)(r) }, "why"},
		"not a check cut short":           {func(r *Release) { merged(r); checkedAs(CheckReplaced)(r) }, "watch · 38m left"},
		"nor one of a release not in use": {func(r *Release) { merged(r); checkedAs(verify.Failed)(r); r.State = StateReverted }, "watch · 38m left"},
	} {
		if got := activityOf([]Release{moved("a", StateApplied, 1, tc.change)}, Activity{Merged: watch}).Lines[0].Detail; got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
	if got := change("", "2", "bump"); got != "bump" {
		t.Errorf("without both versions the title counts, got %q", got)
	}
	if a, b := revisionLabel(""), revisionLabel("v1.16.2-RC.1"); a != "–" || b != "v1.16.2-RC.1" {
		t.Errorf("revisions = %q, %q", a, b)
	}
}

func TestAMergeSaysWhetherItReachedArgoCD(t *testing.T) {
	m := Row{PR: 9, Since: before(10 * time.Minute), WatchRemainingS: seconds(600), Argo: &Argo{Application: "a-testing"}}
	without := func(change func(*Row)) Row { r := m; change(&r); return r }
	for name, tc := range map[string]struct {
		m        Row
		releases []Release
		want     string
	}{
		"no release":            {m, nil, "waiting for Argo CD"},
		"only an older release": {m, []Release{moved("a", StateApplied, 20, nil)}, "waiting for Argo CD"},
		"another application":   {m, []Release{moved("b", StateApplied, 5, nil)}, "waiting for Argo CD"},
		"a newer release":       {m, []Release{moved("a", StateApplied, 5, nil)}, "watch · 10m left"},
		"not in Argo CD":        {without(func(r *Row) { r.Argo = nil }), nil, "watch · 10m left"},
		"no watch":              {without(func(r *Row) { r.Argo, r.WatchRemainingS = nil, nil }), nil, ""},
	} {
		if got := activityOf(tc.releases, Activity{Merged: []Row{tc.m}}).Lines[0]; got.Key != "pr-9" || got.Detail != tc.want {
			t.Errorf("%s: %s %q, want %q", name, got.Key, got.Detail, tc.want)
		}
	}
}

func TestAQueuedPullRequestSaysWhatItWaitsOn(t *testing.T) {
	for name, tc := range map[string]struct {
		r      Row
		detail string
		status Mark
		gates  []Gate
	}{
		"soak":         {Row{WaitingOn: WaitSoak, SoakRemainingS: seconds(1200)}, "waiting on soak · 20m left", markQueued, nil},
		"watch":        {Row{WaitingOn: WaitWatch, WatchRemainingS: seconds(0)}, "waiting on watch · done left", markQueued, nil},
		"soak unknown": {Row{WaitingOn: WaitSoak}, "waiting on soak · – left", markQueued, nil},
		"nothing":      {Row{}, "waiting on –", markQueued, nil},
		"a check that runs": {Row{WaitingOn: WaitCI, CI: "pending", CIDetail: "build", Health: "unknown"}, "waiting on CI (build)", markQueued,
			[]Gate{{platform.Status{Text: "health ?", Tone: platform.Muted}, "health: unknown"}, {platform.Status{Text: "CI pending", Tone: platform.Info}, "CI: pending · build"}}},
		"a person, checks passed": {Row{WaitingOn: WaitHuman, Health: "success", HealthDetail: "green", CI: "success"}, "waiting on human", markQueued,
			[]Gate{{platform.Status{Text: "health ✓", Tone: platform.Good}, "health: success · green"}, {platform.Status{Text: "CI ✓", Tone: platform.Good}, "CI: success"}}},
		"the check that failed": {Row{WaitingOn: WaitHealth, Health: "failure", HealthDetail: "3 errors"}, "waiting on health (3 errors)", markFailing,
			[]Gate{{platform.Status{Text: "health ✗", Tone: platform.Bad}, "health: failure · 3 errors"}}},
		"another check failed": {Row{WaitingOn: WaitHealth, Health: "success", CI: "failure"}, "waiting on health; CI failed", markFailing,
			[]Gate{{platform.Status{Text: "health ✓", Tone: platform.Good}, "health: success"}, {platform.Status{Text: "CI ✗", Tone: platform.Bad}, "CI: failure"}}},
		"a rollback": {Row{WaitingOn: WaitMerge, Kind: KindRollback}, "waiting on merge", mark("·", "queued rollback", platform.Muted), nil},
	} {
		tc.r.Notes = []string{"note"}
		got := activityOf(nil, Activity{Queued: []Row{tc.r}}).Lines[0]
		if got.Detail != tc.detail || got.Status != tc.status || !reflect.DeepEqual(got.Gates, tc.gates) || len(got.Notes) != 1 {
			t.Errorf("%s = %+v", name, got)
		}
	}
	if got := activityOf(nil, Activity{Merged: []Row{{Kind: KindRollback, Health: "merged", CI: "merged"}}}).Lines[0]; got.Status.Text != "merged rollback" || got.Gates != nil {
		t.Errorf("a merged rollback = %+v", got)
	}
}

func TestAnUnsettledApplicationSaysWhatArgoCDReports(t *testing.T) {
	for _, tc := range []struct {
		wait, sync, health string
		status             Mark
		detail             string
	}{
		{WaitSync, "OutOfSync", "Healthy", markDrifted, "Argo CD reports OutOfSync, Healthy"},
		{WaitSync, "Synced", "", markSyncing, "Argo CD reports Synced"},
		{WaitHealth, "Synced", "Degraded", markDegraded, "Argo CD reports Synced, Degraded"},
		{WaitHealth, "Synced", "Progressing", markUnhealthy, "Argo CD reports Synced, Progressing"},
	} {
		got := activityOf(nil, Activity{Unsettled: []Row{{App: "shop", WaitingOn: tc.wait, Argo: &Argo{Application: "shop-testing", Sync: tc.sync, Health: tc.health, Revision: "3f2a9c1e5b7d44aa"}}}}).Lines[0]
		if got.Status != tc.status || got.Detail != tc.detail || got.Application != "shop-testing" || got.Revision != "3f2a9c1" {
			t.Errorf("%s, %s = %+v", tc.sync, tc.health, got)
		}
	}
}

func TestACheckSaysWhatItWaitsFor(t *testing.T) {
	signals := []verify.Signal{{State: verify.SignalOK, Detail: "no errors"}, {State: verify.SignalWaiting, Detail: "no run yet"}, {State: verify.SignalUnknown, Detail: "no answer"}}
	for want, c := range map[string]Check{
		"watching for another 12m":       {State: verify.Verifying, SoakEndsAt: now.Add(12 * time.Minute), Signals: signals},
		"waiting: no run yet; no answer": {State: verify.Verifying, SoakEndsAt: *before(time.Minute), Signals: signals},
		"finishing the checks":           {State: verify.RollingOut, Signals: signals[:1]},
		"a; b":                           {State: verify.Failed, Reasons: []string{"a", "b"}},
		"":                               {State: verify.Good, Signals: signals},
	} {
		if got := shown([]Release{{State: StateApplied, Check: &c}}, now)[0].CheckText; got != want {
			t.Errorf("%s = %q, want %q", c.State, got, want)
		}
		if got := shown([]Release{{State: StateReverted, Check: &c}}, now)[0].CheckText; got != "" {
			t.Errorf("the check of a release not in use still says %q", got)
		}
	}
}

func TestDurationRoundsToWhatAPersonReads(t *testing.T) {
	for s, want := range map[int]string{-5: "done", 0: "done", 42: "42s", 2400: "40m", 3600: "1h", 5400: "1h 30m"} {
		if got := duration(time.Duration(s) * time.Second); got != want {
			t.Errorf("%ds = %q, want %q", s, got, want)
		}
	}
}
