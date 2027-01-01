package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"strings"
	"time"

	"k8s.io/client-go/kubernetes"

	"github.com/fattyatom/clusterdeck/internal/kube"
	"github.com/fattyatom/clusterdeck/internal/release"
	"github.com/fattyatom/clusterdeck/internal/verify"
)

// demoPath is the folder of an Application, one per environment as in a real repository.
func demoPath(namespace string) string {
	if app, ok := strings.CutSuffix(namespace, "-testing"); ok {
		return "apps/" + app + "/testing"
	}
	return "apps/" + namespace + "/production"
}

// demoCurrent is what an app's testing folder in git was last changed by.
var demoCurrent = map[string]string{
	"apps/shop/testing": "5c1d7e9f0a2b63cc", "apps/forum/testing": "c419", "apps/docs/testing": "c394", "apps/tasks/testing": "c388", "apps/calendar/testing": "c422",
}

// The newest release of calendar failed its checks, so the demo rolls it back by itself.
const demoCalendarGood, demoCalendarBad = "4a5b6c7d8e9f0a1b", "b6a7988796a5b4c3"

const demoDocsRollback = "d2e3f4a5b6c7d8e9"

// demoTasksCurrent is the only sync Argo CD still lists of tasks, whose earlier
// release is recorded all the same.
const demoTasksCurrent = "e8f9a0b1c2d3e4f5"

