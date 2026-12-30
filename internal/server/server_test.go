package server

import (
	"errors"
	"regexp"

	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/fattyatom/clusterdeck/internal/auth"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"
	"testing/synctest"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/fattyatom/clusterdeck/internal/doco"
	"github.com/fattyatom/clusterdeck/internal/kube"
	"github.com/fattyatom/clusterdeck/internal/metrics"
	"github.com/fattyatom/clusterdeck/internal/platform"
	"github.com/fattyatom/clusterdeck/internal/release"
)

type fakeCluster struct {
	ranCronJob string
	restore    struct {
		ns, name, confirm, user string
		params                  map[string]string
	}
	restarted     string
	podRestart    string
	synced        string
	rollbackPR    string
	logQuery      kube.LogQuery
	warningsErr   error
	readErr       error
	appsErr       error
	argoErr       error
	podsErr       error
	jobsErr       error
	restoreErr    error
	templateError string
	forbidNS      string // actions in this namespace fail as the scoped kube client would
}

func (f *fakeCluster) Overview(context.Context) (*kube.Overview, error) {
	return &kube.Overview{Namespaces: 3, Warnings: []kube.EventInfo{{Namespace: "shop", Object: "pod/a-1"}}}, f.readErr
}
func (f *fakeCluster) Pods(context.Context) ([]kube.Pod, error) {
	return []kube.Pod{
		{Namespace: "shop", Images: []string{"example/a:1"}, PodInfo: kube.PodInfo{Name: "a-1", Phase: "Running", Restarts: new(int32(2)), Node: "n1", Containers: []string{"a"}, Usage: kube.Usage{CPUUsageMilli: new(int64(300)), MemUsageBytes: new(int64(4096))}}},
		{Namespace: "shop", PodInfo: kube.PodInfo{Name: "db-backup-1", Phase: "Succeeded"}},
	}, f.podsErr
}
func (f *fakeCluster) Warnings(context.Context) ([]kube.EventInfo, error) {
	return []kube.EventInfo{{Namespace: "shop", Object: "pod/a-1"}, {Namespace: "shop", Object: "job/import"}, {Namespace: "other", Object: "pod/a-1"}}, f.warningsErr
}
func (f *fakeCluster) Apps(context.Context) ([]kube.App, error, error) {
	return []kube.App{{Name: "a", Namespace: "shop", Env: "production", Group: "shop", Healthy: true,
		Workloads: []kube.Workload{{Kind: "Deployment", Name: "a", Pods: []kube.PodInfo{{Name: "a-1"}}}}}}, f.argoErr, f.appsErr
}
func (f *fakeCluster) ScheduledJobs(context.Context) ([]kube.ScheduledJob, error) {
	if f.jobsErr != nil {
		return nil, f.jobsErr
	}
	return []kube.ScheduledJob{{Namespace: "shop", Name: "db-backup"}}, nil
}
func (f *fakeCluster) RestoreTemplates(context.Context) ([]kube.RestoreTemplate, error) {
	if f.restoreErr != nil {
		return nil, f.restoreErr
	}
	return []kube.RestoreTemplate{{Namespace: "shop", Name: "restore-db", Error: f.templateError}}, nil
}
func (f *fakeCluster) PodLogs(_ context.Context, ns, pod string, q kube.LogQuery) (*kube.Logs, error) {
	f.logQuery = q
	return &kube.Logs{Lines: []kube.LogLine{{Level: "info", Text: ns + "/" + pod + "/" + q.Container}}}, nil
}
func (f *fakeCluster) RunCronJob(_ context.Context, ns, name, user string) (string, error) {
	if ns == f.forbidNS {
		return "", fmt.Errorf("%w: actions are not enabled in namespace %s", kube.ErrForbidden, ns)
	}
	f.ranCronJob = ns + "/" + name + " by " + user
	return name + "-manual-", nil
}
func (f *fakeCluster) RunRestore(_ context.Context, ns, name string, params map[string]string, confirm, user string) (string, error) {
	if ns == f.forbidNS {
		return "", fmt.Errorf("%w: actions are not enabled in namespace %s", kube.ErrForbidden, ns)
	}
	f.restore.ns, f.restore.name, f.restore.params, f.restore.confirm, f.restore.user = ns, name, params, confirm, user
	if confirm != ns+"/"+name {
		return "", kube.ErrInvalid
	}
	return "restore-", nil
}
func (f *fakeCluster) RestartWorkload(_ context.Context, ns, kind, name string) error {
	f.restarted = ns + "/" + kind + "/" + name
	return nil
}

func (f *fakeCluster) RestartPod(_ context.Context, ns, name string) error {
	f.podRestart = ns + "/" + name
	return nil
}
func (f *fakeCluster) SyncArgo(_ context.Context, ns, name, user string) (string, error) {
	f.synced = ns + "/" + name + " by " + user
	return "sync requested", nil
}

