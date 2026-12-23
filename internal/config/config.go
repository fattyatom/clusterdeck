package config

import (
	"fmt"
	"net/url"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	ListenAddr        string
	ClusterName       string
	Kubeconfig        string
	AuthHeader        string
	AllowedUsers      []string
	ViewOnlyUsers     []string
	ActionsEnabled    bool
	ActionsNamespaces []string
	AutoRollback      bool
	// AutoRollbackApps are rolled back in git without a person: Argo CD
	// applications by name, stacks of doco-cd as docker/<stack>.
	AutoRollbackApps         []string
	AutoRollbackInterval     time.Duration
	HideNamespaces           []string
	BackupSelector           string
	RestoreCheckSelector     string
	RestoreTemplateSelector  string
	MetricsProvider          string
	SigNozURL                string
	SigNozAPIKey             string
	SigNozFilter             string
	SigNozHeaders            map[string]string
	PrometheusURL            string
	GitHubToken              string
	GitHubAPIURL             string
	GitHubAppID              string
	GitHubAppPrivateKey      string
	RollbackServiceURL       string
	RollbackServiceTokenFile string
	DocoCDURL                string
	DocoCDAPIKey             string
	DocoCDDeployConfig       string
	DocoCDRollbackStacks     []string // the only ones of that file that may be rolled back; none means all
	ReleasesRepo             string
	ReleasesBranch           string
	HealthPolicyPath         string
	SoakSeconds              int64
	WatchSeconds             int64
	ReleasesEnv              string
	ReleasesNamespace        string
	ReleasesPeerNamespace    string
	OIDCIssuerURL            string
	OIDCClientID             string
	OIDCClientSecret         string
	OIDCRedirectURL          string
	OIDCUserClaim            string
	OIDCScopes               []string
	SessionSecret            string
	SessionTTL               time.Duration
	SessionMaxAge            time.Duration
	// Warnings are settings that work but need attention, to log at the start.
	Warnings []string
}

func (c *Config) OIDC() bool { return c.OIDCIssuerURL != "" }

// DocoCD says whether clusterdeck can read a doco-cd.
func (c *Config) DocoCD() bool { return c.DocoCDURL != "" && c.DocoCDAPIKey != "" }

