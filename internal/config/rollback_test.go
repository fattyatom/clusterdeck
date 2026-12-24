package config

import (
	"maps"
	"reflect"
	"strings"
	"testing"
	"time"
)

var serviceEnv = map[string]string{
	"ROLLBACK_REPO": "acme/infra", "ROLLBACK_NAMESPACES": " shop-testing, photos-testing,",
	"ROLLBACK_CALLER": "system:serviceaccount:clusterdeck:clusterdeck", "GITHUB_TOKEN": "t",
}

func serviceWith(change map[string]string) map[string]string {
	e := maps.Clone(serviceEnv)
	maps.Copy(e, change)
	return e
}

func TestRollbackServiceDefaults(t *testing.T) {
	c, err := RollbackServiceFromEnv(env(serviceEnv))
	if err != nil {
		t.Fatal(err)
	}
	want := &RollbackService{
		ListenAddr: ":8080", GitHubToken: "t", GitHubAPIURL: "https://api.github.com", Repo: "acme/infra", Branch: "main",
		Namespaces: []string{"shop-testing", "photos-testing"}, Caller: "system:serviceaccount:clusterdeck:clusterdeck",
		Audience: "clusterdeck-rollback", ArgoNamespace: "argocd", AppInterval: 10 * time.Minute, HourlyLimit: 6,
	}
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("got  %+v\nwant %+v", c, want)
	}
}

func TestRollbackServiceSettings(t *testing.T) {
	c, err := RollbackServiceFromEnv(env(serviceWith(map[string]string{
		"LISTEN_ADDR": ":9090", "KUBECONFIG": "/k", "GITHUB_TOKEN": "", "GITHUB_API_URL": "https://git.example.com/api/v3", "GITHUB_APP_ID": "1", "GITHUB_APP_PRIVATE_KEY": "k",
		"DOCO_CD_DEPLOY_CONFIG": "hosts/.doco-cd.testing.yml", "DOCO_CD_ROLLBACK_STACKS": "testing-wiki, testing-shop", "ROLLBACK_BRANCH": "live", "ROLLBACK_AUDIENCE": "a", "ARGOCD_NAMESPACE": "gitops", "ROLLBACK_AUTO_APPS": "shop-testing, docker/testing-wiki", "ROLLBACK_APP_INTERVAL": "0s", "ROLLBACK_HOURLY_LIMIT": "1",
	})))
	if err != nil {
		t.Fatal(err)
	}
	want := &RollbackService{
		ListenAddr: ":9090", Kubeconfig: "/k", GitHubAPIURL: "https://git.example.com/api/v3", GitHubAppID: "1", GitHubAppPrivateKey: "k", Repo: "acme/infra", Branch: "live",
		Namespaces: []string{"shop-testing", "photos-testing"}, Caller: "system:serviceaccount:clusterdeck:clusterdeck", Audience: "a", DocoCDDeployConfig: "hosts/.doco-cd.testing.yml", ArgoNamespace: "gitops", HourlyLimit: 1,
		RollbackStacks: []string{"testing-wiki", "testing-shop"}, AutoApps: []string{"shop-testing", "docker/testing-wiki"},
	}
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("got  %+v\nwant %+v", c, want)
	}
}

