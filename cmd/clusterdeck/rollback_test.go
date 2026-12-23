package main

import (
	"encoding/base64"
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

func TestADockerAppIsRolledBackThroughTheService(t *testing.T) {
	var asked string
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		asked = string(body)
		json.NewEncoder(w).Encode(map[string]any{"number": 9, "url": "https://github.com/acme/infra/pull/9"})
	}))
	defer service.Close()
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/repos/acme/infra/contents/.doco-cd.testing.yml" || r.URL.Query().Get("ref") != "live" {
			http.NotFound(w, r)
			return
		}
		file := base64.StdEncoding.EncodeToString([]byte("name: testing-shop\nworking_dir: apps/shop\n---\nname: testing-blog\nworking_dir: apps/blog\n"))
		json.NewEncoder(w).Encode(map[string]any{"type": "file", "encoding": "base64", "content": file})
	}))
	defer github.Close()
	token := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(token, []byte("t"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := startOn(t, &fakeKube{}, map[string]string{
		"AUTH_HEADER": "X-User", "ACTIONS_ENABLED": "true", "GITHUB_TOKEN": "t", "GITHUB_API_URL": github.URL,
		"ROLLBACK_SERVICE_URL": service.URL, "ROLLBACK_SERVICE_TOKEN_FILE": token,
		"DOCO_CD_URL": "http://127.0.0.1:1", "DOCO_CD_API_KEY": "k", "DOCO_CD_DEPLOY_CONFIG": ".doco-cd.testing.yml", "DOCO_CD_ROLLBACK_STACKS": "testing-shop", "RELEASES_REPO": "acme/infra", "RELEASES_BRANCH": "live",
	})
	rollBack := func(stack string) (int, string) {
		req, _ := http.NewRequest("POST", p.url+"/api/docker/"+stack+"/rollback", strings.NewReader(`{"from":"3333333","to":"2222222","confirm":"`+stack+`"}`))
		req.Header.Set("X-User", "alex@example.com")
		req.Header.Set("X-Requested-With", "clusterdeck")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		answer, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(answer)
	}
	if status, answer := rollBack("testing-blog"); status != 400 || asked != "" {
		t.Errorf("a stack that is not listed = %d %s, the service was asked %q", status, answer, asked)
	}
	if status, answer := rollBack("testing-shop"); status != 200 || !strings.Contains(answer, "Merged pull request #9") {
		t.Fatalf("rollback = %d %s", status, answer)
	}
	for _, want := range []string{`"stack":"testing-shop"`, `"from":"3333333"`, `"to":"2222222"`, `"user":"alex@example.com"`, `"merge":true`} {
		if !strings.Contains(asked, want) {
			t.Errorf("the service was asked %s, want %s in it", asked, want)
		}
	}
}
