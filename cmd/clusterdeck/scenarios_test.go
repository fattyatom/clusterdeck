package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// These play what a test cannot cause for real: a cluster, metrics backend or
// GitHub that refuses, breaks or goes away under the running program.

// forbid answers as Kubernetes does when RBAC does not allow a verb on a resource.
func forbid(method, resource string) func(*http.Request) (int, any) {
	group, name, _ := strings.Cut(resource, "/")
	prefix := "/apis/" + group + "/"
	if group == "" {
		prefix = "/api/"
	}
	return func(r *http.Request) (int, any) {
		if r.Method != method || !strings.HasPrefix(r.URL.Path, prefix) || !strings.Contains(r.URL.Path+"/", "/"+name+"/") {
			return 0, nil
		}
		return 403, map[string]any{"apiVersion": "v1", "kind": "Status", "status": "Failure", "reason": "Forbidden", "code": 403,
			"message": fmt.Sprintf("%s is forbidden: not allowed by RBAC", resource)}
	}
}

func TestAClusterThatRefusesAReadIsNamedAndTheRestStillWorks(t *testing.T) {
	pages := []string{"/api/overview", "/api/apps", "/api/containers", "/api/tasks", "/api/restores"}
	for _, tc := range []struct {
		resource string
		closed   []string
	}{
		{"/nodes", []string{"/api/overview"}},
		{"/namespaces", []string{"/api/overview"}},
		{"/events", []string{"/api/overview"}},
		{"/pods", []string{"/api/overview", "/api/apps", "/api/containers"}},
		{"apps/deployments", []string{"/api/apps"}},
		{"apps/statefulsets", []string{"/api/apps"}},
		{"apps/daemonsets", []string{"/api/apps"}},
		{"batch/cronjobs", []string{"/api/tasks"}},
		{"/configmaps", []string{"/api/restores"}},
		{"metrics.k8s.io/nodes", nil},
		{"metrics.k8s.io/pods", nil},
		{"argoproj.io/applications", nil},
	} {
		t.Run(tc.resource, func(t *testing.T) {
			p := startOn(t, &fakeKube{answer: forbid("GET", tc.resource)}, nil)
			for _, page := range pages {
				want := 200
				for _, c := range tc.closed {
					if c == page {
						want = 403
					}
				}
				code, body := p.do(t, "GET", page, nil)
				if code != want {
					t.Errorf("GET %s = %d %v, want %d", page, code, body, want)
				}
				if want == 403 && !strings.Contains(fmt.Sprint(body["error"]), tc.resource+" is forbidden") {
					t.Errorf("GET %s says %q, want it to name %s", page, body["error"], tc.resource)
				}
			}
		})
	}
}

func TestAnActionTheClusterRefusesIsReportedAndAudited(t *testing.T) {
	p := startOn(t, &fakeKube{answer: forbid("PATCH", "apps/deployments")}, map[string]string{"AUTH_HEADER": "X-User", "ACTIONS_ENABLED": "true"})
	code, body := p.do(t, "POST", "/api/workloads/shop/deployment/web/restart", map[string]string{"X-User": "alex@example.com", "X-Requested-With": "clusterdeck"})
	if code != 403 || !strings.Contains(fmt.Sprint(body["error"]), "not allowed by RBAC") {
		t.Errorf("restart = %d %v, want 403 with the cluster's reason", code, body)
	}
	if logs := p.logs.String(); !strings.Contains(logs, "action refused or failed") || !strings.Contains(logs, "alex@example.com") {
		t.Errorf("logs do not say who was refused:\n%s", logs)
	}
}

func TestAClusterThatGoesAwayIsReportedWithoutItsAddress(t *testing.T) {
	p := start(t, nil)
	if code, body := p.do(t, "GET", "/api/overview", nil); code != 200 {
		t.Fatalf("before: %d %v", code, body)
	}
	address := strings.TrimPrefix(p.api.URL, "http://")
	p.api.Close()
	code, body := p.do(t, "GET", "/api/overview", nil)
	if code != 500 || body["error"] != "list nodes: connection refused" {
		t.Errorf("overview = %d %v, want 500 and the reason", code, body)
	}
	if !strings.Contains(p.logs.String(), address) {
		t.Error("the log does not name the address that failed, so nobody can look into it")
	}
	if code, _ := p.do(t, "GET", "/healthz", nil); code != 200 {
		t.Errorf("healthz = %d, want 200: a restart would not bring the cluster back", code)
	}
}

