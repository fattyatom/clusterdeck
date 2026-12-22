package main

import (
	"context"
	"errors"
	"fmt"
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
	"github.com/fattyatom/clusterdeck/internal/inflight"
	"github.com/fattyatom/clusterdeck/internal/kube"
	"github.com/fattyatom/clusterdeck/internal/metrics"
	"github.com/fattyatom/clusterdeck/internal/release"
	"github.com/fattyatom/clusterdeck/internal/server"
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
	var github *gitops.GitHub
	switch {
	case cfg.GitHubAppID != "":
		key, err := gitops.ParsePrivateKey(cfg.GitHubAppPrivateKey)
		if err != nil {
			return fmt.Errorf("GITHUB_APP_PRIVATE_KEY: %w", err)
		}
		auth := &gitops.AppAuth{API: cfg.GitHubAPIURL, AppID: cfg.GitHubAppID, Key: key}
		github = &gitops.GitHub{API: cfg.GitHubAPIURL, Auth: auth}
		cluster.Git = github
		logger.Info("GitHub auth via GitHub App", "app_id", cfg.GitHubAppID)
	case cfg.GitHubToken != "":
		github = &gitops.GitHub{API: cfg.GitHubAPIURL, Token: cfg.GitHubToken}
		cluster.Git = github
		logger.Info("GitHub auth via GITHUB_TOKEN")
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
		ActionsEnabled:   cfg.ActionsEnabled,
		ActionNamespaces: cfg.ActionsNamespaces,
		AutoRollback:     cfg.AutoRollback,
		GitRollback:      cluster.Git != nil,
		Static:           web.FS(),
		Logger:           logger,
	}
	switch {
	case cfg.DocoCD():
		opts.Docker = &doco.Client{URL: cfg.DocoCDURL, Key: cfg.DocoCDAPIKey}
	case cfg.DocoCDURL != "" || cfg.DocoCDAPIKey != "":
		logger.Warn("Docker view off: it needs both DOCO_CD_URL and DOCO_CD_API_KEY")
	}
	if cfg.InFlightRepo != "" && github == nil {
		logger.Warn("In flight view off: INFLIGHT_REPO is set but there is no GITHUB_TOKEN or GitHub App", "repo", cfg.InFlightRepo)
	}
	var promotions *release.Promotions
	if cfg.InFlightRepo != "" && github != nil {
		owner, name, _ := strings.Cut(cfg.InFlightRepo, "/")
		promotions = &release.Promotions{
			GitHub: github, Owner: owner, Repo: name, Branch: cfg.InFlightBranch,
			Soak: time.Duration(cfg.SoakSeconds) * time.Second, Watch: time.Duration(cfg.WatchSeconds) * time.Second,
		}
		opts.InFlight = &inflight.Service{Promotions: promotions, Argo: cluster}
	}
	var recorder *release.Recorder
	if cfg.ReleasesEnv != "" {
		recorder = &release.Recorder{
			Argo: cluster, Promotions: promotions, Store: release.ConfigMaps{Core: core},
			Env: cfg.ReleasesEnv, Namespace: cfg.ReleasesNamespace, PeerNamespace: cfg.ReleasesPeerNamespace, Logger: logger,
		}
		if promotions != nil {
			repo := &verify.Repo{GitHub: github, Owner: promotions.Owner, Name: promotions.Repo, Branch: cfg.InFlightBranch, PolicyPath: cfg.HealthPolicyPath}
			checker := &verify.Checker{Health: health, Commits: repo}
			if cfg.HealthPolicyPath != "" {
				checker.Policies = &verify.CachedPolicy{Source: repo}
			}
			recorder.Checker = checker
			recorder.Workloads, recorder.Statuses, recorder.PublicURL = cluster, github, cfg.PublicURL()
			recorder.Cluster, recorder.Git = cluster, github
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
	srv := &http.Server{Addr: cfg.ListenAddr, Handler: handler, ReadHeaderTimeout: 10 * time.Second}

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
	if cfg.AutoRollback {
		go autoRollback(ctx, cluster, cfg.ActionsNamespaces, cfg.AutoRollbackInterval, logger)
	}
	logger.Info("listening", "addr", cfg.ListenAddr, "metrics", provider.Name(), "actions", cfg.ActionsEnabled, "oidc", cfg.OIDC())
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func autoRollback(ctx context.Context, cluster *kube.Client, namespaces []string, every time.Duration, logger *slog.Logger) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		results, err := cluster.AutoRollback(ctx, namespaces)
		for _, r := range results {
			logger.Warn("auto rollback", "user", "clusterdeck", "namespace", r.Namespace, "deployment", r.Name, "from", r.From, "to", r.To, "pull_request", r.PullRequest, "reason", r.Reason)
		}
		if err != nil {
			logger.Error("auto rollback check failed", "error", err.Error())
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func restConfig(kubeconfig string) (*rest.Config, error) {
	if kubeconfig != "" {
		return clientcmd.BuildConfigFromFlags("", kubeconfig)
	}
	return rest.InClusterConfig()
}
