package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	authv1 "k8s.io/api/authentication/v1"
	"k8s.io/client-go/kubernetes/scheme"
)

// These start the real program from its environment, against a stand-in
// Kubernetes API and GitHub, and talk to it over HTTP.

const caller = "system:serviceaccount:clusterdeck:clusterdeck"

// cluster knows two tokens and one application, which deploys to shop-testing.
func cluster(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch {
	case strings.HasSuffix(r.URL.Path, "/tokenreviews"):
		var review authv1.TokenReview
		body, _ := io.ReadAll(r.Body)
		if _, _, err := scheme.Codecs.UniversalDeserializer().Decode(body, nil, &review); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		user := map[string]string{"clusterdeck": caller, "stranger": "system:serviceaccount:blog:blog"}[review.Spec.Token]
		review.APIVersion, review.Kind = "authentication.k8s.io/v1", "TokenReview"
		review.Status = authv1.TokenReviewStatus{Authenticated: user != "", Audiences: review.Spec.Audiences, User: authv1.UserInfo{Username: user}}
		json.NewEncoder(w).Encode(review)
	case strings.HasSuffix(r.URL.Path, "/namespaces/argocd/applications/shop-testing"):
		json.NewEncoder(w).Encode(map[string]any{
			"apiVersion": "argoproj.io/v1alpha1", "kind": "Application", "metadata": map[string]any{"name": "shop-testing", "namespace": "argocd"},
			"spec": map[string]any{
				"destination": map[string]any{"namespace": "shop-testing"},
				"source":      map[string]any{"repoURL": "https://github.com/acme/infra.git", "path": "apps/shop/testing", "targetRevision": "main"},
			},
			"status": map[string]any{"history": []any{map[string]any{"id": 1, "revision": "2222222bbb"}, map[string]any{"id": 2, "revision": "3333333ccc"}}},
		})
	default:
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(map[string]any{"apiVersion": "v1", "kind": "Status", "status": "Failure", "reason": "NotFound", "code": 404})
	}
}

func settings(t *testing.T, server string) map[string]string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kubeconfig")
	body := fmt.Sprintf("apiVersion: v1\nkind: Config\nclusters: [{name: c, cluster: {server: %q}}]\nusers: [{name: u, user: {}}]\ncontexts: [{name: x, context: {cluster: c, user: u}}]\ncurrent-context: x\n", server)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return map[string]string{
		"KUBECONFIG": path, "KUBERNETES_SERVICE_HOST": "", "LISTEN_ADDR": "127.0.0.1:0", "GITHUB_API_URL": "http://127.0.0.1:1", "GITHUB_TOKEN": "t",
		"GITHUB_APP_ID": "", "GITHUB_APP_PRIVATE_KEY": "", "ROLLBACK_REPO": "acme/infra", "ROLLBACK_NAMESPACES": "shop-testing", "ROLLBACK_CALLER": caller,
		"DOCO_CD_DEPLOY_CONFIG": ".doco-cd.testing.yml",
	}
}

func TestSettingsReachTheService(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(cluster))
	defer api.Close()
	var github []string
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		github = append(github, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer hub.Close()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	env := settings(t, api.URL)
	env["LISTEN_ADDR"], env["GITHUB_API_URL"], env["ROLLBACK_AUTO_APPS"] = addr, hub.URL, "docker/testing-shop,docker/testing-wiki"
	env["DOCO_CD_ROLLBACK_STACKS"] = "testing-shop,testing-blog"
	for k, v := range env {
		t.Setenv(k, v)
	}
	done := make(chan error, 1)
	go func() { done <- run(slog.New(slog.NewJSONHandler(io.Discard, nil))) }()
	poll, deadline := time.NewTicker(10*time.Millisecond), time.After(20*time.Second)
	defer poll.Stop()
	for serving := false; !serving; {
		select {
		case err := <-done:
			t.Fatalf("stopped before it served: %v", err)
		case <-deadline:
			t.Fatal("never answered /healthz")
		case <-poll.C:
			if res, err := http.Get("http://" + addr + "/healthz"); err == nil {
				res.Body.Close()
				serving = true
			}
		}
	}

	ask := func(token, to string) (int, string) {
		body := fmt.Sprintf(`{"application":"shop-testing","from":"3333333ccc","to":%q,"user":"alex@example.com","merge":true}`, to)
		req, _ := http.NewRequest("POST", "http://"+addr+"/v1/rollbacks", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		answer, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(answer)
	}
	for _, tc := range []struct {
		name, token, to string
		status          int
	}{
		{"an unknown token", "nobody", "2222222bbb", 401},
		{"another account", "stranger", "2222222bbb", 403},
		{"a version Argo CD never deployed", "clusterdeck", "9999999fff", 422},
	} {
		if status, answer := ask(tc.token, tc.to); status != tc.status || len(github) != 0 {
			t.Errorf("%s = %d %s after %v at GitHub, want %d and GitHub not asked", tc.name, status, answer, github, tc.status)
		}
	}
	if status, answer := ask("clusterdeck", "2222222bbb"); status != 502 {
		t.Errorf("with GitHub down = %d %s, want 502", status, answer)
	}
	if len(github) == 0 || !strings.HasPrefix(github[0], "GET /repos/acme/infra/") || !strings.HasSuffix(github[0], "Bearer t") {
		t.Errorf("GitHub was asked %v, want acme/infra read with the token first", github)
	}

	for name, want := range map[string]int{"testing-shop": 502, "testing-blog": 422, "testing-wiki": 422} {
		body := fmt.Sprintf(`{"stack":%q,"from":"3333333","to":"2222222","auto":true,"merge":true}`, name)
		req, _ := http.NewRequest("POST", "http://"+addr+"/v1/rollbacks", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer clusterdeck")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Errorf("%s without a person = %d, want %d: only testing-shop is listed", name, res.StatusCode, want)
		}
	}

	github = nil
	req, _ := http.NewRequest("POST", "http://"+addr+"/v1/rollbacks", strings.NewReader(`{"stack":"testing-shop","from":"3333333","to":"2222222","user":"alex@example.com","merge":true}`))
	req.Header.Set("Authorization", "Bearer clusterdeck")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if len(github) != 1 || !strings.HasPrefix(github[0], "GET /repos/acme/infra/contents/.doco-cd.testing.yml ") {
		t.Errorf("for a stack GitHub was asked %v, want the deployment file", github)
	}

	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("SIGTERM ended the program with %v, want a clean stop", err)
		}
	case <-time.After(15 * time.Second):
		t.Error("SIGTERM did not stop the program")
	}
}

func TestRefusesToStart(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	for _, tc := range []struct{ name, key, value, want string }{
		{"no caller", "ROLLBACK_CALLER", "", "ROLLBACK_CALLER"},
		{"no cluster to talk to", "KUBECONFIG", "", "in-cluster"},
		{"a GitHub App key that is not a key", "GITHUB_APP_PRIVATE_KEY", "nope", "GITHUB_APP_PRIVATE_KEY"},
		{"a port in use", "LISTEN_ADDR", taken.Addr().String(), "address already in use"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := settings(t, "http://127.0.0.1:1")
			env[tc.key] = tc.value
			if tc.key == "GITHUB_APP_PRIVATE_KEY" {
				env["GITHUB_APP_ID"] = "1"
			}
			for k, v := range env {
				t.Setenv(k, v)
			}
			if err := run(slog.New(slog.NewJSONHandler(io.Discard, nil))); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("run() = %v, want an error naming %q", err, tc.want)
			}
		})
	}
}