func TestABrokenMetricsBackendOnlyClosesLoad(t *testing.T) {
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()
	for _, provider := range []struct {
		name string
		env  func(url string) map[string]string
	}{
		{"prometheus", func(url string) map[string]string {
			return map[string]string{"METRICS_PROVIDER": "prometheus", "PROMETHEUS_URL": url}
		}},
		{"signoz", func(url string) map[string]string {
			return map[string]string{"METRICS_PROVIDER": "signoz", "SIGNOZ_URL": url, "SIGNOZ_API_KEY": "secret-key"}
		}},
	} {
		for _, tc := range []struct {
			name   string
			status int
			body   string
			want   string
		}{
			{"down", 0, "", "connection refused"},
			{"refuses the key", 401, "bad key", "HTTP 401"},
			{"overloaded", 503, "try later", "HTTP 503"},
			{"a login page in front of it", 200, "<html>Sign in</html>", "decode"},
			{"a failed query", 200, `{"status":"error","error":"too many samples"}`, "too many samples"},
		} {
			t.Run(provider.name+" "+tc.name, func(t *testing.T) {
				url := down.URL
				if tc.status != 0 {
					srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
						w.WriteHeader(tc.status)
						io.WriteString(w, tc.body)
					}))
					defer srv.Close()
					url = srv.URL
				}
				p := start(t, provider.env(url))
				code, body := p.do(t, "GET", "/api/metrics/node_cpu", nil)
				msg := fmt.Sprint(body["error"])
				if code != 500 || !strings.HasPrefix(msg, provider.name+": ") || !strings.Contains(msg, tc.want) {
					t.Errorf("metrics = %d %q, want 500 naming %s and %q", code, msg, provider.name, tc.want)
				}
				if strings.Contains(msg, strings.TrimPrefix(url, "http://")) || strings.Contains(msg+p.logs.String(), "secret-key") {
					t.Errorf("%q gives away the backend's address, or the key was logged", msg)
				}
				if code, _ := p.do(t, "GET", "/api/overview", nil); code != 200 {
					t.Errorf("overview = %d, want 200", code)
				}
			})
		}
	}
}

func TestARollbackGitHubRefusesSaysWhyAndChangesNothing(t *testing.T) {
	const from, to = "3f2a9c1e5b7d44aa", "8d0e4b2aa1c30b7e"
	application := map[string]any{
		"apiVersion": "argoproj.io/v1alpha1", "kind": "Application", "metadata": map[string]any{"name": "shop", "namespace": "argocd"},
		"spec": map[string]any{
			"destination": map[string]any{"namespace": "shop"},
			"syncPolicy":  map[string]any{"automated": map[string]any{"selfHeal": true}},
			"source":      map[string]any{"repoURL": "https://github.com/example/infra", "path": "apps/shop", "targetRevision": "main"},
		},
		"status": map[string]any{"sync": map[string]any{"revision": from}, "history": []any{
			map[string]any{"id": 1, "revision": to}, map[string]any{"id": 2, "revision": from},
		}},
	}
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"a token that expired", 401, "Bad credentials"},
		{"a rate limit", 403, "API rate limit exceeded"},
		{"a repository the token cannot see", 404, "Not Found"},
		{"an outage", 503, "No server is currently available"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var writes []string
			github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					mu.Lock()
					writes = append(writes, r.Method+" "+r.URL.Path)
					mu.Unlock()
				}
				w.WriteHeader(tc.status)
				json.NewEncoder(w).Encode(map[string]string{"message": tc.body})
			}))
			defer github.Close()
			kube := &fakeKube{answer: func(r *http.Request) (int, any) {
				if strings.HasSuffix(r.URL.Path, "/namespaces/argocd/applications/shop") {
					return 200, application
				}
				return 0, nil
			}}
			p := startOn(t, kube, map[string]string{"AUTH_HEADER": "X-User", "ACTIONS_ENABLED": "true", "GITHUB_TOKEN": "secret-token", "GITHUB_API_URL": github.URL})
			code, body := p.do(t, "POST", "/api/argo/argocd/shop/rollback-pr", map[string]string{"X-User": "alex@example.com", "X-Requested-With": "clusterdeck"})
			msg := fmt.Sprint(body["error"])
			if code != 500 || !strings.Contains(msg, fmt.Sprintf("HTTP %d", tc.status)) || !strings.Contains(msg, tc.body) {
				t.Errorf("rollback = %d %q, want 500 with GitHub's reason", code, msg)
			}
			if strings.Contains(msg+p.logs.String(), "secret-token") {
				t.Error("the token was shown or logged")
			}
			mu.Lock()
			defer mu.Unlock()
			if len(writes)+len(p.kube.changed()) != 0 {
				t.Errorf("wrote %v to GitHub and %v to the cluster, want nothing", writes, p.kube.changed())
			}
		})
	}
}
