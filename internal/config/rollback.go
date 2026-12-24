package config

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// RollbackService configures clusterdeck-rollback. What limits it has no
// default, so it does not start with less protection than it was meant to have.
type RollbackService struct {
	ListenAddr          string
	Kubeconfig          string
	GitHubToken         string
	GitHubAPIURL        string
	GitHubAppID         string
	GitHubAppPrivateKey string
	Repo                string
	Branch              string
	Namespaces          []string
	DocoCDDeployConfig  string
	// RollbackStacks are the only stacks of that file that may be rolled back; none means all.
	RollbackStacks []string
	// AutoApps may be rolled back without a person, named as in Config.
	AutoApps []string
	// Caller is the account of the clusterdeck that may ask.
	Caller        string
	Audience      string
	ArgoNamespace string
	AppInterval   time.Duration
	HourlyLimit   int
}

var (
	repoName       = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	serviceAccount = regexp.MustCompile(`^system:serviceaccount:[a-z0-9-]+:[a-z0-9.-]+$`)
)

func RollbackServiceFromOS() (*RollbackService, error) { return RollbackServiceFromEnv(os.Getenv) }

func RollbackServiceFromEnv(getenv func(string) string) (*RollbackService, error) {
	get := func(key, def string) string {
		if v := strings.TrimSpace(getenv(key)); v != "" {
			return v
		}
		return def
	}
	c := &RollbackService{
		ListenAddr:          get("LISTEN_ADDR", ":8080"),
		Kubeconfig:          get("KUBECONFIG", ""),
		GitHubToken:         get("GITHUB_TOKEN", ""),
		GitHubAPIURL:        get("GITHUB_API_URL", "https://api.github.com"),
		GitHubAppID:         get("GITHUB_APP_ID", ""),
		GitHubAppPrivateKey: get("GITHUB_APP_PRIVATE_KEY", ""),
		Repo:                get("ROLLBACK_REPO", ""),
		Branch:              get("ROLLBACK_BRANCH", "main"),
		Namespaces:          list(get("ROLLBACK_NAMESPACES", "")),
		DocoCDDeployConfig:  get("DOCO_CD_DEPLOY_CONFIG", ""),
		Caller:              get("ROLLBACK_CALLER", ""),
		Audience:            get("ROLLBACK_AUDIENCE", "clusterdeck-rollback"),
		ArgoNamespace:       get("ARGOCD_NAMESPACE", "argocd"),
	}
	var err error
	if c.AutoApps, err = autoApps("ROLLBACK_AUTO_APPS", get("ROLLBACK_AUTO_APPS", ""), c.DocoCDDeployConfig); err != nil {
		return nil, err
	}
	if c.RollbackStacks, err = rollbackStacks(get("DOCO_CD_ROLLBACK_STACKS", "")); err != nil {
		return nil, err
	}
	if c.AppInterval, err = time.ParseDuration(get("ROLLBACK_APP_INTERVAL", "10m")); err != nil || c.AppInterval < 0 {
		return nil, fmt.Errorf("ROLLBACK_APP_INTERVAL must be a duration like 10m, or 0s for none")
	}
	if c.HourlyLimit, err = strconv.Atoi(get("ROLLBACK_HOURLY_LIMIT", "6")); err != nil || c.HourlyLimit < 1 {
		return nil, fmt.Errorf("ROLLBACK_HOURLY_LIMIT must be a whole number of at least 1")
	}
	switch {
	case !repoName.MatchString(c.Repo):
		return nil, fmt.Errorf("ROLLBACK_REPO must be owner/name, got %q", c.Repo)
	case c.Branch == "HEAD":
		return nil, fmt.Errorf("ROLLBACK_BRANCH must name a branch, not HEAD")
	case !filePath(c.DocoCDDeployConfig):
		return nil, fmt.Errorf("DOCO_CD_DEPLOY_CONFIG must be a file path inside ROLLBACK_REPO, like .doco-cd.testing.yml, got %q", c.DocoCDDeployConfig)
	case len(c.Namespaces) == 0:
		return nil, fmt.Errorf("ROLLBACK_NAMESPACES must list the namespaces of the applications that may be rolled back")
	case !serviceAccount.MatchString(c.Caller):
		return nil, fmt.Errorf("ROLLBACK_CALLER must be clusterdeck's account, system:serviceaccount:<namespace>:<name>, got %q", c.Caller)
	case (c.GitHubAppID == "") != (c.GitHubAppPrivateKey == ""):
		return nil, fmt.Errorf("GitHub App auth needs both GITHUB_APP_ID and GITHUB_APP_PRIVATE_KEY")
	case c.GitHubAppID == "" && c.GitHubToken == "":
		return nil, fmt.Errorf("the rollback service writes to GitHub: set GITHUB_APP_ID and GITHUB_APP_PRIVATE_KEY, or GITHUB_TOKEN")
	}
	return c, nil
}
