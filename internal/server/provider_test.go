package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/fattyatom/clusterdeck/internal/kube"
)

var (
	_ Provider   = (*kube.Client)(nil)
	_ KubeExtras = (*kube.Client)(nil)
)

// plainProvider hides the KubeExtras methods of the fake it wraps.
type plainProvider struct{ Provider }

func TestProviderWithoutKubeExtras(t *testing.T) {
	base, fc, _, logs := newServer(Options{})
	s := New(plainProvider{fc}, nil, Options{AuthHeader: "X-Forwarded-Email", ActionsEnabled: true, Logger: base.opts.Logger})

	for _, tc := range []struct{ name, method, path, body string }{
		{"logs", "GET", "/api/pods/shop/web-1/logs", ""},
		{"rollouts", "GET", "/api/rollouts/shop/shop", ""},
		{"pod restart", "POST", "/api/pods/shop/web-1/restart", ""},
		{"cluster rollback", "POST", "/api/deployments/shop/web/rollback", `{"revision":1}`},
		{"rollback pull request", "POST", "/api/argo/argocd/shop/rollback-pr", `{"revision":"abc"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := do(s, tc.method, tc.path, tc.body, authed)
			if rec.Code != http.StatusNotImplemented || !strings.Contains(rec.Body.String(), ErrNotSupported.Error()) {
				t.Fatalf("%s %s = %d %s, want 501 %q", tc.method, tc.path, rec.Code, rec.Body, ErrNotSupported)
			}
		})
	}
	if fc.podRestart != "" || fc.rolledBack != "" || fc.rollbackPR != "" {
		t.Fatalf("an unsupported action ran: %+v", fc)
	}
	if strings.Contains(logs.String(), `"msg":"request failed"`) {
		t.Fatalf("an unsupported request is not a server error: %s", logs)
	}

	for _, path := range []string{"/api/overview", "/api/apps", "/api/containers", "/api/tasks", "/api/restores"} {
		if rec := do(s, "GET", path, "", authed); rec.Code != http.StatusOK {
			t.Fatalf("%s = %d %s, want 200 from any Provider", path, rec.Code, rec.Body)
		}
	}
	if rec := do(s, "POST", "/api/workloads/shop/deployment/web/restart", "", authed); rec.Code != http.StatusOK || fc.restarted != "shop/deployment/web" {
		t.Fatalf("restart = %d %q, want it to run on any Provider", rec.Code, fc.restarted)
	}
}