func (f *fakeCluster) Rollouts(_ context.Context, ns, app string) ([]kube.Rollout, error) {
	return []kube.Rollout{{Namespace: ns, Name: app + "-web", Phase: "complete"}}, nil
}
func (f *fakeCluster) RollbackPR(ctx context.Context, ns, app, rev, user string) (string, error) {
	if at, ok := ctx.Deadline(); !ok || time.Until(at) > rollbackTimeout {
		return "", errors.New("a rollback pull request needs a time limit")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	f.rollbackPR = fmt.Sprintf("%s/%s@%s by %s", ns, app, rev, user)
	return "opened pull request #1: https://example.com/1", nil
}

type fakeMetrics struct {
	window time.Duration
	end    time.Time
}

func (f *fakeMetrics) Name() string { return "fake" }
func (f *fakeMetrics) Query(_ context.Context, panel string, start, end time.Time, _ time.Duration) ([]metrics.Series, error) {
	if panel != "node_cpu" {
		return nil, metrics.ErrUnknownPanel
	}
	f.window, f.end = end.Sub(start), end
	return []metrics.Series{{Label: "n1", Points: []metrics.Point{{T: 1, V: 2}}}}, nil
}

func newServer(opts Options) (*Server, *fakeCluster, *fakeMetrics, *bytes.Buffer) {
	logs := &bytes.Buffer{}
	opts.Logger = slog.New(slog.NewJSONHandler(logs, nil))
	opts.Static = fstest.MapFS{"index.html": {Data: []byte("<html>")}}
	fc, fm := &fakeCluster{}, &fakeMetrics{}
	return New(fc, fm, opts), fc, fm, logs
}

func do(s http.Handler, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

var authed = map[string]string{"X-Forwarded-Email": "me@example.com", "X-Requested-With": "clusterdeck"}

func TestAuthHeader(t *testing.T) {
	s, _, _, _ := newServer(Options{AuthHeader: "X-Forwarded-Email", AllowedUsers: []string{"Me@Example.com"}})
	if rec := do(s, "GET", "/api/overview", "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("no identity: %d", rec.Code)
	}
	if rec := do(s, "GET", "/", "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("static files must need an identity too: %d", rec.Code)
	}
	if rec := do(s, "GET", "/api/overview", "", map[string]string{"X-Forwarded-Email": "other@example.com"}); rec.Code != http.StatusForbidden {
		t.Fatalf("not on the allowlist: %d", rec.Code)
	}
	rec := do(s, "GET", "/api/overview", "", authed)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"namespaces":3`) {
		t.Fatalf("allowed user: %d %s", rec.Code, rec.Body)
	}
	if rec := do(s, "GET", "/healthz", "", nil); rec.Code != http.StatusOK {
		t.Fatalf("healthz must not need auth: %d", rec.Code)
	}
	if rec.Header().Get("Content-Security-Policy") == "" {
		t.Fatal("missing CSP header")
	}
}

func TestAFailedRequestShowsItsReasonAndLogsItsAddress(t *testing.T) {
	s, fc, _, logs := newServer(Options{})
	fc.readErr = fmt.Errorf("list nodes: %w", &url.Error{Op: "Get", URL: "https://10.0.0.1:443/api/v1/nodes", Err: syscall.ECONNREFUSED})
	rec := do(s, "GET", "/api/overview", "", nil)
	if got, want := strings.TrimSpace(rec.Body.String()), `{"error":"list nodes: connection refused"}`; rec.Code != http.StatusInternalServerError || got != want {
		t.Errorf("overview = %d %s, want 500 %s", rec.Code, got, want)
	}
	if !strings.Contains(logs.String(), "10.0.0.1:443") {
		t.Errorf("the log lacks the address: %s", logs)
	}
}

func TestActionsDisabledByDefault(t *testing.T) {
	s, fc, _, _ := newServer(Options{AuthHeader: "X-Forwarded-Email"})
	rec := do(s, "POST", "/api/cronjobs/shop/db-backup/run", "", authed)
	if rec.Code != http.StatusForbidden || fc.ranCronJob != "" {
		t.Fatalf("actions off must refuse: %d %q", rec.Code, fc.ranCronJob)
	}
	var cfg map[string]any
	json.Unmarshal(do(s, "GET", "/api/config", "", authed).Body.Bytes(), &cfg)
	if cfg["actionsEnabled"] != false || cfg["user"] != "me@example.com" || cfg["metricsProvider"] != "fake" {
		t.Fatalf("config = %v", cfg)
	}
}

func TestActionsNeverRunAnonymously(t *testing.T) {
	s, fc, _, _ := newServer(Options{ActionsEnabled: true})
	rec := do(s, "POST", "/api/cronjobs/shop/db-backup/run", "", map[string]string{"X-Requested-With": "clusterdeck"})
	if rec.Code != http.StatusForbidden || fc.ranCronJob != "" {
		t.Fatalf("anonymous action ran: %d", rec.Code)
	}
}

func TestViewOnlyUserSeesEverythingAndActsOnNothing(t *testing.T) {
	for name, allowed := range map[string][]string{
		"not on the allowlist":  {"boss@example.com"},
		"on the allowlist too":  {"boss@example.com", "me@example.com"},
		"no allowlist":          nil,
		"allowlist, other case": {"boss@example.com", "ME@example.com"},
	} {
		t.Run(name, func(t *testing.T) {
			s, fc, _, _ := newServer(Options{Releases: &fakeReleases{}, AuthHeader: "X-Forwarded-Email", ActionsEnabled: true, AllowedUsers: allowed, ViewOnlyUsers: []string{"Me@Example.com"}})
			if rec := do(s, "GET", "/api/overview", "", authed); rec.Code != http.StatusOK {
				t.Fatalf("a view-only user must be able to look: %d", rec.Code)
			}
			var cfg map[string]any
			json.Unmarshal(do(s, "GET", "/api/config", "", authed).Body.Bytes(), &cfg)
			if cfg["user"] != "me@example.com" || cfg["actionsEnabled"] != false {
				t.Fatalf("config = %v", cfg)
			}
			for _, path := range []string{
				"/api/releases/r1/rollback", "/api/argo/argocd/shop/rollback-pr",
				"/api/cronjobs/shop/db-backup/run", "/api/restores/shop/restore-db/run", "/api/workloads/shop/deployment/web/restart",
				"/api/pods/shop/web-1/restart", "/api/argo/argocd/shop/sync",
			} {
				rec := do(s, "POST", path, `{"confirm":"shop/restore-db"}`, authed)
				if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "view-only") {
					t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
				}
			}
			if fc.ranCronJob != "" || fc.restarted != "" || fc.podRestart != "" || fc.synced != "" || fc.rollbackPR != "" || fc.restore.user != "" {
				t.Fatalf("a view-only user changed the cluster: %+v", fc)
			}
		})
	}
}

func TestViewOnlyListLeavesOtherUsersAsTheyWere(t *testing.T) {
	s, fc, _, _ := newServer(Options{AuthHeader: "X-Forwarded-Email", ActionsEnabled: true, AllowedUsers: []string{"me@example.com"}, ViewOnlyUsers: []string{"viewer@example.com"}})
	if rec := do(s, "POST", "/api/cronjobs/shop/db-backup/run", "", authed); rec.Code != http.StatusOK || fc.ranCronJob == "" {
		t.Fatalf("an allowed user can no longer act: %d", rec.Code)
	}
	if rec := do(s, "GET", "/api/overview", "", map[string]string{"X-Forwarded-Email": "other@example.com"}); rec.Code != http.StatusForbidden {
		t.Fatalf("on neither list: %d", rec.Code)
	}
}

func TestActionNeedsCSRFHeader(t *testing.T) {
	s, fc, _, _ := newServer(Options{AuthHeader: "X-Forwarded-Email", ActionsEnabled: true})
	rec := do(s, "POST", "/api/cronjobs/shop/db-backup/run", "", map[string]string{"X-Forwarded-Email": "me@example.com"})
	if rec.Code != http.StatusForbidden || fc.ranCronJob != "" {
		t.Fatalf("missing X-Requested-With must refuse: %d", rec.Code)
	}
}

func TestActionsRunAndAreAudited(t *testing.T) {
	s, fc, _, logs := newServer(Options{AuthHeader: "X-Forwarded-Email", ActionsEnabled: true})

	rec := do(s, "POST", "/api/cronjobs/shop/db-backup/run", "", authed)
	if rec.Code != http.StatusOK || fc.ranCronJob != "shop/db-backup by me@example.com" {
		t.Fatalf("run: %d %q", rec.Code, fc.ranCronJob)
	}
	if !strings.Contains(logs.String(), `"user":"me@example.com"`) || !strings.Contains(logs.String(), `"msg":"action"`) {
		t.Fatalf("action not audited: %s", logs)
	}

	rec = do(s, "POST", "/api/restores/shop/restore-db/run", `{"confirm":"shop/restore-db","params":{"DUMP":"x.dump"}}`, authed)
	if rec.Code != http.StatusOK || fc.restore.params["DUMP"] != "x.dump" || fc.restore.user != "me@example.com" {
		t.Fatalf("restore: %d %+v", rec.Code, fc.restore)
	}
	rec = do(s, "POST", "/api/restores/shop/restore-db/run", `{"confirm":"nope"}`, authed)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad confirm should be 400, got %d", rec.Code)
	}
	if !strings.Contains(logs.String(), "action refused or failed") {
		t.Fatal("refusals must be audited too")
	}
	rec = do(s, "POST", "/api/restores/shop/restore-db/run", `not json`, authed)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad json should be 400, got %d", rec.Code)
	}

	rec = do(s, "POST", "/api/workloads/shop/deployment/web/restart", "", authed)
	if rec.Code != http.StatusOK || fc.restarted != "shop/deployment/web" {
		t.Fatalf("restart: %d %q", rec.Code, fc.restarted)
	}

	rec = do(s, "POST", "/api/pods/shop/web-1/restart", "", authed)
	if rec.Code != http.StatusOK || fc.podRestart != "shop/web-1" || !strings.Contains(rec.Body.String(), "deleted pod shop/web-1") {
		t.Fatalf("pod restart: %d %q %s", rec.Code, fc.podRestart, rec.Body)
	}

	rec = do(s, "POST", "/api/argo/argocd/shop/sync", "", authed)
	if rec.Code != http.StatusOK || fc.synced != "argocd/shop by me@example.com" {
		t.Fatalf("sync: %d %q", rec.Code, fc.synced)
	}
}

func TestNewActionsNeedActionsEnabled(t *testing.T) {
	s, fc, _, _ := newServer(Options{AuthHeader: "X-Forwarded-Email"})
	for _, path := range []string{"/api/pods/shop/web-1/restart", "/api/argo/argocd/shop/sync"} {
		if rec := do(s, "POST", path, "", authed); rec.Code != http.StatusForbidden {
			t.Fatalf("%s with actions off: %d", path, rec.Code)
		}
	}
	if fc.podRestart != "" || fc.synced != "" {
		t.Fatalf("actions ran while off: %q %q", fc.podRestart, fc.synced)
	}
}

func TestConfigListsActionNamespaces(t *testing.T) {
	var cfg map[string]any
	s, _, _, _ := newServer(Options{})
	json.Unmarshal(do(s, "GET", "/api/config", "", nil).Body.Bytes(), &cfg)
	if got, ok := cfg["actionNamespaces"].([]any); !ok || len(got) != 0 {
		t.Fatalf("unset actionNamespaces must be an empty list: %v", cfg["actionNamespaces"])
	}
	s, _, _, _ = newServer(Options{ActionNamespaces: []string{"shop-testing"}})
	json.Unmarshal(do(s, "GET", "/api/config", "", nil).Body.Bytes(), &cfg)
	if got, _ := cfg["actionNamespaces"].([]any); len(got) != 1 || got[0] != "shop-testing" {
		t.Fatalf("actionNamespaces = %v", cfg["actionNamespaces"])
	}
}

func TestMetricsEndpoint(t *testing.T) {
	s, _, fm, _ := newServer(Options{})
	rec := do(s, "GET", "/api/metrics/node_cpu?range=24h", "", nil)
	if rec.Code != http.StatusOK || fm.window != 24*time.Hour || !strings.Contains(rec.Body.String(), `"label":"n1"`) {
		t.Fatalf("metrics: %d %s window=%v", rec.Code, rec.Body, fm.window)
	}
	if rec := do(s, "GET", "/api/metrics/node_cpu?range=3y", "", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad range: %d", rec.Code)
	}
	if rec := do(s, "GET", "/api/metrics/node_cpu?from=1000&to=61000", "", nil); rec.Code != http.StatusOK || fm.window != time.Minute || fm.end != time.UnixMilli(61000) {
		t.Fatalf("part of the time: %d, %v until %v", rec.Code, fm.window, fm.end)
	}
	for _, bad := range []string{"from=1000", "to=1000", "from=2000&to=1000", "from=x&to=1000", "from=0&to=604800001"} {
		if rec := do(s, "GET", "/api/metrics/node_cpu?"+bad, "", nil); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, rec.Code)
		}
	}
	if rec := do(s, "GET", "/api/metrics/zzz", "", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown panel: %d", rec.Code)
	}
}

type fakeMachines struct {
	fakeMetrics
	err error
}

func (f *fakeMachines) Machines(_ context.Context, now time.Time) ([]metrics.Machine, error) {
	return []metrics.Machine{{Name: "vm-1", Started: &now}}, f.err
}

func TestMachinesEndpoint(t *testing.T) {
	at := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	answer := func(provider metrics.Provider) (int, string) {
		s := New(&fakeCluster{}, provider, Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return at }})
		rec := do(s, "GET", "/api/machines", "", nil)
		return rec.Code, strings.TrimSpace(rec.Body.String())
	}
	if code, body := answer(&fakeMachines{}); code != http.StatusOK || !strings.Contains(body, `"name":"vm-1"`) || !strings.Contains(body, `"started":"2026-11-26T10:00:00Z"`) {
		t.Errorf("machines: %d %s", code, body)
	}
	if code, body := answer(&fakeMetrics{}); code != http.StatusOK || body != "[]" {
		t.Errorf("a backend without machines: %d %s", code, body)
	}
	if code, body := answer(&fakeMachines{err: metrics.ErrNoAnswer}); code < 500 || !strings.Contains(body, "no answer") {
		t.Errorf("a backend that fails: %d %s", code, body)
	}
}

func TestMetricsNotConfigured(t *testing.T) {
	s := New(&fakeCluster{}, nil, Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if rec := do(s, "GET", "/api/metrics/node_cpu", "", nil); rec.Code != http.StatusNotImplemented {
		t.Fatalf("got %d", rec.Code)
	}
}

func TestLogsEndpoint(t *testing.T) {
	s, fc, _, _ := newServer(Options{})
	rec := do(s, "GET", "/api/pods/shop/web-1/logs?container=c&tail=7&since=2026-11-26T10:00:00Z&until=2026-11-26T11:00:00%2B01:00&level=Warn,%20error&q=%20timeout%20&previous=true", "", nil)
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("logs: %d %q", rec.Code, rec.Body)
	}
	var body kube.Logs
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || len(body.Lines) != 1 || body.Lines[0].Text != "shop/web-1/c" {
		t.Fatalf("body: %v %q", err, rec.Body)
	}
	q := fc.logQuery
	since := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	if q.Container != "c" || q.Tail != 7 || !q.Since.Equal(since) || !q.Until.Equal(since) || q.Contains != "timeout" || !q.Previous ||
		strings.Join(q.Levels, ",") != "warn,error" {
		t.Fatalf("query: %+v", q)
	}

	do(s, "GET", "/api/pods/shop/web-1/logs", "", nil)
	if q := fc.logQuery; q.Tail != 500 || !q.Since.IsZero() || q.Levels != nil || q.Previous {
		t.Fatalf("defaults: %+v", q)
	}

	for _, bad := range []string{"tail=999999", "tail=0", "since=yesterday", "until=2026-11-26", "level=loud", "q=" + strings.Repeat("x", 201)} {
		if rec := do(s, "GET", "/api/pods/shop/web-1/logs?"+bad, "", nil); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d", bad, rec.Code)
		}
	}
}

func TestRollouts(t *testing.T) {
	s, _, _, _ := newServer(Options{AuthHeader: "X-Forwarded-Email", ActionsEnabled: true})
	rec := do(s, "GET", "/api/rollouts/shop/shop", "", authed)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"name":"shop-web"`) {
		t.Fatalf("rollouts: %d %s", rec.Code, rec.Body)
	}
	if rec := do(s, "POST", "/api/deployments/shop/web/rollback", `{"revision":0}`, authed); rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("a rollback that only changes the cluster must not exist: %d %s", rec.Code, rec.Body)
	}
}

