package main

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
)

// These start the real program from its environment, against a stand-in
// Kubernetes API and identity provider, and talk to it over HTTP.

type buffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *buffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *buffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

type fakeKube struct {
	mu      sync.Mutex
	changes []string
	// answer replaces the usual answer to a request when it returns a status.
	answer func(r *http.Request) (status int, body any)
}

func (k *fakeKube) changed() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]string(nil), k.changes...)
}

var listKinds = map[string]string{
	"nodes": "NodeList", "pods": "PodList", "namespaces": "NamespaceList", "events": "EventList", "configmaps": "ConfigMapList",
	"deployments": "DeploymentList", "statefulsets": "StatefulSetList", "daemonsets": "DaemonSetList", "replicasets": "ReplicaSetList",
	"cronjobs": "CronJobList", "jobs": "JobList", "applications": "ApplicationList",
}

func (k *fakeKube) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if k.answer != nil {
		if status, body := k.answer(r); status != 0 {
			w.WriteHeader(status)
			json.NewEncoder(w).Encode(body)
			return
		}
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	version := strings.Join(parts[1:min(3, len(parts))], "/")
	if parts[0] == "api" {
		version = parts[1]
	}
	if r.Method != http.MethodGet {
		k.mu.Lock()
		k.changes = append(k.changes, r.Method+" "+r.URL.Path)
		k.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"apiVersion": version, "kind": "Deployment", "metadata": map[string]any{"name": parts[len(parts)-1]}})
		return
	}
	kind, ok := listKinds[parts[len(parts)-1]]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(map[string]any{"apiVersion": "v1", "kind": "Status", "status": "Failure", "reason": "NotFound", "code": 404})
		return
	}
	json.NewEncoder(w).Encode(map[string]any{"apiVersion": version, "kind": kind, "metadata": map[string]any{}, "items": []any{}})
}