// demoRecorder runs the real recorder for testing. Production's records are
// seeded, as if the production clusterdeck had written them.
func demoRecorder(core kubernetes.Interface, cluster *kube.Client, now time.Time) *release.Recorder {
	store := release.ConfigMaps{Core: core}
	at := func(min int) time.Time { return now.Add(-time.Duration(min) * time.Minute).UTC().Truncate(time.Second) }
	pr := func(n int, title, by, from, to string, min int) *release.Merge {
		return &release.Merge{SHA: fmt.Sprintf("c%d", n), PR: n, URL: fmt.Sprintf("https://github.com/example/infra/pull/%d", n), Title: title, By: by, From: from, To: to, At: at(min)}
	}
	signal := func(name string, state verify.SignalState, detail string) verify.Signal {
		return verify.Signal{Name: name, State: state, Detail: detail}
	}
	snapshot := func(app string, min int) *release.Backup {
		return &release.Backup{State: release.BackupSaved, TakenAt: at(min), File: fmt.Sprintf("/backups/testing/%s/pre-release/release-0123456789ab-%s.sql.gz", app, at(min).Format("20060102T150405Z"))}
	}
	rollback := func(m *release.Merge) *release.Merge {
		m.Kind = release.KindRollback
		return m
	}
	check := func(state verify.State, soakEnds int, reasons []string, signals ...verify.Signal) *release.Check {
		return &release.Check{State: state, SoakEndsAt: at(soakEnds), Reasons: reasons, Signals: append([]verify.Signal{signal("rollout", verify.SignalOK, "rolled out and healthy")}, signals...)}
	}
	for _, r := range []release.Release{
		{Env: "production", App: "search", Application: "search", Revision: "a41c0de5b7d44aa3", State: release.StateApplied, Merged: pr(404, "promote(pin): search 3.1.0 → 3.2.0", "pin-promoter", "3.1.0", "3.2.0", 70),
			Check:     check(verify.Failed, 38, []string{"4 error log lines from search since the rollout"}, signal("errors", verify.SignalBad, "4 error log lines from search since the rollout"), signal("monitor", verify.SignalOK, "Uptime Kuma search up")),
			StartedAt: at(69), Events: []release.Event{{At: at(68), State: "applied", Actor: "argo"}, {At: at(61), State: release.EventCheckFailed, Actor: release.ActorClusterdeck, Detail: "4 error log lines from search since the rollout"}}},
		{Env: "production", App: "wiki", Application: "wiki", Revision: "c93b7e0f1a2b3c4d", State: release.StateApplied, Merged: pr(402, "Raise the wiki's memory limit", "demo", "", "", 130),
			Check:     check(verify.Unverifiable, 98, []string{"no health mapping in policy.json"}, signal("contract", verify.SignalUnknown, "no health mapping in policy.json")),
			StartedAt: at(129), Events: []release.Event{{At: at(128), State: "applied", Actor: "argo"}, {At: at(88), State: release.EventCheckUnverifiable, Actor: release.ActorClusterdeck, Detail: "no health mapping in policy.json"}}},
		{Env: "production", App: "access", Application: "access", Revision: "2b4d6f8091a3c5e7", State: release.StateApplied, Merged: pr(403, "Let the team read the logs", "demo", "", "", 100),
			Check:     &release.Check{State: verify.NothingToCheck, Signals: []verify.Signal{signal("rollout", verify.SignalOK, "applied, and nothing in it runs or carries traffic")}},
			StartedAt: at(99), Events: []release.Event{{At: at(98), State: "applied", Actor: "argo"}, {At: at(97), State: release.EventCheckNothing, Actor: release.ActorClusterdeck}}},
		{Env: "production", App: "routes", Application: "routes", Revision: "4a7c9e1b3d5f6082", State: release.StateApplied, Merged: pr(400, "Send the old blog address to the new one", "demo", "", "", 145),
			Check:     check(verify.ConfigOnly, 113, nil, signal("config", verify.SignalOK, "only its sync and health were checked, because it is config only: routes to other apps")),
			StartedAt: at(144), Events: []release.Event{{At: at(143), State: "applied", Actor: "argo"}, {At: at(112), State: release.EventCheckConfigOnly, Actor: release.ActorClusterdeck}}},
		{Env: "production", App: "archive", Application: "archive", Revision: "6c8e0a2b4d6f8193", State: release.StateApplied, Merged: pr(398, "chore(deps): archive 2.2 → 2.3", "renovate", "2.2", "2.3", 160),
			Check:     check(verify.Parked, 128, nil, signal("parked", verify.SignalOK, "every workload is scaled to zero or suspended, so this version does not run")),
			StartedAt: at(159), Events: []release.Event{{At: at(158), State: "applied", Actor: "argo"}, {At: at(127), State: release.EventCheckParked, Actor: release.ActorClusterdeck}}},
		{Env: "testing", App: "mail", Application: "mail-testing", Revision: "e07d15c2b3a49586", State: release.StateApplied, Merged: pr(416, "chore(deps): mail 5.0.1 → 5.0.2", "renovate", "", "", 9),
			Check:     check(verify.Verifying, -240, nil, signal("errors", verify.SignalOK, "0 error log lines from mail since the rollout"), signal("monitor", verify.SignalOK, "Uptime Kuma mail-testing up")),
			StartedAt: at(8), Events: []release.Event{{At: at(7), State: "applied", Actor: "argo"}}},
		{Env: "production", App: "shop", Application: "shop", Revision: "3f2a9c1e5b7d44aa", State: release.StateApplied, Merged: pr(409, "promote(pin): shop 1.8.2 → 1.9.0", "pin-promoter", "1.8.2", "1.9.0", 23),
			Check:  check(verify.Good, 2, nil, signal("errors", verify.SignalOK, "0 error log lines from shop since the rollout"), signal("monitor", verify.SignalOK, "Uptime Kuma shop up")),
			Images: []string{"ghcr.io/example/web:1.9.0", "ghcr.io/example/worker:1.9.0"}, StartedAt: at(22), Events: []release.Event{{At: at(20), State: "applied", Actor: "argo"}, {At: at(1), State: release.EventCheckGood, Actor: release.ActorClusterdeck}}},
		{Env: "production", App: "shop", Application: "shop", Revision: "8d0e4b2aa1c30b7e", State: release.StateSuperseded, Merged: pr(401, "Raise the upload limit", "demo", "", "", 4320),
			StartedAt: at(4319), Events: []release.Event{{At: at(22), State: "superseded", Actor: "argo", Detail: "replaced by production-shop-3f2a9c1"}}},
		{Env: "production", App: "photos", Application: "photos", Revision: "3f2a9c1e5b7d44aa", State: release.StateFailed, Message: "Argo CD reports Degraded", Merged: pr(407, "promote(pin): photos 2.0.0 → 2.1.0", "pin-promoter", "2.0.0", "2.1.0", 27),
			StartedAt: at(25), Events: []release.Event{{At: at(24), State: "failed", Actor: "argo", Detail: "Argo CD reports Degraded"}}},
		{Env: "production", App: "blog", Application: "blog", Revision: "77bb01d2c3e4f506", State: release.StateReverted, Merged: pr(396, "promote(pin): blog 0.9 → 1.0", "pin-promoter", "0.9", "1.0", 190),
			StartedAt: at(189), Events: []release.Event{{At: at(180), State: "applied", Actor: "argo"}, {At: at(170), State: "reverted", Actor: "pin-promoter", Detail: "rolled back by #397"}}},
		{Env: "testing", App: "forum", Application: "forum-testing", Revision: "1b9e5d70c3a2f864", State: release.StateApplied, Merged: pr(390, "chore(deps): forum 4.1.0 → 4.1.1", "renovate", "4.1.0", "4.1.1", 2900),
			Check:  check(verify.Good, 2880, nil, signal("errors", verify.SignalOK, "0 error log lines from forum since the rollout")),
			Images: []string{"ghcr.io/example/forum:4.1.1"}, StartedAt: at(2899), Events: []release.Event{{At: at(2898), State: "applied", Actor: "argo"}}},
		{Env: "testing", App: "forum", Application: "forum-testing", Revision: "a6f0c2d4e8b19375", State: release.StateApplied, Merged: pr(419, "chore(deps): forum 4.1.1 → 5.0.0", "renovate", "4.1.1", "5.0.0", 41),
			Check:  check(verify.Failed, 25, []string{"12 error log lines from forum since the rollout"}, signal("errors", verify.SignalBad, "12 error log lines from forum since the rollout")),
			Backup: snapshot("forum", 39), Images: []string{"ghcr.io/example/forum:5.0.0"}, StartedAt: at(40), Events: []release.Event{{At: at(39), State: release.EventBackedUp, Actor: release.ActorClusterdeck, Detail: "data before this release saved in " + snapshot("forum", 39).File}, {At: at(38), State: "applied", Actor: "argo"}, {At: at(31), State: release.EventCheckFailed, Actor: release.ActorClusterdeck, Detail: "12 error log lines from forum since the rollout"}}},
		{Env: "testing", App: "docs", Application: "docs-testing", Revision: "9c4d1e2f3a5b6c7d", State: release.StateReverted, Merged: pr(392, "chore(deps): docs 2.3 → 3.0", "renovate", "2.3", "3.0", 200),
			Backup: snapshot("docs", 198), StartedAt: at(199), Events: []release.Event{{At: at(197), State: "applied", Actor: "argo"}, {At: at(150), State: "reverted", Actor: "demo", Detail: "rolled back by #394"}}},
		{Env: "testing", App: "docs", Application: "docs-testing", Revision: demoDocsRollback, State: release.StateApplied, Merged: rollback(pr(394, "Roll back docs-testing", "demo", "", "", 150)),
			StartedAt: at(149), Events: []release.Event{{At: at(148), State: "applied", Actor: "argo"}}},
		{Env: "testing", App: "tasks", Application: "tasks-testing", Revision: "0b7f3c1d9e2a4586", State: release.StateApplied, Merged: pr(380, "chore(deps): tasks 0.9 → 1.0", "renovate", "0.9", "1.0", 1200),
			Images: []string{"ghcr.io/example/tasks:1.0.0"}, StartedAt: at(1199), Events: []release.Event{{At: at(1198), State: "applied", Actor: "argo"}}},
		{Env: "testing", App: "tasks", Application: "tasks-testing", Revision: demoTasksCurrent, State: release.StateApplied, Merged: pr(388, "chore(deps): tasks 1.0 → 1.1", "renovate", "1.0", "1.1", 1000),
			Images: []string{"ghcr.io/example/tasks:1.1.0"}, StartedAt: at(999), Events: []release.Event{{At: at(998), State: "applied", Actor: "argo"}}},
		{Env: "testing", App: "calendar", Application: "calendar-testing", Revision: demoCalendarGood, State: release.StateApplied, Merged: pr(378, "chore(deps): calendar 3.1.3 → 3.1.4", "renovate", "3.1.3", "3.1.4", 4300),
			Check:  check(verify.Good, 4280, nil, signal("errors", verify.SignalOK, "0 error log lines from calendar since the rollout")),
			Images: []string{"ghcr.io/example/calendar:3.1.4"}, StartedAt: at(4299), Events: []release.Event{{At: at(4298), State: "applied", Actor: "argo"}}},
		{Env: "testing", App: "calendar", Application: "calendar-testing", Revision: demoCalendarBad, State: release.StateApplied, Merged: pr(422, "chore(deps): calendar 3.1.4 → 3.2.0", "renovate", "3.1.4", "3.2.0", 14),
			Check:  check(verify.Failed, 0, []string{"7 error log lines from calendar since the rollout"}, signal("errors", verify.SignalBad, "7 error log lines from calendar since the rollout")),
			Backup: snapshot("calendar", 12), Images: []string{"ghcr.io/example/calendar:3.2.0"}, StartedAt: at(13), Events: []release.Event{{At: at(11), State: "applied", Actor: "argo"}, {At: at(5), State: release.EventCheckFailed, Actor: release.ActorClusterdeck, Detail: "7 error log lines from calendar since the rollout"}}},
		{Env: "testing", App: "reports", Application: "reports-testing", Revision: "5d6e7f8091a2b3c4", State: release.StateRetrying, Retry: &release.Retry{Count: 3, Limit: 10}, Message: "one or more synchronization tasks completed unsuccessfully (retried 3 times)",
			Merged: pr(415, "Move reports to the new queue", "demo", "", "", 14), StartedAt: at(13), Events: []release.Event{{At: at(3), State: "retrying", Actor: "argo", Detail: "attempt 3"}}},
	} {
		r.ID, r.Backend = release.ID(r.Env, r.App, r.Revision), release.BackendArgo
		r.LastSyncAt, r.UpdatedAt = r.StartedAt, r.Events[len(r.Events)-1].At
		started := release.Event{At: r.StartedAt, State: "rolling-out", Actor: "argo", Detail: "sync to " + r.Revision[:7] + " started"}
		r.Events = append([]release.Event{started}, r.Events...)
		merge := *r.Merged
		r.Merged = nil
		r.Attribute(merge)
		namespace := "clusterdeck"
		if r.Env == "testing" {
			namespace = "clusterdeck-testing"
		}
		if err := store.Save(context.Background(), namespace, r, nil); err != nil {
			log.Fatal(err)
		}
	}
	return &release.Recorder{
		Argo: cluster, Store: store, Env: "testing", Namespace: "clusterdeck-testing", PeerNamespace: "clusterdeck",
		Promotions: &release.Promotions{GitHub: demoHub{now}, Owner: "example", Repo: "infra", Soak: time.Hour, Watch: time.Hour},
	}
}