func TestRollbackPR(t *testing.T) {
	s, fc, _, logs := newServer(Options{AuthHeader: "X-Forwarded-Email", ActionsEnabled: true})
	rec := do(s, "POST", "/api/argo/argocd/shop/rollback-pr", `{"revision":"abc1234"}`, authed)
	if rec.Code != http.StatusOK || fc.rollbackPR != "argocd/shop@abc1234 by me@example.com" || !strings.Contains(rec.Body.String(), "pull request #1") {
		t.Fatalf("rollback pr: %d %s %q", rec.Code, rec.Body, fc.rollbackPR)
	}
	if !strings.Contains(logs.String(), "rollback-pr") {
		t.Fatal("rollback PRs must be audited")
	}
	fc.rollbackPR = ""
	left, leave := context.WithCancel(t.Context())
	leave()
	req := httptest.NewRequestWithContext(left, "POST", "/api/argo/argocd/shop/rollback-pr", strings.NewReader(`{"revision":"abc1234"}`))
	for k, v := range authed {
		req.Header.Set(k, v)
	}
	if s.ServeHTTP(httptest.NewRecorder(), req); fc.rollbackPR == "" {
		t.Fatal("a closed page must not stop a rollback between its branch and its pull request")
	}
	ro, fc2, _, _ := newServer(Options{AuthHeader: "X-Forwarded-Email"})
	if rec := do(ro, "POST", "/api/argo/argocd/shop/rollback-pr", `{}`, authed); rec.Code != http.StatusForbidden || fc2.rollbackPR != "" {
		t.Fatalf("read-only: %d", rec.Code)
	}
}

