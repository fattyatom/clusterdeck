package config

import (
	"maps"
	"slices"
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestDefaults(t *testing.T) {
	c, err := FromEnv(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.ActionsEnabled || c.MetricsProvider != "none" || c.ListenAddr != ":8080" || c.BackupSelector != "clusterdeck.io/role=backup" {
		t.Fatalf("defaults = %+v", c)
	}
	if len(c.HideNamespaces) != 3 {
		t.Fatalf("hidden = %v", c.HideNamespaces)
	}
}

func TestValidation(t *testing.T) {
	cases := map[string]map[string]string{
		"actions without identity":                          {"ACTIONS_ENABLED": "true"},
		"bad bool":                                          {"ACTIONS_ENABLED": "yes please"},
		"signoz without key":                                {"METRICS_PROVIDER": "signoz", "SIGNOZ_URL": "http://s"},
		"prometheus without url":                            {"METRICS_PROVIDER": "prometheus"},
		"unknown provider":                                  {"METRICS_PROVIDER": "datadog"},
		"auto rollback alone":                               {"AUTO_ROLLBACK_ENABLED": "true"},
		"apps rolled back alone, but not enabled":           without(autoEnv, "AUTO_ROLLBACK_ENABLED"),
		"apps rolled back alone in production":              with(autoEnv, "RELEASES_ENV", "production"),
		"apps rolled back alone without releases":           without(without(autoEnv, "RELEASES_ENV"), "RELEASES_NAMESPACE"),
		"apps rolled back alone without git":                without(autoEnv, "RELEASES_REPO"),
		"a stack rolled back alone, unknown to clusterdeck": without(autoEnv, "DOCO_CD_DEPLOY_CONFIG"),
		"apps rolled back alone without the service":        without(autoEnv, "ROLLBACK_SERVICE_URL"),
		"an app rolled back alone that is a path":           with(autoEnv, "AUTO_ROLLBACK_APPS", "apps/shop/testing"),
		"interval too short":                                {"AUTO_ROLLBACK_INTERVAL": "1s"},
		"oidc half set":                                     {"OIDC_ISSUER_URL": "https://id", "OIDC_CLIENT_ID": "c"},
		"oidc and header":                                   {"AUTH_HEADER": "X-User", "OIDC_ISSUER_URL": "https://id", "OIDC_CLIENT_ID": "c", "OIDC_CLIENT_SECRET": "s", "OIDC_REDIRECT_URL": "https://d/auth/callback"},
		"short session secret":                              {"SESSION_SECRET": "short"},
		"session ttl too short":                             {"SESSION_TTL": "1m"},
		"releases repo not owner/name":                      {"RELEASES_REPO": "infra", "GITHUB_TOKEN": "t"},
		"bad soak":                                          {"SOAK_SECONDS": "1h"},
		"negative watch":                                    {"WATCH_SECONDS": "-1"},
		"doco-cd file elsewhere":                            {"DOCO_CD_DEPLOY_CONFIG": "../x.yml"},
		"doco-cd file with a query":                         {"DOCO_CD_DEPLOY_CONFIG": "x.yml?ref=next"},
		"a stack to roll back that is a path":               {"DOCO_CD_ROLLBACK_STACKS": "apps/shop"},
		"stacks to roll back without a name":                {"DOCO_CD_ROLLBACK_STACKS": ","},
		"doco-cd url without scheme":                        {"DOCO_CD_URL": "doco:8080", "DOCO_CD_API_KEY": "k"},
		"doco-cd url without host":                          {"DOCO_CD_URL": "http://", "DOCO_CD_API_KEY": "k"},
		"doco-cd url with a query":                          {"DOCO_CD_URL": "http://doco?a=b", "DOCO_CD_API_KEY": "k"},
	}
	for name, e := range cases {
		if _, err := FromEnv(env(e)); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func TestFullConfig(t *testing.T) {
	c, err := FromEnv(env(map[string]string{
		"ACTIONS_ENABLED":       "true",
		"AUTH_HEADER":           "X-Forwarded-Email",
		"AUTH_ALLOWED_USERS":    " a@x.io, b@x.io ,",
		"AUTH_VIEW_ONLY_USERS":  " c@x.io, d@x.io ,",
		"METRICS_PROVIDER":      "signoz",
		"SIGNOZ_URL":            "http://signoz",
		"SIGNOZ_API_KEY":        "k",
		"HIDE_NAMESPACES":       "",
		"ACTIONS_NAMESPACES":    "shop,photos",
		"AUTO_ROLLBACK_ENABLED": "true",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if c.GitHubAPIURL != "https://api.github.com" || c.GitHubToken != "" {
		t.Fatalf("github defaults = %+v", c)
	}
	if !c.AutoRollback || c.AutoRollbackInterval.Seconds() != 30 || len(c.ActionsNamespaces) != 2 {
		t.Fatalf("auto rollback config = %+v", c)
	}
	if len(c.ViewOnlyUsers) != 2 || c.ViewOnlyUsers[1] != "d@x.io" {
		t.Fatalf("view-only users = %q", c.ViewOnlyUsers)
	}
	if !c.ActionsEnabled || len(c.AllowedUsers) != 2 || c.AllowedUsers[1] != "b@x.io" {
		t.Fatalf("config = %+v", c)
	}
}

func TestOIDCConfig(t *testing.T) {
	c, err := FromEnv(env(map[string]string{
		"ACTIONS_ENABLED":    "true",
		"OIDC_ISSUER_URL":    "https://id.example.com",
		"OIDC_CLIENT_ID":     "c",
		"OIDC_CLIENT_SECRET": "s",
		"OIDC_REDIRECT_URL":  "https://deck.example.com/auth/callback",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !c.OIDC() || c.OIDCUserClaim != "email" || len(c.OIDCScopes) != 3 || c.SessionTTL.Hours() != 168 || c.SessionMaxAge.Hours() != 720 || c.SessionSecret != "" {
		t.Fatalf("oidc config = %+v", c)
	}
	if d, _ := FromEnv(env(nil)); d.OIDC() {
		t.Fatal("OIDC is on by default")
	}
}

func TestGitHubAppNeedsIDAndKeyTogether(t *testing.T) {
	if _, err := FromEnv(env(map[string]string{"GITHUB_APP_ID": "1"})); err == nil {
		t.Fatal("an App id without a key must be rejected")
	}
	if _, err := FromEnv(env(map[string]string{"GITHUB_APP_PRIVATE_KEY": "k"})); err == nil {
		t.Fatal("a key without an App id must be rejected")
	}
	c, err := FromEnv(env(map[string]string{"GITHUB_APP_ID": "1", "GITHUB_APP_PRIVATE_KEY": "k"}))
	if err != nil || c.GitHubAppID != "1" || c.GitHubAppPrivateKey != "k" {
		t.Fatalf("config = %+v, %v", c, err)
	}
}

func TestReleasesRepo(t *testing.T) {
	releases := map[string]string{"RELEASES_ENV": "testing", "RELEASES_NAMESPACE": "deck-testing"}
	for name, tc := range map[string]struct {
		in           map[string]string
		repo, branch string
	}{
		"unset":                 {nil, "", "main"},
		"both set":              {map[string]string{"RELEASES_REPO": "acme/infra", "RELEASES_BRANCH": "trunk"}, "acme/infra", "trunk"},
		"default branch":        {map[string]string{"RELEASES_REPO": "acme/infra"}, "acme/infra", "main"},
		"old names are ignored": {map[string]string{"INFLIGHT_REPO": "acme/infra", "INFLIGHT_BRANCH": "trunk"}, "", "main"},
	} {
		t.Run(name, func(t *testing.T) {
			in := maps.Clone(releases)
			maps.Copy(in, tc.in)
			c, err := FromEnv(env(in))
			if err != nil {
				t.Fatalf("a repository without GitHub credentials must not stop the start: %v", err)
			}
			if c.ReleasesRepo != tc.repo || c.ReleasesBranch != tc.branch {
				t.Fatalf("repo %q, branch %q, want %q, %q", c.ReleasesRepo, c.ReleasesBranch, tc.repo, tc.branch)
			}
			if len(c.Warnings) != 0 {
				t.Fatalf("warnings = %q, want none", c.Warnings)
			}
		})
	}
}

func TestARepositoryNothingReadsIsWarnedAbout(t *testing.T) {
	c, err := FromEnv(env(map[string]string{"RELEASES_REPO": "acme/infra"}))
	if err != nil || len(c.Warnings) != 1 || !strings.Contains(c.Warnings[0], "RELEASES_ENV") {
		t.Fatalf("warnings = %q, %v; want one naming RELEASES_ENV", c.Warnings, err)
	}
}

func TestPromoterWindows(t *testing.T) {
	c, err := FromEnv(env(map[string]string{"SOAK_SECONDS": "1800"}))
	if err != nil || c.SoakSeconds != 1800 || c.WatchSeconds != 3600 {
		t.Fatalf("config = %+v, %v", c, err)
	}
}

func TestHealthPolicyPath(t *testing.T) {
	for in, want := range map[string]string{"": "", "policy.json": "policy.json", " health/policy.json ": "health/policy.json"} {
		if c, err := FromEnv(env(map[string]string{"HEALTH_POLICY_PATH": in})); err != nil || c.HealthPolicyPath != want {
			t.Errorf("HEALTH_POLICY_PATH=%q: config = %+v, %v, want path %q", in, c, err, want)
		}
	}
	for _, bad := range []string{"/health/policy.json", "../policy.json", "a/../b.json", "a//b.json", "a/", ".", "p.json?ref=x", "p.json#x", "a%2Fb.json"} {
		if _, err := FromEnv(env(map[string]string{"HEALTH_POLICY_PATH": bad})); err == nil {
			t.Errorf("HEALTH_POLICY_PATH=%q must be rejected", bad)
		}
	}
}

func TestSessionLimits(t *testing.T) {
	c, err := FromEnv(env(map[string]string{"SESSION_TTL": "48h", "SESSION_MAX_AGE": "96h"}))
	if err != nil || c.SessionTTL.Hours() != 48 || c.SessionMaxAge.Hours() != 96 {
		t.Fatalf("config = %+v, %v", c, err)
	}
	for name, vars := range map[string]map[string]string{
		"max age below idle":  {"SESSION_TTL": "48h", "SESSION_MAX_AGE": "24h"},
		"max age not a time":  {"SESSION_MAX_AGE": "soon"},
		"idle below 5 minute": {"SESSION_TTL": "1m"},
	} {
		if _, err := FromEnv(env(vars)); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestSigNozCustomHeaders(t *testing.T) {
	c, err := FromEnv(env(map[string]string{
		"METRICS_PROVIDER": "signoz", "SIGNOZ_URL": "http://s", "SIGNOZ_API_KEY": "k",
		"SIGNOZ_CUSTOM_HEADERS": " CF-Access-Client-Id : id.access ,CF-Access-Client-Secret:se:cret",
	}))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"CF-Access-Client-Id": "id.access", "CF-Access-Client-Secret": "se:cret"}
	if len(c.SigNozHeaders) != len(want) {
		t.Fatalf("SigNozHeaders = %v, want %v", c.SigNozHeaders, want)
	}
	for k, v := range want {
		if c.SigNozHeaders[k] != v {
			t.Fatalf("SigNozHeaders[%q] = %q, want %q", k, c.SigNozHeaders[k], v)
		}
	}
}

func TestSigNozCustomHeadersUnsetSendsNone(t *testing.T) {
	c, err := FromEnv(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.SigNozHeaders) != 0 {
		t.Fatalf("SigNozHeaders = %v, want none", c.SigNozHeaders)
	}
}

func TestSigNozCustomHeadersRejectsMalformedEntries(t *testing.T) {
	for _, v := range []string{"no-colon", ":value", "A:1,,B:2", "Bad Name:x"} {
		if _, err := FromEnv(env(map[string]string{"SIGNOZ_CUSTOM_HEADERS": v})); err == nil {
			t.Errorf("SIGNOZ_CUSTOM_HEADERS=%q: want an error", v)
		}
	}
}

func TestSigNozCustomHeadersErrorNeverEchoesAValue(t *testing.T) {
	_, err := FromEnv(env(map[string]string{"SIGNOZ_CUSTOM_HEADERS": "A:1,CF-Access-Client-Secret topsecret"}))
	if err == nil || strings.Contains(err.Error(), "topsecret") {
		t.Fatalf("err = %v, want an error that does not contain the value", err)
	}
}

func TestReleases(t *testing.T) {
	c, err := FromEnv(env(map[string]string{"RELEASES_ENV": "testing", "RELEASES_NAMESPACE": "deck-testing", "RELEASES_PEER_NAMESPACE": "deck"}))
	if err != nil || c.ReleasesEnv != "testing" || c.ReleasesNamespace != "deck-testing" || c.ReleasesPeerNamespace != "deck" {
		t.Fatalf("config = %+v, %v", c, err)
	}
	if c, err := FromEnv(env(nil)); err != nil || c.ReleasesEnv != "" {
		t.Fatalf("releases must be off by default: %+v, %v", c, err)
	}
	for name, vars := range map[string]map[string]string{
		"unknown environment":   {"RELEASES_ENV": "staging", "RELEASES_NAMESPACE": "d"},
		"no namespace":          {"RELEASES_ENV": "testing"},
		"namespace alone":       {"RELEASES_NAMESPACE": "d"},
		"peer alone":            {"RELEASES_PEER_NAMESPACE": "d"},
		"peer is its own store": {"RELEASES_ENV": "testing", "RELEASES_NAMESPACE": "d", "RELEASES_PEER_NAMESPACE": "d"},
	} {
		if _, err := FromEnv(env(vars)); err == nil || !strings.Contains(err.Error(), "RELEASES_") {
			t.Errorf("%s: err = %v, want one naming RELEASES_*", name, err)
		}
	}
}

func TestPublicURLComesFromTheLoginCallback(t *testing.T) {
	for in, want := range map[string]string{
		"":                                       "",
		"https://deck.example.com/auth/callback": "https://deck.example.com",
		"https://deck.example.com:8443/x/y?z=1":  "https://deck.example.com:8443",
		"not a url":                              "",
		"/auth/callback":                         "",
	} {
		if got := (&Config{OIDCRedirectURL: in}).PublicURL(); got != want {
			t.Errorf("PublicURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDocoCD(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  map[string]string
		want bool
	}{
		{"neither", nil, false},
		{"url only", map[string]string{"DOCO_CD_URL": "http://doco:8080"}, false},
		{"key only", map[string]string{"DOCO_CD_API_KEY": "k"}, false},
		{"both", map[string]string{"DOCO_CD_URL": " http://doco:8080/ ", "DOCO_CD_API_KEY": " k "}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := FromEnv(env(tc.env))
			if err != nil {
				t.Fatal(err)
			}
			if c.DocoCD() != tc.want {
				t.Fatalf("DocoCD() = %v, want %v", c.DocoCD(), tc.want)
			}
			if tc.want && (c.DocoCDURL != "http://doco:8080/" || c.DocoCDAPIKey != "k") {
				t.Fatalf("url %q key %q", c.DocoCDURL, c.DocoCDAPIKey)
			}
		})
	}
}

func TestOnlyTheListedStacksCanBeRolledBack(t *testing.T) {
	for value, want := range map[string][]string{"": nil, " production-shop, production-blog,": {"production-shop", "production-blog"}} {
		c, err := FromEnv(env(map[string]string{"DOCO_CD_ROLLBACK_STACKS": value}))
		if err != nil || !slices.Equal(c.DocoCDRollbackStacks, want) {
			t.Errorf("%q: %+v, %v, want %v", value, c, err, want)
		}
	}
}

func TestBadDocoCDURLIsNotQuoted(t *testing.T) {
	_, err := FromEnv(env(map[string]string{"DOCO_CD_URL": "ftp://user:hunter2@doco", "DOCO_CD_API_KEY": "k"}))
	if err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("err = %v, want one without the URL", err)
	}
}

var autoEnv = map[string]string{
	"ACTIONS_ENABLED": "true", "AUTH_HEADER": "X-User", "AUTO_ROLLBACK_ENABLED": "true", "AUTO_ROLLBACK_APPS": "shop-testing, docker/testing-wiki,",
	"RELEASES_ENV": "testing", "RELEASES_NAMESPACE": "deck", "RELEASES_REPO": "acme/infra", "DOCO_CD_DEPLOY_CONFIG": ".doco-cd.testing.yml",
	"ROLLBACK_SERVICE_URL": "http://rollback:8080", "GITHUB_TOKEN": "t",
}

func with(e map[string]string, key, value string) map[string]string {
	e = maps.Clone(e)
	e[key] = value
	return e
}

func without(e map[string]string, key string) map[string]string { return with(e, key, "") }

func TestAppsThatAreRolledBackAlone(t *testing.T) {
	c, err := FromEnv(env(autoEnv))
	if err != nil || !slices.Equal(c.AutoRollbackApps, []string{"shop-testing", "docker/testing-wiki"}) {
		t.Fatalf("%v, %v", c, err)
	}
	if c, err := FromEnv(env(without(without(autoEnv, "AUTO_ROLLBACK_APPS"), "RELEASES_REPO"))); err != nil || len(c.AutoRollbackApps) != 0 {
		t.Fatalf("no list: %v, %v", c, err)
	}
}