func TestRollbackServiceDoesNotStartHalfConfigured(t *testing.T) {
	for name, tc := range map[string]struct{ key, value, says string }{
		"no repository":                   {"ROLLBACK_REPO", "", "ROLLBACK_REPO"},
		"not owner/name":                  {"ROLLBACK_REPO", "infra", "ROLLBACK_REPO"},
		"a URL":                           {"ROLLBACK_REPO", "https://github.com/acme/infra", "ROLLBACK_REPO"},
		"no namespaces":                   {"ROLLBACK_NAMESPACES", " , ", "ROLLBACK_NAMESPACES"},
		"a deployment file elsewhere":     {"DOCO_CD_DEPLOY_CONFIG", "../x.yml", "DOCO_CD_DEPLOY_CONFIG"},
		"a stack that is a path":          {"DOCO_CD_ROLLBACK_STACKS", "apps/shop", "DOCO_CD_ROLLBACK_STACKS"},
		"an automatic app that is a path": {"ROLLBACK_AUTO_APPS", "apps/shop", "ROLLBACK_AUTO_APPS"},
		"an automatic stack, but no file": {"ROLLBACK_AUTO_APPS", "docker/testing-shop", "DOCO_CD_DEPLOY_CONFIG"},
		"no caller":                       {"ROLLBACK_CALLER", "", "ROLLBACK_CALLER"},
		"a caller that is no account":     {"ROLLBACK_CALLER", "clusterdeck", "ROLLBACK_CALLER"},
		"a group of accounts":             {"ROLLBACK_CALLER", "system:serviceaccounts:clusterdeck", "ROLLBACK_CALLER"},
		"no GitHub access":                {"GITHUB_TOKEN", "", "GITHUB_APP_ID"},
		"half an App":                     {"GITHUB_APP_ID", "1", "GITHUB_APP_PRIVATE_KEY"},
		"HEAD for a branch":               {"ROLLBACK_BRANCH", "HEAD", "ROLLBACK_BRANCH"},
		"an interval in no unit":          {"ROLLBACK_APP_INTERVAL", "10", "ROLLBACK_APP_INTERVAL"},
		"a negative interval":             {"ROLLBACK_APP_INTERVAL", "-1m", "ROLLBACK_APP_INTERVAL"},
		"a limit of nothing":              {"ROLLBACK_HOURLY_LIMIT", "0", "ROLLBACK_HOURLY_LIMIT"},
		"a limit that is no number":       {"ROLLBACK_HOURLY_LIMIT", "six", "ROLLBACK_HOURLY_LIMIT"},
	} {
		if _, err := RollbackServiceFromEnv(env(serviceWith(map[string]string{tc.key: tc.value}))); err == nil || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s: err = %v, want one about %s", name, err, tc.says)
		}
	}
}

func TestUsingARollbackService(t *testing.T) {
	c, err := FromEnv(env(map[string]string{"GITHUB_TOKEN": "t"}))
	if err != nil || c.RollbackServiceURL != "" {
		t.Fatalf("unset: %q, %v", c.RollbackServiceURL, err)
	}
	c, err = FromEnv(env(map[string]string{"GITHUB_TOKEN": "t", "ROLLBACK_SERVICE_URL": "http://rollback.example.com:8080"}))
	if err != nil || c.RollbackServiceURL != "http://rollback.example.com:8080" || c.RollbackServiceTokenFile != "/var/run/secrets/rollback-service/token" {
		t.Fatalf("set: %q %q, %v", c.RollbackServiceURL, c.RollbackServiceTokenFile, err)
	}
	c, err = FromEnv(env(map[string]string{"GITHUB_APP_ID": "1", "GITHUB_APP_PRIVATE_KEY": "k", "ROLLBACK_SERVICE_URL": "https://rollback.example.com", "ROLLBACK_SERVICE_TOKEN_FILE": "/t"}))
	if err != nil || c.RollbackServiceTokenFile != "/t" {
		t.Fatalf("with an App: %q, %v", c.RollbackServiceTokenFile, err)
	}
	for name, e := range map[string]map[string]string{
		"nothing to read git with": {"ROLLBACK_SERVICE_URL": "http://rollback.example.com"},
		"no scheme":                {"GITHUB_TOKEN": "t", "ROLLBACK_SERVICE_URL": "rollback:8080"},
		"a query":                  {"GITHUB_TOKEN": "t", "ROLLBACK_SERVICE_URL": "http://rollback.example.com?a=b"},
	} {
		if _, err := FromEnv(env(e)); err == nil || !strings.Contains(err.Error(), "ROLLBACK_SERVICE_URL") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