type fakeLogin struct{}

func (fakeLogin) User(r *http.Request) string {
	if c, err := r.Cookie("s"); err == nil {
		return c.Value
	}
	return ""
}
func (fakeLogin) LoginURL(next string) string { return "/auth/login?next=" + next }
func (fakeLogin) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /auth/login", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("login page")) })
}

func withSession(user string) map[string]string {
	return map[string]string{"Cookie": "s=" + user, "X-Requested-With": "clusterdeck"}
}

func TestLogin(t *testing.T) {
	s, fc, _, logs := newServer(Options{Login: fakeLogin{}, ActionsEnabled: true, AllowedUsers: []string{"me@example.com"}})

	rec := do(s, "GET", "/api/overview", "", nil)
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), `"login":"/auth/login?next=/"`) {
		t.Fatalf("api without a session: %d %s", rec.Code, rec.Body)
	}
	rec = do(s, "GET", "/index.html?x=1", "", nil)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/auth/login?next=/index.html?x=1" {
		t.Fatalf("page without a session: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := do(s, "GET", "/auth/login", "", nil); rec.Code != http.StatusOK || rec.Body.String() != "login page" {
		t.Fatalf("login routes must be reachable without a session: %d", rec.Code)
	}
	if rec := do(s, "GET", "/healthz", "", nil); rec.Code != http.StatusOK {
		t.Fatalf("healthz: %d", rec.Code)
	}
	if rec := do(s, "GET", "/api/overview", "", map[string]string{"X-Forwarded-Email": "me@example.com"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("an identity header must be ignored when login is on: %d", rec.Code)
	}
	if rec := do(s, "GET", "/api/overview", "", withSession("other@example.com")); rec.Code != http.StatusForbidden {
		t.Fatalf("not on the allowlist: %d", rec.Code)
	}

	var cfg map[string]any
	json.Unmarshal(do(s, "GET", "/api/config", "", withSession("me@example.com")).Body.Bytes(), &cfg)
	if cfg["user"] != "me@example.com" || cfg["actionsEnabled"] != true || cfg["logout"] != "/auth/logout" {
		t.Fatalf("config = %v", cfg)
	}
	rec = do(s, "POST", "/api/cronjobs/shop/db-backup/run", "", withSession("me@example.com"))
	if rec.Code != http.StatusOK || fc.ranCronJob != "shop/db-backup by me@example.com" || !strings.Contains(logs.String(), `"user":"me@example.com"`) {
		t.Fatalf("action as a signed-in user: %d %q", rec.Code, fc.ranCronJob)
	}
}