func FromEnv(getenv func(string) string) (*Config, error) {
	get := func(key, def string) string {
		if v := strings.TrimSpace(getenv(key)); v != "" {
			return v
		}
		return def
	}
	c := &Config{
		ListenAddr:               get("LISTEN_ADDR", ":8080"),
		ClusterName:              get("CLUSTER_NAME", "cluster"),
		Kubeconfig:               get("KUBECONFIG", ""),
		AuthHeader:               get("AUTH_HEADER", ""),
		AllowedUsers:             list(get("AUTH_ALLOWED_USERS", "")),
		ViewOnlyUsers:            list(get("AUTH_VIEW_ONLY_USERS", "")),
		ActionsNamespaces:        list(get("ACTIONS_NAMESPACES", "")),
		HideNamespaces:           list(get("HIDE_NAMESPACES", "kube-system,kube-public,kube-node-lease")),
		BackupSelector:           get("BACKUP_SELECTOR", "clusterdeck.io/role=backup"),
		RestoreCheckSelector:     get("RESTORE_CHECK_SELECTOR", "clusterdeck.io/role=restore-check"),
		RestoreTemplateSelector:  get("RESTORE_TEMPLATE_SELECTOR", "clusterdeck.io/role=restore-template"),
		MetricsProvider:          get("METRICS_PROVIDER", "none"),
		SigNozURL:                get("SIGNOZ_URL", ""),
		SigNozAPIKey:             get("SIGNOZ_API_KEY", ""),
		SigNozFilter:             get("SIGNOZ_FILTER", ""),
		PrometheusURL:            get("PROMETHEUS_URL", ""),
		GitHubToken:              get("GITHUB_TOKEN", ""),
		GitHubAPIURL:             get("GITHUB_API_URL", "https://api.github.com"),
		GitHubAppID:              get("GITHUB_APP_ID", ""),
		GitHubAppPrivateKey:      get("GITHUB_APP_PRIVATE_KEY", ""),
		RollbackServiceURL:       get("ROLLBACK_SERVICE_URL", ""),
		RollbackServiceTokenFile: get("ROLLBACK_SERVICE_TOKEN_FILE", "/var/run/secrets/rollback-service/token"),
		DocoCDURL:                get("DOCO_CD_URL", ""),
		DocoCDAPIKey:             get("DOCO_CD_API_KEY", ""),
		DocoCDDeployConfig:       get("DOCO_CD_DEPLOY_CONFIG", ""),
		ReleasesRepo:             get("RELEASES_REPO", ""),
		ReleasesBranch:           get("RELEASES_BRANCH", "main"),
		HealthPolicyPath:         get("HEALTH_POLICY_PATH", ""),
		ReleasesEnv:              get("RELEASES_ENV", ""),
		ReleasesNamespace:        get("RELEASES_NAMESPACE", ""),
		ReleasesPeerNamespace:    get("RELEASES_PEER_NAMESPACE", ""),
		OIDCIssuerURL:            get("OIDC_ISSUER_URL", ""),
		OIDCClientID:             get("OIDC_CLIENT_ID", ""),
		OIDCClientSecret:         get("OIDC_CLIENT_SECRET", ""),
		OIDCRedirectURL:          get("OIDC_REDIRECT_URL", ""),
		OIDCUserClaim:            get("OIDC_USER_CLAIM", "email"),
		OIDCScopes:               list(get("OIDC_SCOPES", "openid,email,profile")),
		SessionSecret:            get("SESSION_SECRET", ""),
	}
	var err error
	if c.ActionsEnabled, err = strconv.ParseBool(get("ACTIONS_ENABLED", "false")); err != nil {
		return nil, fmt.Errorf("ACTIONS_ENABLED: %w", err)
	}
	if c.AutoRollback, err = strconv.ParseBool(get("AUTO_ROLLBACK_ENABLED", "false")); err != nil {
		return nil, fmt.Errorf("AUTO_ROLLBACK_ENABLED: %w", err)
	}
	if c.AutoRollbackInterval, err = time.ParseDuration(get("AUTO_ROLLBACK_INTERVAL", "30s")); err != nil || c.AutoRollbackInterval < 10*time.Second {
		return nil, fmt.Errorf("AUTO_ROLLBACK_INTERVAL must be a duration of at least 10s")
	}
	if c.AutoRollback && !c.ActionsEnabled {
		return nil, fmt.Errorf("AUTO_ROLLBACK_ENABLED=true needs ACTIONS_ENABLED=true")
	}
	if c.SessionTTL, err = time.ParseDuration(get("SESSION_TTL", "168h")); err != nil || c.SessionTTL < 5*time.Minute {
		return nil, fmt.Errorf("SESSION_TTL must be a duration of at least 5m")
	}
	if c.SessionMaxAge, err = time.ParseDuration(get("SESSION_MAX_AGE", "720h")); err != nil || c.SessionMaxAge < c.SessionTTL {
		return nil, fmt.Errorf("SESSION_MAX_AGE must be a duration of at least SESSION_TTL")
	}
	for key, dst := range map[string]*int64{"SOAK_SECONDS": &c.SoakSeconds, "WATCH_SECONDS": &c.WatchSeconds} {
		if *dst, err = strconv.ParseInt(get(key, "3600"), 10, 64); err != nil || *dst < 0 {
			return nil, fmt.Errorf("%s must be a whole number of seconds", key)
		}
	}
	if c.DocoCDURL != "" {
		if !serverAddress(c.DocoCDURL) {
			return nil, fmt.Errorf("DOCO_CD_URL must be the http(s) address of doco-cd, without a query")
		}
	}
	if c.ReleasesRepo != "" {
		owner, name, ok := strings.Cut(c.ReleasesRepo, "/")
		if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
			return nil, fmt.Errorf("RELEASES_REPO must be owner/name, got %q", c.ReleasesRepo)
		}
	}
	if p := c.DocoCDDeployConfig; !filePath(p) {
		return nil, fmt.Errorf("DOCO_CD_DEPLOY_CONFIG must be a file path inside RELEASES_REPO, like .doco-cd.testing.yml, got %q", p)
	}
	if c.DocoCDRollbackStacks, err = rollbackStacks(get("DOCO_CD_ROLLBACK_STACKS", "")); err != nil {
		return nil, err
	}
	if p := c.HealthPolicyPath; !filePath(p) {
		return nil, fmt.Errorf("HEALTH_POLICY_PATH must be a file path inside RELEASES_REPO, like health/policy.json, got %q", p)
	}
	if c.ReleasesRepo != "" && c.ReleasesEnv == "" {
		c.Warnings = append(c.Warnings, "RELEASES_REPO does nothing without RELEASES_ENV: releases are not recorded")
	}
	switch c.ReleasesEnv {
	case "":
		if c.ReleasesNamespace != "" || c.ReleasesPeerNamespace != "" {
			return nil, fmt.Errorf("RELEASES_NAMESPACE and RELEASES_PEER_NAMESPACE need RELEASES_ENV")
		}
	case "testing", "production":
		if c.ReleasesNamespace == "" || c.ReleasesNamespace == c.ReleasesPeerNamespace {
			return nil, fmt.Errorf("RELEASES_ENV needs RELEASES_NAMESPACE, different from RELEASES_PEER_NAMESPACE")
		}
	default:
		return nil, fmt.Errorf("RELEASES_ENV must be testing or production, got %q", c.ReleasesEnv)
	}
	if c.AutoRollbackApps, err = autoApps("AUTO_ROLLBACK_APPS", get("AUTO_ROLLBACK_APPS", ""), c.DocoCDDeployConfig); err != nil {
		return nil, err
	}
	if len(c.AutoRollbackApps) > 0 && (!c.AutoRollback || c.ReleasesEnv != "testing" || c.ReleasesRepo == "" || c.RollbackServiceURL == "") {
		return nil, fmt.Errorf("AUTO_ROLLBACK_APPS needs AUTO_ROLLBACK_ENABLED=true, ROLLBACK_SERVICE_URL, which limits how many, RELEASES_REPO and RELEASES_ENV=testing: production is never rolled back without a person")
	}
	if (c.GitHubAppID == "") != (c.GitHubAppPrivateKey == "") {
		return nil, fmt.Errorf("GitHub App auth needs both GITHUB_APP_ID and GITHUB_APP_PRIVATE_KEY")
	}
	if c.RollbackServiceURL != "" {
		if !serverAddress(c.RollbackServiceURL) {
			return nil, fmt.Errorf("ROLLBACK_SERVICE_URL must be the http(s) address of the rollback service, without a query")
		}
		if c.GitHubAppID == "" && c.GitHubToken == "" {
			return nil, fmt.Errorf("ROLLBACK_SERVICE_URL needs a GitHub App or GITHUB_TOKEN too, with read access: clusterdeck still reads the repository itself")
		}
	}
	oidcSet := c.OIDCIssuerURL != "" || c.OIDCClientID != "" || c.OIDCClientSecret != "" || c.OIDCRedirectURL != ""
	if oidcSet && (c.OIDCIssuerURL == "" || c.OIDCClientID == "" || c.OIDCClientSecret == "" || c.OIDCRedirectURL == "") {
		return nil, fmt.Errorf("OIDC login needs all of OIDC_ISSUER_URL, OIDC_CLIENT_ID, OIDC_CLIENT_SECRET and OIDC_REDIRECT_URL")
	}
	if oidcSet && c.AuthHeader != "" {
		return nil, fmt.Errorf("set AUTH_HEADER or OIDC_ISSUER_URL, not both: they are two ways to identify the user")
	}
	if c.SessionSecret != "" && len(c.SessionSecret) < 32 {
		return nil, fmt.Errorf("SESSION_SECRET must be at least 32 characters")
	}
	if c.ActionsEnabled && c.AuthHeader == "" && !oidcSet {
		return nil, fmt.Errorf("ACTIONS_ENABLED=true needs AUTH_HEADER or OIDC login: actions are only allowed for an identified user")
	}
	headers, err := parseHeaders(get("SIGNOZ_CUSTOM_HEADERS", ""))
	if err != nil {
		return nil, fmt.Errorf("SIGNOZ_CUSTOM_HEADERS: %w", err)
	}
	c.SigNozHeaders = headers
	switch c.MetricsProvider {
	case "none":
	case "signoz":
		if c.SigNozURL == "" || c.SigNozAPIKey == "" {
			return nil, fmt.Errorf("METRICS_PROVIDER=signoz needs SIGNOZ_URL and SIGNOZ_API_KEY")
		}
	case "prometheus":
		if c.PrometheusURL == "" {
			return nil, fmt.Errorf("METRICS_PROVIDER=prometheus needs PROMETHEUS_URL")
		}
	default:
		return nil, fmt.Errorf("METRICS_PROVIDER must be none, signoz or prometheus, got %q", c.MetricsProvider)
	}
	return c, nil
}

