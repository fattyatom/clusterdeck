package release

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fattyatom/clusterdeck/internal/gitops"
	"github.com/fattyatom/clusterdeck/internal/kube"
)

var now = time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

type fakeAPI struct {
	mu        sync.Mutex
	responses map[string]any
	forbidden []string
	calls     []string
}

func (f *fakeAPI) Get(_ context.Context, p string, out any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, p)
	for _, prefix := range f.forbidden {
		if strings.HasPrefix(p, prefix) {
			return forbidden()
		}
	}
	for key, v := range f.responses {
		if p == key || strings.HasPrefix(p, key+"?") {
			raw, _ := json.Marshal(v)
			return json.Unmarshal(raw, out)
		}
	}
	return fmt.Errorf("github: HTTP 404: %s", p)
}

func forbidden() error {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"message":"Resource not accessible by integration"}`, http.StatusForbidden)
	}))
	defer srv.Close()
	g := &gitops.GitHub{API: srv.URL, Token: "t"}
	return g.Get(context.Background(), "/repos/o/r/commits/x/status", nil)
}

const repo = "/repos/fattyatom/homelab"

func footer(meta map[string]any) string {
	raw, _ := json.Marshal(meta)
	return "Promote.\n\n<!-- pin-promoter:" + string(raw) + " -->"
}

func ts(t time.Time) string { return t.Format(time.RFC3339) }

func labels(names ...string) []map[string]string {
	out := []map[string]string{}
	for _, n := range names {
		out = append(out, map[string]string{"name": n})
	}
	return out
}

const kustPath = "infrastructure/argocd/manifests/webfinger/production/kustomization.yaml"
const kustSource = "infrastructure/argocd/manifests/webfinger/testing/kustomization.yaml"

func baseAPI() *fakeAPI {
	open := []map[string]any{
		{
			"number": 101, "title": "promote(pin): webfinger 1.2.3 → 1.2.4", "html_url": "https://github.com/fattyatom/homelab/pull/101",
			"created_at": ts(now.Add(-30 * time.Minute)), "head": map[string]any{"sha": "head101"},
			"labels": labels(LabelPromotion),
			"body": footer(map[string]any{"repo": "ghcr.io/fattyatom/webfinger", "slug": "webfinger", "new_tag": "1.2.4", "old_tag": "1.2.3",
				"path": kustPath, "source": kustSource, "cls": "patch"}),
		},
		{
			"number": 102, "title": "unrelated", "created_at": ts(now), "labels": labels("dependencies"), "head": map[string]any{"sha": "x"},
		},
	}
	closed := []map[string]any{
		{
			"number": 90, "title": "promote(pin): sure", "merged_at": ts(now.Add(-20 * time.Minute)),
			"labels": labels(LabelPromotion),
			"body": footer(map[string]any{"repo": "ghcr.io/we-promise/sure", "new_tag": "0.6.1", "old_tag": "0.6.0",
				"path": "infrastructure/argocd/manifests/sure/production/kustomization.yaml"}),
		},
		{
			"number": 89, "title": "settled", "merged_at": ts(now.Add(-10 * time.Minute)),
			"labels": labels(LabelPromotion, LabelWatchOK),
			"body":   footer(map[string]any{"repo": "r", "new_tag": "2", "old_tag": "1", "path": "a/x/production/k.yaml"}),
		},
		{
			"number": 80, "title": "too old", "merged_at": ts(now.Add(-3 * time.Hour)),
			"labels": labels(LabelPromotion),
			"body":   footer(map[string]any{"repo": "r", "new_tag": "2", "old_tag": "1", "path": "a/y/production/k.yaml"}),
		},
		{"number": 79, "title": "closed unmerged", "labels": labels(LabelPromotion)},
	}
	return &fakeAPI{responses: map[string]any{
		repo + "/commits/head101/status": map[string]any{"statuses": []map[string]any{
			{"context": HealthContext, "state": "success", "description": "validated green"},
		}},
		repo + "/actions/runs": map[string]any{"workflow_runs": []map[string]any{
			{"id": 1, "workflow_id": 7}, {"id": 2, "workflow_id": 7},
		}},
		repo + "/actions/runs/2/jobs": map[string]any{"jobs": []map[string]any{
			{"name": CICheck, "status": "completed", "conclusion": "success"},
		}},
		repo + "/commits": []map[string]any{{"sha": "c2"}, {"sha": "c1"}},
		repo + "/commits/c2": map[string]any{"sha": "c2", "commit": map[string]any{"committer": map[string]any{"date": ts(now.Add(-50 * time.Minute))}},
			"files": []map[string]any{{"filename": kustSource, "patch": "@@\n-    newTag: 1.2.3\n+    newTag: 1.2.5"}}},
		repo + "/commits/c1": map[string]any{"sha": "c1", "commit": map[string]any{"committer": map[string]any{"date": ts(now.Add(-2 * time.Hour))}},
			"files": []map[string]any{{"filename": kustSource, "patch": "@@\n-    newTag: 1.2.4\n+    newTag: 1.2.4"}}},
		"open":   open,
		"closed": closed,
	}}
}

type routedAPI struct{ *fakeAPI }

func (r routedAPI) Get(ctx context.Context, p string, out any) error {
	if strings.HasPrefix(p, repo+"/pulls?") {
		key := "closed"
		if strings.Contains(p, "state=open") {
			key = "open"
		}
		r.mu.Lock()
		r.calls = append(r.calls, p)
		for _, prefix := range r.forbidden {
			if strings.HasPrefix(p, prefix) {
				r.mu.Unlock()
				return forbidden()
			}
		}
		raw, _ := json.Marshal(r.responses[key])
		r.mu.Unlock()
		return json.Unmarshal(raw, out)
	}
	return r.fakeAPI.Get(ctx, p, out)
}

func promotions(api *fakeAPI) *Promotions {
	return &Promotions{
		GitHub: routedAPI{api}, Owner: "fattyatom", Repo: "homelab",
		Soak: time.Hour, Watch: time.Hour, Now: func() time.Time { return now },
	}
}

func TestRowsSplitOpenFromMerged(t *testing.T) {
	api := baseAPI()
	p := promotions(api)
	argo := []kube.ArgoApplication{{Name: "webfinger", Sync: "Synced", Health: "Healthy", Revision: "abc"}}
	got := p.Rows(context.Background(), argo)
	if len(got.Open) != 1 || got.Open[0].PR != 101 || got.Open[0].WaitingOn != WaitMerge || got.Open[0].Argo == nil {
		t.Fatalf("open = %+v, want #101 waiting to merge with its Argo CD state", got.Open)
	}
	if len(got.Merged) != 1 || got.Merged[0].PR != 90 || got.Merged[0].WaitingOn != WaitWatch {
		t.Fatalf("merged = %+v, want #90 in its watch window", got.Merged)
	}
	n := len(api.calls)
	if again := p.Rows(context.Background(), argo); again != got || len(api.calls) != n {
		t.Fatalf("a second view within the TTL called GitHub again: %d -> %d", n, len(api.calls))
	}
}

func TestRowsNameMissingPermissions(t *testing.T) {
	api := baseAPI()
	api.forbidden = []string{repo + "/commits/head101/status", repo + "/actions/"}
	got := promotions(api).Rows(context.Background(), nil)
	if len(got.Open) != 1 || got.Open[0].Health != "unknown" || len(got.Notices) != 2 {
		t.Fatalf("rows = %+v, notices = %v; want the row kept and both permissions named", got.Open, got.Notices)
	}
}

func TestPromotionsConfigured(t *testing.T) {
	var none *Promotions
	if none.Configured() || (&Promotions{Owner: "o", Repo: "r"}).Configured() || !promotions(baseAPI()).Configured() {
		t.Fatal("Promotions needs GitHub, an owner and a repo")
	}
}

func TestParseMeta(t *testing.T) {
	m := ParseMeta("text\n<!-- pin-promoter:{\"new_tag\": \"1.2\", \"path\": \"a/b/production/c.yaml\", \"repo\": \"r\", \"rollback\": 12} -->")
	if m == nil || m.NewTag != "1.2" || m.Rollback != 12 {
		t.Fatalf("meta = %+v", m)
	}
	if ParseMeta("no footer") != nil || ParseMeta("<!-- pin-promoter:{bad} -->") != nil {
		t.Fatal("a missing or broken footer must parse to nil")
	}
}

func TestAppEnv(t *testing.T) {
	for p, want := range map[string][2]string{
		"infrastructure/argocd/manifests/sure/production/kustomization.yaml": {"sure", "production"},
		"dokploy/cloud/pocket-id/testing/docker-compose.yml":                 {"pocket-id", "testing"},
		"README.md": {"", ""},
	} {
		app, env := AppEnv(p)
		if app != want[0] || env != want[1] {
			t.Errorf("%s → %s/%s", p, app, env)
		}
	}
}

func TestRowForRollbackAndFolder(t *testing.T) {
	s := promotions(baseAPI())
	p := pull{Number: 5, Title: "rollback(pin): x"}
	r := s.rowFor(p, &Meta{Path: "a/x/production/k.yaml", NewTag: "1", Rollback: 4}, map[string]bool{LabelPromotion: true})
	if r.Kind != KindRollback || r.App != "x" || r.To != "1" {
		t.Fatalf("rollback row = %+v", r)
	}
	r = s.rowFor(p, &Meta{Mode: "folder", App: "sure", SourceCommit: "0123456789abcdef"}, map[string]bool{LabelFolderPromotion: true})
	if r.Kind != KindPromotion || r.App != "sure" || r.Env != "production" || r.To != "0123456" {
		t.Fatalf("folder row = %+v", r)
	}
}

func TestCIState(t *testing.T) {
	ok := Job{Name: CICheck, Status: "completed", Conclusion: "success"}
	cases := []struct {
		name     string
		statuses []status
		jobs     []Job
		want     string
	}{
		{"green", nil, []Job{ok}, "success"},
		{"nothing reported", nil, nil, "pending"},
		{"own health context ignored", []status{{Context: HealthContext, State: "failure"}}, []Job{ok}, "success"},
		{"other status failed", []status{{Context: "lint", State: "failure"}}, []Job{ok}, "failure"},
		{"running", nil, []Job{ok, {Name: "test", Status: "in_progress"}}, "pending"},
		{"fallback covers ci-ok", nil, []Job{{Name: CICheck, Status: "completed", Conclusion: "failure"}, {Name: CIFallbackCheck, Status: "completed", Conclusion: "success"}}, "success"},
		{"skipped is not reported", nil, []Job{{Name: CICheck, Status: "completed", Conclusion: "skipped"}}, "pending"},
	}
	for _, c := range cases {
		if got, detail := CIState(c.statuses, c.jobs); got != c.want {
			t.Errorf("%s: %s (%s), want %s", c.name, got, detail, c.want)
		}
	}
}

func TestHealthOf(t *testing.T) {
	if h, _ := healthOf(nil); h != "pending" {
		t.Fatalf("no status = %s", h)
	}
	if h, d := healthOf([]status{{Context: HealthContext, State: "error", Description: "SigNoz down"}}); h != "failure" || d != "SigNoz down" {
		t.Fatalf("error = %s %s", h, d)
	}
}

func TestWaitingOn(t *testing.T) {
	soak := int64(10)
	cases := []struct {
		r      Row
		labels map[string]bool
		want   string
	}{
		{Row{SoakRemainingS: &soak, Health: "success", CI: "success"}, nil, WaitSoak},
		{Row{Health: "pending", CI: "success"}, nil, WaitHealth},
		{Row{Health: "success", CI: "failure"}, nil, WaitCI},
		{Row{Health: "success", CI: "success"}, map[string]bool{LabelNeedsHuman: true}, WaitHuman},
		{Row{Health: "success", CI: "success"}, nil, WaitMerge},
	}
	for i, c := range cases {
		if got := waitingOn(c.r, c.labels); got != c.want {
			t.Errorf("case %d: %s, want %s", i, got, c.want)
		}
	}
}