func TestNoLogoutWithoutLogin(t *testing.T) {
	s, _, _, _ := newServer(Options{AuthHeader: "X-Forwarded-Email"})
	var cfg map[string]any
	json.Unmarshal(do(s, "GET", "/api/config", "", authed).Body.Bytes(), &cfg)
	if cfg["logout"] != "" {
		t.Fatalf("config = %v", cfg)
	}
	if rec := do(s, "GET", "/auth/login", "", authed); rec.Code == http.StatusOK && rec.Body.String() == "login page" {
		t.Fatal("login routes exist without login")
	}
}

func TestActionsOutsideActionNamespacesAreForbidden(t *testing.T) {
	s, fc, _, logs := newServer(Options{AuthHeader: "X-Forwarded-Email", ActionsEnabled: true})
	fc.forbidNS = "shop"
	for _, tc := range []struct{ path, body string }{
		{"/api/cronjobs/shop/db-backup/run", ""},
		{"/api/restores/shop/restore-db/run", `{"confirm":"shop/restore-db"}`},
	} {
		rec := do(s, "POST", tc.path, tc.body, authed)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "actions are not enabled in namespace shop") {
			t.Fatalf("%s: %d %s", tc.path, rec.Code, rec.Body)
		}
	}
	if fc.ranCronJob != "" || fc.restore.user != "" {
		t.Fatalf("refused actions must not run: %q %q", fc.ranCronJob, fc.restore.user)
	}
	if n := strings.Count(logs.String(), "action refused or failed"); n != 2 {
		t.Fatalf("want 2 refusals logged, got %d:\n%s", n, logs)
	}
}

type renewingLogin struct {
	fakeLogin
	renewed int
}

func (l *renewingLogin) Renew(w http.ResponseWriter, _ *http.Request) {
	l.renewed++
	http.SetCookie(w, &http.Cookie{Name: "s", Value: "renewed"})
}

func TestSignedInRequestRenewsSession(t *testing.T) {
	login := &renewingLogin{}
	s, _, _, _ := newServer(Options{Login: login, AllowedUsers: []string{"me@example.com"}})

	rec := do(s, "GET", "/api/overview", "", withSession("me@example.com"))
	if rec.Code != http.StatusOK || login.renewed != 1 || !strings.Contains(rec.Header().Get("Set-Cookie"), "s=renewed") {
		t.Fatalf("signed in: code %d, renewed %d, Set-Cookie %q", rec.Code, login.renewed, rec.Header().Get("Set-Cookie"))
	}
	for name, hdr := range map[string]map[string]string{"no session": nil, "not allowed": withSession("eve@example.com")} {
		before := login.renewed
		do(s, "GET", "/api/overview", "", hdr)
		if login.renewed != before {
			t.Errorf("%s: a refused request renewed the session", name)
		}
	}
}

func TestSignedOutPageStylesUnderCSP(t *testing.T) {
	login, err := auth.New(auth.Config{IssuerURL: "https://id.example.com", ClientID: "c", ClientSecret: "s", RedirectURL: "https://d.example.com/auth/callback"})
	if err != nil {
		t.Fatal(err)
	}
	s, _, _, _ := newServer(Options{Login: login})
	page := do(s, "GET", "/auth/logout", "", nil)
	csp := page.Header().Get("Content-Security-Policy")
	if page.Code != http.StatusOK || !strings.Contains(csp, "style-src 'self'") {
		t.Fatalf("logout: %d CSP %q", page.Code, csp)
	}
	body := page.Body.String()
	if strings.Contains(body, "<style") || strings.Contains(body, "style=") {
		t.Fatalf("the CSP blocks inline CSS on the signed-out page:\n%s", body)
	}
	m := regexp.MustCompile(`<link rel="stylesheet" href="(/[^"]+)">`).FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("the signed-out page links no same-origin stylesheet:\n%s", body)
	}
	css := do(s, "GET", m[1], "", nil)
	if css.Code != http.StatusOK || !strings.HasPrefix(css.Header().Get("Content-Type"), "text/css") {
		t.Fatalf("a signed-out browser cannot load %s: %d %v", m[1], css.Code, css.Header())
	}
}

type fakeReleases struct {
	offers map[string]release.Offer
	asked  []string
	rolled string
	during func(context.Context)
	err    error
}

func (f *fakeReleases) Plan(id string) (release.Plan, error) {
	return release.Plan{Release: id, Confirm: "testing/shop", To: release.Target{ID: "testing-shop-0000001"}}, f.err
}
func (f *fakeReleases) Rollback(ctx context.Context, id string, req platform.RollbackRequest, user string) (string, error) {
	if f.during != nil {
		f.during(ctx)
	}
	f.rolled = fmt.Sprintf("%s %+v by %s", id, req, user)
	return "Merged pull request #9", f.err
}