var demoDigests = [2]string{
	"sha256:f736285a1c0e9b4d7e3f2a6c8b5d1e0f9a7c3b2e4d6f8a0c1b3e5d7f9a2c4e6b8",
	"sha256:944d9fa0b2c4e6f8a1c3e5d7f9b2d4f6a8c0e2b4d6f8a1c3e5d7f9b2d4f6a8c0e",
}

// demoBumps says when testing got each promoted version. A file that is not
// here has no known bump, so its soak is unknown.
var demoBumps = map[string]struct {
	tag string
	min int
}{
	"apps/nginx/production/kustomization.yaml":   {"1.31.10-alpine", 120},
	"apps/gallery/production/kustomization.yaml": {demoDigests[1], 26},
	"apps/search/production/kustomization.yaml":  {"1.0", 300},
}

// demoHub answers the few GitHub API reads the recorder makes.
type demoHub struct{ now time.Time }

func (h demoHub) Get(_ context.Context, p string, out any) error {
	at := func(min int) string { return h.now.Add(-time.Duration(min) * time.Minute).UTC().Format(time.RFC3339) }
	pull := func(n int, title, path, from, to string, fields map[string]any) map[string]any {
		p := map[string]any{"number": n, "title": title, "html_url": fmt.Sprintf("https://github.com/example/infra/pull/%d", n),
			"labels": []any{map[string]any{"name": release.LabelPromotion}}, "head": map[string]any{"sha": fmt.Sprintf("head%d", n)},
			"body": fmt.Sprintf(`<!-- pin-promoter:{"path":%q,"old_tag":%q,"new_tag":%q} -->`, path, from, to)}
		for k, v := range fields {
			p[k] = v
		}
		return p
	}
	u, err := url.Parse(p)
	if err != nil {
		return err
	}
	rest, q := strings.TrimPrefix(u.Path, "/repos/example/infra"), u.Query()
	var v any = map[string]any{}
	switch {
	case rest == "/pulls" && q.Get("state") == "open":
		v = []any{
			pull(412, "promote(pin): photos 2.4.0 → 2.4.1", "apps/photos/production/kustomization.yaml", "2.4.0", "2.4.1", map[string]any{"created_at": at(12)}),
			pull(417, "promote(pin): nginx 1.31.9-alpine → 1.31.10-alpine and refresh the long-form release notes for the edge proxies", "apps/nginx/production/kustomization.yaml", "1.31.9-alpine", "1.31.10-alpine", map[string]any{"created_at": at(41)}),
			pull(418, "promote(pin): gallery to a new digest", "apps/gallery/production/kustomization.yaml", demoDigests[0], demoDigests[1], map[string]any{"created_at": at(26)}),
			pull(405, "promote(pin): search 0.9 → 1.0", "apps/search/production/kustomization.yaml", "0.9", "1.0", map[string]any{"created_at": at(180)}),
			pull(421, "rollback(pin): calendar 3.2.0 → 3.1.4", "apps/calendar/production/kustomization.yaml", "3.2.0", "3.1.4", map[string]any{"created_at": at(2),
				"labels": []any{map[string]any{"name": release.LabelPromotion}, map[string]any{"name": release.LabelRollback}}}),
		}
	case rest == "/pulls":
		v = []any{
			pull(420, "promote(pin): storefront-gateway 1.31.9 → 1.31.10", "compose/storefront-gateway/production/compose.yaml", "1.31.9", "1.31.10", map[string]any{"merged_at": at(4)}),
			pull(409, "promote(pin): shop 1.8.2 → 1.9.0", "apps/shop/production/kustomization.yaml", "1.8.2", "1.9.0", map[string]any{"merged_at": at(23)}),
		}
	case rest == "/commits" && strings.HasSuffix(q.Get("path"), "/testing"):
		sha := q.Get("sha")
		if sha == "main" {
			sha = demoCurrent[q.Get("path")]
		}
		v = []any{map[string]any{"sha": sha, "commit": map[string]any{"message": "Update shop testing", "author": map[string]any{"name": "Demo"}, "committer": map[string]any{"date": at(301)}}}}
	case rest == "/commits" && demoBumps[q.Get("path")].tag != "":
		v = []any{map[string]any{"sha": "bump:" + q.Get("path")}}
	case strings.HasPrefix(rest, "/commits/bump:"):
		file := strings.TrimPrefix(rest, "/commits/bump:")
		v = map[string]any{"commit": map[string]any{"committer": map[string]any{"date": at(demoBumps[file].min)}},
			"files": []any{map[string]any{"filename": file, "patch": "+    newTag: " + demoBumps[file].tag}}}
	case rest == "/commits", strings.HasSuffix(rest, "/pulls"):
		v = []any{}
	case strings.HasSuffix(rest, "/status"):
		state, detail := "success", "validated in testing"
		switch rest {
		case "/commits/head418/status":
			state, detail = "pending", "waiting for testing to settle"
		case "/commits/head405/status":
			state, detail = "failure", "3 error lines in testing"
		}
		v = map[string]any{"statuses": []any{map[string]any{"context": release.HealthContext, "state": state, "description": detail}}}
	case rest == "/actions/runs" && q.Get("head_sha") != "head412":
		id := 1
		if q.Get("head_sha") == "head417" {
			id = 2
		}
		v = map[string]any{"workflow_runs": []any{map[string]any{"id": id, "workflow_id": 1}}}
	case rest == "/actions/runs/1/jobs":
		v = map[string]any{"jobs": []any{map[string]any{"name": release.CICheck, "status": "completed", "conclusion": "success"}}}
	case rest == "/actions/runs/2/jobs":
		v = map[string]any{"jobs": []any{map[string]any{"name": release.CICheck, "status": "in_progress"}}}
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}