var autoApp = regexp.MustCompile(`^(docker/)?[a-z0-9][a-z0-9._-]*$`)

// autoApps reads the apps that are rolled back without a person.
func autoApps(key, value, deployConfig string) ([]string, error) {
	apps := list(value)
	for _, a := range apps {
		if !autoApp.MatchString(a) {
			return nil, fmt.Errorf("%s must list Argo CD applications by name and stacks of doco-cd as docker/<stack>, got %q", key, a)
		}
		if strings.HasPrefix(a, "docker/") && deployConfig == "" {
			return nil, fmt.Errorf("%s names %s, which needs DOCO_CD_DEPLOY_CONFIG", key, a)
		}
	}
	return apps, nil
}

var stackName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// rollbackStacks reads the only stacks that may be rolled back. No value means
// all of them, so a value without a name is a mistake.
func rollbackStacks(value string) ([]string, error) {
	stacks := list(value)
	if value != "" && len(stacks) == 0 || slices.ContainsFunc(stacks, func(s string) bool { return !stackName.MatchString(s) }) {
		return nil, fmt.Errorf("DOCO_CD_ROLLBACK_STACKS must list stacks of doco-cd by name, like shop,photos, got %q", value)
	}
	return stacks, nil
}

// filePath accepts the path of a file in a repository, or none.
func filePath(p string) bool {
	return p == "" || p != "." && p != ".." && path.Clean(p) == p && !strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "../") && !strings.ContainsAny(p, "?#%")
}

func serverAddress(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.RawQuery == "" && u.Fragment == ""
}

func FromOS() (*Config, error) { return FromEnv(os.Getenv) }

func list(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

var headerName = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")

func parseHeaders(v string) (map[string]string, error) {
	if strings.TrimSpace(v) == "" {
		return nil, nil
	}
	out := map[string]string{}
	for i, pair := range strings.Split(v, ",") {
		name, value, ok := strings.Cut(pair, ":")
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		if !ok || !headerName.MatchString(name) {
			return nil, fmt.Errorf("entry %d is not Name:Value (want Name:Value,Name:Value)", i+1)
		}
		out[name] = value
	}
	return out, nil
}

// PublicURL is where users reach clusterdeck, or "" when that is not known.
func (c *Config) PublicURL() string {
	u, err := url.Parse(c.OIDCRedirectURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}