func (f *fakeReleases) Releases(applications []string) release.List {
	f.asked = applications
	return release.List{Env: "testing", Releases: []release.Shown{{Release: release.Release{ID: "testing-shop-abc1234"}}}, Notices: []string{}, Offers: f.offers}
}
func (f *fakeReleases) Activity(context.Context) release.Activity {
	return release.Activity{List: release.List{Env: "testing", Notices: []string{"careful"}}, Queued: []release.Row{{PR: 7}}}
}

func TestReleasesEndpoints(t *testing.T) {
	fr := &fakeReleases{}
	s, _, _, _ := newServer(Options{Releases: fr, AuthHeader: "X-Forwarded-Email", AllowedUsers: []string{"me@example.com"}})
	rec := do(s, "GET", "/api/releases?application=shop&application=shop-testing", "", authed)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"id":"testing-shop-abc1234"`) || strings.Join(fr.asked, ",") != "shop,shop-testing" {
		t.Fatalf("releases: %d %s, asked %v", rec.Code, rec.Body, fr.asked)
	}
	rec = do(s, "GET", "/api/activity", "", authed)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"queued":[{"app":"","env":"","kind":"","pr":7`) || !strings.Contains(rec.Body.String(), `"notices":["careful"]`) {
		t.Fatalf("activity: %d %s", rec.Code, rec.Body)
	}
	if rec := do(s, "GET", "/api/releases", "", authed); rec.Code != http.StatusBadRequest {
		t.Fatalf("no application: %d, want 400", rec.Code)
	}
	if rec := do(s, "GET", "/api/config", "", authed); !strings.Contains(rec.Body.String(), `"releases":true`) {
		t.Fatalf("config = %s", rec.Body)
	}
	for _, path := range []string{"/api/releases?application=shop", "/api/activity"} {
		if rec := do(s, "GET", path, "", nil); rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s without identity: %d", path, rec.Code)
		}
		if rec := do(s, "GET", path, "", map[string]string{"X-Forwarded-Email": "other@example.com"}); rec.Code != http.StatusForbidden {
			t.Fatalf("%s for someone not allowed: %d", path, rec.Code)
		}
	}
}

