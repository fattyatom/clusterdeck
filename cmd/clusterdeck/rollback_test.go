package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// argoApplication is what a cluster answers about one application that Argo CD
// deployed twice.
func argoApplication(r *http.Request) (int, any) {
	if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, "/namespaces/argocd/applications/shop-testing") {
		return 0, nil
	}
	return 200, map[string]any{
		"apiVersion": "argoproj.io/v1alpha1", "kind": "Application", "metadata": map[string]any{"name": "shop-testing", "namespace": "argocd"},
		"spec": map[string]any{
			"destination": map[string]any{"namespace": "shop-testing"},
			"source":      map[string]any{"repoURL": "https://github.com/acme/infra.git", "path": "apps/shop/testing", "targetRevision": "main"},
		},
		"status": map[string]any{
			"sync":    map[string]any{"status": "Synced", "revision": "3333333ccc"},
			"history": []any{map[string]any{"id": 1, "revision": "2222222bbb"}, map[string]any{"id": 2, "revision": "3333333ccc"}},
		},
	}
}

func TestWithARollbackServiceRollbacksGoThroughIt(t *testing.T) {
	var asked, authorization string
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		asked, authorization = string(body), r.Header.Get("Authorization")
		json.NewEncoder(w).Encode(map[string]any{"number": 9, "url": "https://github.com/acme/infra/pull/9"})
	}))
	defer service.Close()
	wrote := false
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wrote = wrote || r.Method != http.MethodGet
		http.NotFound(w, r)
	}))
	defer github.Close()
	token := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(token, []byte("made-for-the-service\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := startOn(t, &fakeKube{answer: argoApplication}, map[string]string{
		"AUTH_HEADER": "X-User", "ACTIONS_ENABLED": "true", "GITHUB_TOKEN": "t", "GITHUB_API_URL": github.URL,
		"ROLLBACK_SERVICE_URL": service.URL, "ROLLBACK_SERVICE_TOKEN_FILE": token,
	})
	code, body := p.do(t, "POST", "/api/argo/argocd/shop-testing/rollback-pr", map[string]string{"X-User": "alex@example.com", "X-Requested-With": "clusterdeck"})
	if code != 200 || !strings.Contains(fmt.Sprint(body), "https://github.com/acme/infra/pull/9") {
		t.Fatalf("rollback = %d %v, want the service's pull request", code, body)
	}
	if authorization != "Bearer made-for-the-service" {
		t.Errorf("the service got %q, want the token of the file", authorization)
	}
	for _, want := range []string{`"application":"shop-testing"`, `"from":"3333333ccc"`, `"to":"2222222bbb"`, `"user":"alex@example.com"`} {
		if !strings.Contains(asked, want) {
			t.Errorf("the service was asked %s, want %s in it", asked, want)
		}
	}
	if wrote {
		t.Error("clusterdeck wrote to GitHub itself")
	}
}
