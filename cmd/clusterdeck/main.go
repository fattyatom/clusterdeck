package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/fattyatom/clusterdeck/internal/auth"
	"github.com/fattyatom/clusterdeck/internal/config"
	"github.com/fattyatom/clusterdeck/internal/doco"
	"github.com/fattyatom/clusterdeck/internal/gitops"
	"github.com/fattyatom/clusterdeck/internal/kube"
	"github.com/fattyatom/clusterdeck/internal/metrics"
	"github.com/fattyatom/clusterdeck/internal/release"
	"github.com/fattyatom/clusterdeck/internal/rollback"
	"github.com/fattyatom/clusterdeck/internal/server"
	"github.com/fattyatom/clusterdeck/internal/stack"
	"github.com/fattyatom/clusterdeck/internal/verify"
	"github.com/fattyatom/clusterdeck/web"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(logger); err != nil {
		logger.Error("fatal", "error", err.Error())
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.FromOS()
	if err != nil {
		return err
	}
	for _, w := range cfg.Warnings {
		logger.Warn(w)
	}
	restCfg, err := restConfig(cfg.Kubeconfig)
	if err != nil {
		return err
	}
	core, err := kubernetes.NewForConfig(restCfg)
	if err != nil {
		return err
	}
	dyn, err := dynamic.NewForConfig(restCfg)
	if err != nil {
		return err
	}
	cluster, err := kube.New(core, dyn, kube.Options{
		HideNamespaces:          cfg.HideNamespaces,
		BackupSelector:          cfg.BackupSelector,
		RestoreCheckSelector:    cfg.RestoreCheckSelector,
		RestoreTemplateSelector: cfg.RestoreTemplateSelector,
	})
	if err != nil {
		return err
	}

	cluster.ActionNamespaces = cfg.ActionsNamespaces
	github, err := gitops.New(cfg.GitHubAPIURL, cfg.GitHubToken, cfg.GitHubAppID, cfg.GitHubAppPrivateKey)
	if err != nil {
		return err
	}
	// Without a rollback service, clusterdeck writes rollbacks itself.
	var rollbacks interface {
		release.Git
		stack.Writer
	}
	switch {
	case cfg.RollbackServiceURL != "":
		service := &rollback.Client{URL: cfg.RollbackServiceURL, TokenFile: cfg.RollbackServiceTokenFile, Logger: logger}
		cluster.Git, rollbacks = service, service
	case github != nil:
		cluster.Git, rollbacks = github, github
	}
	if github != nil {
		logger.Info("GitHub access", "app_id", cfg.GitHubAppID, "rollback_service", cfg.RollbackServiceURL)
	}

	var provider metrics.Provider = metrics.None{}
	var health metrics.Health
	switch cfg.MetricsProvider {
	case "signoz":
		signoz := &metrics.SigNoz{URL: cfg.SigNozURL, APIKey: cfg.SigNozAPIKey, Filter: cfg.SigNozFilter, Headers: cfg.SigNozHeaders}
		provider, health = signoz, signoz
	case "prometheus":
		provider = &metrics.Prometheus{URL: cfg.PrometheusURL}
	}

	opts := server.Options{
		ClusterName:      cfg.ClusterName,
		AuthHeader:       cfg.AuthHeader,
		AllowedUsers:     cfg.AllowedUsers,
		ViewOnlyUsers:    cfg.ViewOnlyUsers,
		ActionsEnabled:   cfg.ActionsEnabled,
		ActionNamespaces: cfg.ActionsNamespaces,
		AutoRollbackApps: cfg.AutoRollbackApps,
		Static:           web.FS(),
		Logger:           logger,
	}
	var watcher *stack.Watcher
	switch {
	case cfg.DocoCD():
		docker := &doco.Client{URL: cfg.DocoCDURL, Key: cfg.DocoCDAPIKey}
		opts.Docker = docker
		if cfg.DocoCDDeployConfig != "" && cfg.ReleasesRepo != "" && github != nil {
			manual := &stack.Rollbacks{
				From:   gitops.Stacks{RepoURL: "https://github.com/" + cfg.ReleasesRepo, Branch: cfg.ReleasesBranch, Config: cfg.DocoCDDeployConfig},
				Only:   cfg.DocoCDRollbackStacks,
				Reader: github, Writer: rollbacks, Docker: docker,
			}
			opts.Stacks = manual
			watcher = &stack.Watcher{Rollbacks: manual, Logger: logger}
			for _, app := range cfg.AutoRollbackApps {
				if name, ok := strings.CutPrefix(app, gitops.StackApp("")); ok {
					watcher.Stacks = append(watcher.Stacks, name)
				}
			}
			opts.AutoStacks = watcher.Notes
		}
	case cfg.DocoCDURL != "" || cfg.DocoCDAPIKey != "":
		logger.Warn("Docker view off: it needs both DOCO_CD_URL and DOCO_CD_API_KEY")
	}
	if cfg.DocoCDDeployConfig != "" && opts.Stacks == nil {
		logger.Warn("rollback of Docker apps off: DOCO_CD_DEPLOY_CONFIG also needs doco-cd, RELEASES_REPO and a GITHUB_TOKEN or GitHub App")
	}
	if cfg.ReleasesRepo != "" && github == nil {
		logger.Warn("pull requests, merges and rollbacks of releases off: RELEASES_REPO is set but there is no GITHUB_TOKEN or GitHub App", "repo", cfg.ReleasesRepo)
	}
	var promotions *release.Promotions
	if cfg.ReleasesRepo != "" && github != nil {
		owner, name, _ := strings.Cut(cfg.ReleasesRepo, "/")
		promotions = &release.Promotions{
			GitHub: github, Owner: owner, Repo: name, Branch: cfg.ReleasesBranch,
			Soak: time.Duration(cfg.SoakSeconds) * time.Second, Watch: time.Duration(cfg.WatchSeconds) * time.Second,
		}
	}
	var recorder *release.Recorder
	var stackChecks *release.StackChecks
	if cfg.ReleasesEnv != "" {
		recorder = &release.Recorder{
			Argo: cluster, Promotions: promotions, Store: release.ConfigMaps{Core: core},
			Env: cfg.ReleasesEnv, Namespace: cfg.ReleasesNamespace, PeerNamespace: cfg.ReleasesPeerNamespace, Logger: logger,
		}
		if promotions != nil {
			repo := &verify.Repo{GitHub: github, Owner: promotions.Owner, Name: promotions.Repo, Branch: cfg.ReleasesBranch, PolicyPath: cfg.HealthPolicyPath}
			checker := &verify.Checker{Health: health, Commits: repo}
			if cfg.HealthPolicyPath != "" {
				checker.Policies = &verify.CachedPolicy{Source: repo}
			}
			recorder.Checker = checker
			if cfg.HealthPolicyPath != "" && opts.Stacks != nil {
				stackChecks = &release.StackChecks{
					Env:    cfg.ReleasesEnv,
					From:   gitops.Stacks{RepoURL: "https://github.com/" + cfg.ReleasesRepo, Branch: cfg.ReleasesBranch, Config: cfg.DocoCDDeployConfig},
					Docker: &doco.Client{URL: cfg.DocoCDURL, Key: cfg.DocoCDAPIKey}, Folders: github, Checker: checker,
					Store: release.StackConfigMap{Core: core}, Namespace: cfg.ReleasesNamespace, PeerNamespace: cfg.ReleasesPeerNamespace, Logger: logger,
				}
				opts.StackChecks = stackChecks.Shown
			}
			recorder.Workloads, recorder.Statuses, recorder.PublicURL = cluster, github, cfg.PublicURL()
			recorder.Cluster, recorder.Git, recorder.Auto = cluster, rollbacks, cfg.AutoRollbackApps
		}
		opts.Releases = recorder
	}
	if cfg.OIDC() {
		login, err := auth.New(auth.Config{
			IssuerURL:     cfg.OIDCIssuerURL,
			ClientID:      cfg.OIDCClientID,
			ClientSecret:  cfg.OIDCClientSecret,
			RedirectURL:   cfg.OIDCRedirectURL,
			UserClaim:     cfg.OIDCUserClaim,
			Scopes:        cfg.OIDCScopes,
			SessionSecret: []byte(cfg.SessionSecret),
			SessionTTL:    cfg.SessionTTL,
			SessionMaxAge: cfg.SessionMaxAge,
			Logger:        logger,
		})
		if err != nil {
			return err
		}
		opts.Login = login
	}
	handler := server.New(cluster, provider, opts)
	srv := newServer(cfg.ListenAddr, handler, logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(shutdown)
	}()
	if recorder != nil {
		go recorder.Run(ctx, release.DefaultInterval)
	}
	if stackChecks != nil {
		go stackChecks.Run(ctx, release.StackCheckInterval)
	}
	if watcher != nil && len(watcher.Stacks) > 0 {
		go watcher.Watch(ctx, cfg.AutoRollbackInterval)
	}
	logger.Info("listening", "addr", cfg.ListenAddr, "metrics", provider.Name(), "actions", cfg.ActionsEnabled, "oidc", cfg.OIDC())
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func restConfig(kubeconfig string) (*rest.Config, error) {
	if kubeconfig != "" {
		return clientcmd.BuildConfigFromFlags("", kubeconfig)
	}
	return rest.InClusterConfig()
}

func newServer(addr string, handler http.Handler, logger *slog.Logger) *http.Server {
	// Without ErrorLog a crash in a handler is plain text, which no alert on error lines finds.
	return &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 10 * time.Second, ErrorLog: slog.NewLogLogger(logger.Handler(), slog.LevelError)}
}