func TestReleaseRollback(t *testing.T) {
	const path, body = "/api/releases/testing-shop-abc1234/rollback", `{"to":"testing-shop-0000001","data":"/backups/a.gz","confirm":"testing/shop"}`
	fr := &fakeReleases{}
	s, _, _, logs := newServer(Options{Releases: fr, AuthHeader: "X-Forwarded-Email", ActionsEnabled: true})
	if rec := do(s, "GET", path, "", authed); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"versions":[{"id":"testing-shop-0000001"`) {
		t.Fatalf("plan: %d %s", rec.Code, rec.Body)
	}
	if rec := do(s, "GET", path, "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("plan without identity: %d", rec.Code)
	}
	if rec := do(s, "POST", path, body, map[string]string{"X-Forwarded-Email": "me@example.com"}); rec.Code != http.StatusForbidden || fr.rolled != "" {
		t.Fatalf("without the action header: %d, rolled back %q", rec.Code, fr.rolled)
	}
	if rec := do(s, "POST", path, `{`, authed); rec.Code != http.StatusBadRequest || fr.rolled != "" {
		t.Fatalf("bad body: %d, rolled back %q", rec.Code, fr.rolled)
	}
	rec := do(s, "POST", path, body, authed)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Merged pull request #9") || fr.rolled != "testing-shop-abc1234 {From: To:testing-shop-0000001 Data:/backups/a.gz Confirm:testing/shop} by me@example.com" {
		t.Fatalf("rollback: %d %s, %q", rec.Code, rec.Body, fr.rolled)
	}
	if !strings.Contains(logs.String(), path) || !strings.Contains(logs.String(), "me@example.com") {
		t.Fatalf("a rollback must be audited: %s", logs)
	}
	for err, want := range map[error]int{kube.ErrInvalid: http.StatusBadRequest, kube.ErrForbidden: http.StatusForbidden} {
		fr.err = err
		if rec := do(s, "POST", path, body, authed); rec.Code != want {
			t.Fatalf("%v: %d", err, rec.Code)
		}
		if rec := do(s, "GET", path, "", authed); rec.Code != want {
			t.Fatalf("plan, %v: %d", err, rec.Code)
		}
	}

	ro := &fakeReleases{}
	s, _, _, _ = newServer(Options{Releases: ro, AuthHeader: "X-Forwarded-Email"})
	if rec := do(s, "POST", path, body, authed); rec.Code != http.StatusForbidden || ro.rolled != "" {
		t.Fatalf("read-only: %d, rolled back %q", rec.Code, ro.rolled)
	}
	s, _, _, _ = newServer(Options{AuthHeader: "X-Forwarded-Email", ActionsEnabled: true})
	for _, method := range []string{"GET", "POST"} {
		if rec := do(s, method, path, body, authed); rec.Code != http.StatusNotImplemented {
			t.Fatalf("%s without a recorder: %d", method, rec.Code)
		}
	}
}

func TestARollbackOutlivesItsRequest(t *testing.T) {
	leave, gone := context.WithCancel(context.Background())
	fr := &fakeReleases{during: func(ctx context.Context) {
		gone()
		if err := ctx.Err(); err != nil {
			t.Errorf("the browser left, and the rollback stopped: %v", err)
		}
		if at, ok := ctx.Deadline(); !ok || time.Until(at) > rollbackTimeout {
			t.Errorf("deadline = %v, %v: a hanging GitHub must not hold it forever", at, ok)
		}
	}}
	s, _, _, _ := newServer(Options{Releases: fr, AuthHeader: "X-Forwarded-Email", ActionsEnabled: true})
	req := httptest.NewRequest("POST", "/api/releases/testing-shop-abc1234/rollback", strings.NewReader(`{}`)).WithContext(leave)
	for k, v := range authed {
		req.Header.Set(k, v)
	}
	s.ServeHTTP(httptest.NewRecorder(), req)
	if fr.rolled == "" || leave.Err() == nil {
		t.Fatalf("rolled back %q, request %v", fr.rolled, leave.Err())
	}
}

func TestReleasesNotConfigured(t *testing.T) {
	s, _, _, _ := newServer(Options{})
	for _, path := range []string{"/api/releases?application=shop", "/api/activity"} {
		if rec := do(s, "GET", path, "", nil); rec.Code != http.StatusNotImplemented {
			t.Fatalf("%s: %d, want 501", path, rec.Code)
		}
	}
	if rec := do(s, "GET", "/api/config", "", nil); !strings.Contains(rec.Body.String(), `"releases":false`) {
		t.Fatalf("config = %s", rec.Body)
	}
}

type fakeDocker struct{ err error }

func (f fakeDocker) Jobs(context.Context) ([]doco.Job, error) {
	at := time.Date(2026, 1, 1, 4, 0, 0, 0, time.UTC)
	return []doco.Job{
		{Stack: "testing-web", Name: "cleanup", Schedule: "@daily", Enabled: true, Result: doco.JobSucceeded, LastRunAt: &at},
		{Stack: "testing-web", Name: "index", ScheduleError: "bad", Result: doco.JobFailed, LastRunAt: &at},
	}, f.err
}

func (f fakeDocker) Report(context.Context) (*doco.Report, error) {
	if f.err != nil {
		return nil, f.err
	}
	good, bad := platform.Status{Text: "healthy", Tone: platform.Good}, platform.Status{Text: "exited (1)", Tone: platform.Bad}
	at := time.Date(2026, 1, 1, 4, 0, 0, 0, time.UTC)
	return &doco.Report{Notices: []string{"Runs: no"}, Runs: []doco.Run{
		{ID: "all", Trigger: "poll", State: platform.Status{Text: "running", Tone: platform.Info}, Stacks: []string{"testing-web", "testing-shop"}, FailedStacks: []string{}, CreatedAt: time.Now()},
		{ID: "broke-shop", Trigger: "webhook", State: platform.Status{Text: "failed", Tone: platform.Bad}, Stacks: []string{"testing-web", "testing-shop"}, FailedStacks: []string{"testing-shop"}, Reason: "no image", CreatedAt: at},
		{ID: "mended", State: platform.Status{Text: "failed", Tone: platform.Bad}, Stacks: []string{"testing-gone"}, FailedStacks: []string{"testing-gone"}, CreatedAt: time.Now().Add(-time.Hour)},
		{ID: "long-ago", State: platform.Status{Text: "failed", Tone: platform.Bad}, FailedStacks: []string{"testing-web"}, CreatedAt: at},
	}, Apps: []doco.AppReport{
		{App: doco.App{Stack: "testing-web", App: "web", Env: platform.Testing, Revision: "abc1234", DeployedAt: &at, Status: good, Services: []doco.Service{
			{Name: "web", Container: "testing-web-web-1", Image: "example/web:2", State: "running", Role: doco.RoleService, Status: good},
			{Name: "migrate", Container: "testing-web-migrate-1", Image: "example/web:2", State: "exited", Role: doco.RoleOneShot, Status: good},
			{Name: "debug", Container: "testing-web-debug-1", Image: "example/web:2", State: "exited", Role: doco.RoleService, Manual: true, Status: good},
		}}},
		{App: doco.App{Stack: "testing-shop", App: "shop", Env: platform.Testing, Status: bad, Services: []doco.Service{
			{Name: "web", Container: "shop-web-1", Image: "example/shop:2", State: "running", Role: doco.RoleService, Status: good},
			{Name: "web", Container: "shop-web-2", Image: "example/shop:2", State: "exited", Role: doco.RoleService, Status: bad},
		}}, FailedRun: &doco.Run{ID: "broke-shop", CreatedAt: at, Reason: "no image"}},
	}}, nil
}

type fakeStacks struct {
	rolled string
	err    error
	during func(context.Context)
}

func (f *fakeStacks) Names(context.Context) ([]string, error) { return []string{"testing-web"}, f.err }
func (f *fakeStacks) Plan(_ context.Context, name string) (platform.RollbackPlan, error) {
	return platform.RollbackPlan{From: "abc1234", Confirm: name}, f.err
}
func (f *fakeStacks) RollBack(ctx context.Context, name string, req platform.RollbackRequest, user string) (string, error) {
	if f.during != nil {
		f.during(ctx)
	}
	if f.err != nil {
		return "", f.err
	}
	f.rolled = fmt.Sprintf("%s %+v by %s", name, req, user)
	return "Merged pull request #9", nil
}

func TestStackRollback(t *testing.T) {
	const path = "/api/docker/testing-web/rollback"
	const body = `{"from":"abc1234","to":"def5678","data":"b1","confirm":"testing-web"}`
	fs := &fakeStacks{}
	s, _, _, logs := newServer(Options{Stacks: fs, AuthHeader: "X-Forwarded-Email", ActionsEnabled: true, ViewOnlyUsers: []string{"look@example.com"}})
	if rec := do(s, "GET", path, "", authed); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"from":"abc1234","confirm":"testing-web"`) {
		t.Fatalf("plan: %d %s", rec.Code, rec.Body)
	}
	for name, tc := range map[string]struct {
		method, path, body string
		headers            map[string]string
		want               int
	}{
		"the plan without identity": {"GET", path, "", nil, http.StatusUnauthorized},
		"without identity":          {"POST", path, body, nil, http.StatusUnauthorized},
		"without the action header": {"POST", path, body, map[string]string{"X-Forwarded-Email": "me@example.com"}, http.StatusForbidden},
		"a view-only user":          {"POST", path, body, map[string]string{"X-Forwarded-Email": "look@example.com", "X-Requested-With": "clusterdeck"}, http.StatusForbidden},
		"a bad body":                {"POST", path, "{", authed, http.StatusBadRequest},
	} {
		if rec := do(s, tc.method, tc.path, tc.body, tc.headers); rec.Code != tc.want || fs.rolled != "" {
			t.Errorf("%s: %d, rolled back %q, want %d", name, rec.Code, fs.rolled, tc.want)
		}
	}
	fs.during = func(ctx context.Context) {
		if at, ok := ctx.Deadline(); !ok || time.Until(at) > rollbackTimeout {
			t.Errorf("deadline = %v, %v", at, ok)
		}
	}
	rec := do(s, "POST", path, body, authed)
	if rec.Code != http.StatusOK || fs.rolled != "testing-web {From:abc1234 To:def5678 Data:b1 Confirm:testing-web} by me@example.com" {
		t.Fatalf("rollback: %d %s, %q", rec.Code, rec.Body, fs.rolled)
	}
	if !strings.Contains(logs.String(), path) || !strings.Contains(logs.String(), "me@example.com") {
		t.Fatalf("a rollback must be audited: %s", logs)
	}
	fs.err = kube.ErrInvalid
	for _, method := range []string{"GET", "POST"} {
		if rec := do(s, method, path, body, authed); rec.Code != http.StatusBadRequest {
			t.Errorf("%s refused: %d", method, rec.Code)
		}
	}

	ro := &fakeStacks{}
	s, _, _, _ = newServer(Options{Stacks: ro, AuthHeader: "X-Forwarded-Email"})
	if rec := do(s, "POST", path, body, authed); rec.Code != http.StatusForbidden || ro.rolled != "" {
		t.Errorf("read-only: %d, rolled back %q", rec.Code, ro.rolled)
	}
	s, _, _, _ = newServer(Options{AuthHeader: "X-Forwarded-Email", ActionsEnabled: true})
	for _, method := range []string{"GET", "POST"} {
		if rec := do(s, method, path, body, authed); rec.Code != http.StatusNotImplemented {
			t.Errorf("%s not configured: %d", method, rec.Code)
		}
	}
}

func TestOverviewNamesTheApplicationOfAWarning(t *testing.T) {
	s, fc, _, logs := newServer(Options{})
	if rec := do(s, "GET", "/api/overview", "", nil); !strings.Contains(rec.Body.String(), `"owner":{"env":"production","group":"shop"`) {
		t.Errorf("answer = %s", rec.Body)
	}
	fc.appsErr = errors.New("boom")
	rec := do(s, "GET", "/api/overview", "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"object":"pod/a-1"`) || !strings.Contains(rec.Body.String(), `"owner":null`) {
		t.Errorf("without the apps = %d %s, want the warnings without an application", rec.Code, rec.Body)
	}
	if !strings.Contains(logs.String(), "boom") {
		t.Errorf("log = %q, want the reason", logs)
	}
}

func TestACancelledReadIsAnErrorOnlyWhenItWasSlow(t *testing.T) {
	cancelled := fmt.Errorf("list: %w", context.Canceled)
	for _, tc := range []struct {
		name   string
		err    error
		left   bool
		waited time.Duration
		level  string
	}{
		{"the reader left", cancelled, true, 0, "INFO"},
		{"the reader left while the answer was read", errors.New("unexpected error when reading response body. Please retry. Original error: context canceled"), true, 0, "INFO"},
		{"the reader left just before it was slow", cancelled, true, slowRead - time.Millisecond, "INFO"},
		{"the reader gave up on a slow page", cancelled, true, slowRead, "ERROR"},
		{"the read failed and the reader left", errors.New("refused"), true, 0, "ERROR"},
		{"the read was cancelled with the reader still there", cancelled, false, 0, "ERROR"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, _, _, logs := newServer(Options{})
				ctx, leave := context.WithCancel(t.Context())
				defer leave()
				s.read(func(http.ResponseWriter, *http.Request) error {
					time.Sleep(tc.waited)
					if tc.left {
						leave()
					}
					return tc.err
				}).ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(ctx, "GET", "/api/x", nil))
				if want := `"level":"` + tc.level + `"`; strings.Count(logs.String(), `"level":`) != 1 || !strings.Contains(logs.String(), want) {
					t.Fatalf("logs = %s, want one line with %s", logs, want)
				}
			})
		})
	}
}

