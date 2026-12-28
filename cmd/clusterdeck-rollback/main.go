// clusterdeck-rollback writes rollbacks to git for a clusterdeck whose own
// GitHub access is read-only.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/fattyatom/clusterdeck/internal/config"
	"github.com/fattyatom/clusterdeck/internal/gitops"
	"github.com/fattyatom/clusterdeck/internal/kube"
	"github.com/fattyatom/clusterdeck/internal/rollback"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(logger); err != nil {
		logger.Error("fatal", "error", err.Error())
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.RollbackServiceFromOS()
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
	github, err := gitops.New(cfg.GitHubAPIURL, cfg.GitHubToken, cfg.GitHubAppID, cfg.GitHubAppPrivateKey)
	if err != nil {
		return err
	}
	service := rollback.NewService(&kube.Client{Core: core, Dynamic: dyn}, github, rollback.Rules{
		Repo: cfg.Repo, Branch: cfg.Branch, ArgoNamespace: cfg.ArgoNamespace, Namespaces: cfg.Namespaces,
		StackConfig: cfg.DocoCDDeployConfig, Stacks: cfg.RollbackStacks, AutoApps: cfg.AutoApps,
		AppInterval: cfg.AppInterval, HourlyLimit: cfg.HourlyLimit,
	}, logger)
	callers := &rollback.Callers{Core: core, User: cfg.Caller, Audience: cfg.Audience, Logger: logger}
	srv := newServer(cfg.ListenAddr, rollback.Handler(callers, service), logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		srv.Shutdown(shutdown)
	}()
	logger.Info("listening", "addr", cfg.ListenAddr, "repo", cfg.Repo, "branch", cfg.Branch, "namespaces", cfg.Namespaces, "caller", cfg.Caller)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-stopped // a rollback under way finishes first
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
	return &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 10 * time.Second, ErrorLog: slog.NewLogLogger(logger.Handler(), slog.LevelError), ReadTimeout: 10 * time.Second}
}