func kubeconfig(t *testing.T, server string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kubeconfig")
	body := fmt.Sprintf("apiVersion: v1\nkind: Config\nclusters: [{name: c, cluster: {server: %q}}]\nusers: [{name: u, user: {}}]\ncontexts: [{name: x, context: {cluster: c, user: u}}]\ncurrent-context: x\n", server)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

// setenv gives the program exactly these settings, whatever the machine running the tests has set.
func setenv(t *testing.T, env map[string]string) {
	t.Helper()
	for _, key := range []string{"KUBECONFIG", "KUBERNETES_SERVICE_HOST", "GITHUB_TOKEN", "GITHUB_API_URL", "AUTH_HEADER", "CLUSTER_NAME"} {
		t.Setenv(key, "")
	}
	for key, v := range env {
		t.Setenv(key, v)
	}
}

type program struct {
	url  string
	kube *fakeKube
	api  *httptest.Server
	logs *buffer
	done chan error
}

func start(t *testing.T, env map[string]string) *program {
	t.Helper()
	return startOn(t, &fakeKube{}, env)
}

func startOn(t *testing.T, kube *fakeKube, env map[string]string) *program {
	t.Helper()
	p := &program{kube: kube, logs: &buffer{}, done: make(chan error, 1)}
	api := httptest.NewServer(p.kube)
	t.Cleanup(api.Close)
	p.api = api
	addr := env["LISTEN_ADDR"]
	if addr == "" {
		addr = freeAddr(t)
	}
	setenv(t, env)
	t.Setenv("KUBECONFIG", kubeconfig(t, api.URL))
	t.Setenv("LISTEN_ADDR", addr)
	p.url = "http://" + addr
	go func() { p.done <- run(slog.New(slog.NewJSONHandler(p.logs, nil))) }()
	poll, deadline := time.NewTicker(10*time.Millisecond), time.After(20*time.Second)
	defer poll.Stop()
	for serving := false; !serving; {
		select {
		case err := <-p.done:
			t.Fatalf("stopped before it served: %v", err)
		case <-deadline:
			t.Fatalf("never answered /healthz; logs:\n%s", p.logs)
		case <-poll.C:
			if res, err := http.Get(p.url + "/healthz"); err == nil {
				res.Body.Close()
				serving = true
			}
		}
	}
	t.Cleanup(func() { p.stop(t) })
	return p
}

// stop asks the program to end as Kubernetes does, once.
func (p *program) stop(t *testing.T) {
	t.Helper()
	if p.done == nil {
		return
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-p.done:
		if err != nil {
			t.Errorf("SIGTERM ended the program with %v, want a clean stop", err)
		}
	case <-time.After(15 * time.Second):
		t.Error("SIGTERM did not stop the program")
	}
	p.done = nil
}

func (p *program) do(t *testing.T, method, path string, headers map[string]string) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(method, p.url+path, strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var body map[string]any
	json.NewDecoder(res.Body).Decode(&body)
	return res.StatusCode, body
}

func TestDefaultsServeTheClusterReadOnly(t *testing.T) {
	p := start(t, map[string]string{"CLUSTER_NAME": "my-cluster"})
	code, cfg := p.do(t, "GET", "/api/config", nil)
	if code != 200 || cfg["clusterName"] != "my-cluster" || cfg["actionsEnabled"] != false || cfg["metricsProvider"] != "none" ||
		cfg["docker"] != false || cfg["releases"] != false {
		t.Fatalf("config = %d %v, want everything optional off", code, cfg)
	}
	for _, path := range []string{"/api/overview", "/api/apps", "/api/containers", "/api/tasks", "/api/restores"} {
		if code, body := p.do(t, "GET", path, nil); code != 200 {
			t.Errorf("GET %s = %d %v, want 200 from an empty cluster", path, code, body)
		}
	}
	if code, _ := p.do(t, "POST", "/api/workloads/shop/deployment/web/restart", map[string]string{"X-Requested-With": "clusterdeck"}); code != 403 {
		t.Errorf("restart = %d, want 403 with actions off", code)
	}
	if got := p.kube.changed(); len(got) != 0 {
		t.Errorf("changed the cluster: %v", got)
	}
}

func TestSettingsReachTheServer(t *testing.T) {
	p := start(t, map[string]string{
		"AUTH_HEADER": "X-User", "AUTH_ALLOWED_USERS": "alex@example.com",
		"ACTIONS_ENABLED": "true", "ACTIONS_NAMESPACES": "shop-testing", "AUTO_ROLLBACK_ENABLED": "true", "AUTO_ROLLBACK_APPS": "shop-testing,docker/testing-wiki", "DOCO_CD_DEPLOY_CONFIG": ".doco-cd.testing.yml",
		"METRICS_PROVIDER": "prometheus", "PROMETHEUS_URL": "http://127.0.0.1:1",
		"DOCO_CD_URL": "http://127.0.0.1:1", "DOCO_CD_API_KEY": "k",
		"GITHUB_TOKEN": "t", "ROLLBACK_SERVICE_URL": "http://127.0.0.1:1", "GITHUB_API_URL": "http://127.0.0.1:1", "HEALTH_POLICY_PATH": "health/policy.json",
		"RELEASES_REPO": "example/infra", "RELEASES_ENV": "testing", "RELEASES_NAMESPACE": "deck-testing",
	})
	alex := map[string]string{"X-User": "alex@example.com", "X-Requested-With": "clusterdeck"}
	if code, _ := p.do(t, "GET", "/api/config", nil); code != 401 {
		t.Errorf("nobody = %d, want 401", code)
	}
	if code, _ := p.do(t, "GET", "/api/config", map[string]string{"X-User": "sam@example.com"}); code != 403 {
		t.Errorf("a user who is not on the list = %d, want 403", code)
	}
	code, cfg := p.do(t, "GET", "/api/config", alex)
	if code != 200 || cfg["user"] != "alex@example.com" {
		t.Fatalf("config = %d %v", code, cfg)
	}
	for key, want := range map[string]any{"actionsEnabled": true, "releases": true, "docker": true, "metricsProvider": "prometheus"} {
		if cfg[key] != want {
			t.Errorf("config %s = %v, want %v", key, cfg[key], want)
		}
	}
	if got := fmt.Sprint(cfg["autoRollbackApps"]); got != "[shop-testing docker/testing-wiki]" {
		t.Errorf("autoRollbackApps = %s", got)
	}
	for ns, want := range map[string]int{"shop": 403, "shop-testing": 200} {
		if code, body := p.do(t, "POST", "/api/workloads/"+ns+"/deployment/web/restart", alex); code != want {
			t.Errorf("restart in %s = %d %v, want %d", ns, code, body, want)
		}
	}
	var restarts []string
	for _, c := range p.kube.changed() {
		if strings.Contains(c, "/deployments/") {
			restarts = append(restarts, c)
		}
	}
	if want := "PATCH /apis/apps/v1/namespaces/shop-testing/deployments/web"; len(restarts) != 1 || restarts[0] != want {
		t.Errorf("Deployment changes = %v, want only %q", restarts, want)
	}
	const watched = "docker apps could not be read for their checks"
	for end := time.Now().Add(5 * time.Second); !strings.Contains(p.logs.String(), watched); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the Docker apps are not watched")
		}
	}
}

func TestHalfConfiguredFeaturesStayOffAndSaySo(t *testing.T) {
	p := start(t, map[string]string{"DOCO_CD_URL": "http://127.0.0.1:1", "DOCO_CD_DEPLOY_CONFIG": ".doco-cd.testing.yml", "RELEASES_REPO": "example/infra", "RELEASES_ENV": "testing", "RELEASES_NAMESPACE": "deck-testing"})
	_, cfg := p.do(t, "GET", "/api/config", nil)
	if cfg["docker"] != false {
		t.Errorf("config = %v, want docker off", cfg)
	}
	for _, want := range []string{"Docker view off", "rollback of Docker apps off", "there is no GITHUB_TOKEN or GitHub App"} {
		if !strings.Contains(p.logs.String(), want) {
			t.Errorf("logs do not say %q", want)
		}
	}
}