func TestARightThatClusterdeckLacksIsLogged(t *testing.T) {
	missing := fmt.Errorf("list pods: %w", apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, "", errors.New("no rule allows it")))
	s, fc, _, logs := newServer(Options{})
	fc.readErr = missing
	if rec := do(s, "GET", "/api/overview", "", nil); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "no rule allows it") {
		t.Errorf("a read the cluster forbids = %d %s, want 403 with the reason", rec.Code, rec.Body)
	}
	if !strings.Contains(logs.String(), `"level":"ERROR"`) || !strings.Contains(logs.String(), "no rule allows it") {
		t.Errorf("logs = %s, want an error with the reason", logs)
	}

	s, fc, _, logs = newServer(Options{AuthHeader: "X-Forwarded-Email", ActionsEnabled: true})
	fc.forbidNS = "shop"
	if rec := do(s, "POST", "/api/cronjobs/shop/db-backup/run", "", authed); rec.Code != http.StatusForbidden || strings.Contains(logs.String(), `"level":"ERROR"`) {
		t.Errorf("an action refused to a user = %d, logs = %s, want 403 and no error", rec.Code, logs)
	}
}

func TestNoPageLogsAnErrorForAReaderWhoLeft(t *testing.T) {
	cancelled := fmt.Errorf("list: %w", context.Canceled)
	for _, path := range []string{"/api/overview", "/api/apps", "/api/containers", "/api/tasks", "/api/activity"} {
		s, fc, _, logs := newServer(Options{Docker: fakeDocker{err: cancelled}, Stacks: &fakeStacks{err: cancelled}})
		fc.readErr, fc.appsErr, fc.jobsErr = cancelled, cancelled, cancelled
		ctx, leave := context.WithCancel(t.Context())
		leave()
		s.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(ctx, "GET", path, nil))
		if !strings.Contains(logs.String(), `"level":"INFO"`) || strings.Contains(logs.String(), `"level":"ERROR"`) {
			t.Errorf("%s: logs = %s, want a note and no error", path, logs)
		}
	}
}