func TestRefusesToStart(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	config := kubeconfig(t, "http://127.0.0.1:1")
	oidc := map[string]string{"OIDC_ISSUER_URL": "https://id.example.com", "OIDC_CLIENT_ID": "c", "OIDC_CLIENT_SECRET": "s", "OIDC_REDIRECT_URL": "https://deck.example.com/wrong"}
	for _, tc := range []struct {
		name string
		env  map[string]string
		want string
	}{
		{"a setting that is not valid", map[string]string{"ACTIONS_ENABLED": "true"}, "ACTIONS_ENABLED=true needs"},
		{"no cluster to talk to", map[string]string{"KUBECONFIG": ""}, "in-cluster"},
		{"a kubeconfig that is not there", map[string]string{"KUBECONFIG": filepath.Join(t.TempDir(), "none")}, "none"},
		{"a selector that would match everything", map[string]string{"BACKUP_SELECTOR": "a=(b"}, "selector"},
		{"a GitHub App key that is not a key", map[string]string{"GITHUB_APP_ID": "1", "GITHUB_APP_PRIVATE_KEY": "nope"}, "GITHUB_APP_PRIVATE_KEY"},
		{"a login that would never come back", oidc, "/auth/callback"},
		{"a port in use", map[string]string{"LISTEN_ADDR": taken.Addr().String()}, "address already in use"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{"KUBECONFIG": config, "LISTEN_ADDR": "127.0.0.1:0"}
			for k, v := range tc.env {
				env[k] = v
			}
			setenv(t, env)
			err := run(slog.New(slog.NewJSONHandler(io.Discard, nil)))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("run() = %v, want an error naming %q", err, tc.want)
			}
		})
	}
}

// identityProvider signs whoever email names in at once, without a login form.
func identityProvider(t *testing.T, email *string) string {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var srv *httptest.Server
	var nonce string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"issuer": srv.URL, "authorization_endpoint": srv.URL + "/authorize", "token_endpoint": srv.URL + "/token",
			"jwks_uri": srv.URL + "/jwks", "id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("GET /jwks", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("GET /authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		nonce = q.Get("nonce")
		http.Redirect(w, r, q.Get("redirect_uri")+"?"+url.Values{"code": {"good"}, "state": {q.Get("state")}}.Encode(), http.StatusFound)
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, _ *http.Request) {
		signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithHeader("kid", "k1"))
		if err != nil {
			t.Error(err)
			return
		}
		claims, _ := json.Marshal(map[string]any{
			"iss": srv.URL, "aud": "deck", "sub": "1", "nonce": nonce, "email": *email, "email_verified": true,
			"iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
		})
		sig, _ := signer.Sign(claims)
		token, _ := sig.CompactSerialize()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"access_token": "a", "token_type": "Bearer", "id_token": token})
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestSignInWithTheIdentityProvider(t *testing.T) {
	email := "alex@example.com"
	addr := freeAddr(t)
	p := start(t, map[string]string{
		"LISTEN_ADDR": addr, "AUTH_ALLOWED_USERS": "alex@example.com",
		"OIDC_ISSUER_URL": identityProvider(t, &email), "OIDC_CLIENT_ID": "deck", "OIDC_CLIENT_SECRET": "s",
		"OIDC_REDIRECT_URL": "http://" + addr + "/auth/callback", "SESSION_SECRET": strings.Repeat("s", 32),
	})
	if code, body := p.do(t, "GET", "/api/config", nil); code != 401 || !strings.HasPrefix(fmt.Sprint(body["login"]), "/auth/login") {
		t.Fatalf("signed out = %d %v, want 401 with where to sign in", code, body)
	}
	visit := func(client *http.Client, path string) (*http.Response, string) {
		res, err := client.Get(p.url + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		return res, string(body)
	}
	browser := func() *http.Client {
		jar, _ := cookiejar.New(nil)
		return &http.Client{Jar: jar}
	}

	allowed := browser()
	if res, _ := visit(allowed, "/api/config"); res.StatusCode != 401 {
		t.Fatalf("a new browser = %d, want 401", res.StatusCode)
	}
	if res, _ := visit(allowed, "/"); res.Request.URL.Host != addr || res.Request.URL.Path != "/" {
		t.Fatalf("signing in ended at %s, want the page that was asked for", res.Request.URL)
	}
	if res, body := visit(allowed, "/api/config"); res.StatusCode != 200 || !strings.Contains(body, `"user":"alex@example.com"`) || !strings.Contains(body, `"logout":"/auth/logout"`) {
		t.Fatalf("signed in = %d %s", res.StatusCode, body)
	}

	email = "sam@example.com"
	refused := browser()
	visit(refused, "/")
	if res, body := visit(refused, "/api/config"); res.StatusCode != 403 || strings.Contains(body, "clusterName") {
		t.Fatalf("a signed-in user who is not on the list = %d %s, want 403 and nothing else", res.StatusCode, body)
	}
}
