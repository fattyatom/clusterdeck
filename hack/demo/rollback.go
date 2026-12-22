package main

import (
	"context"
	"fmt"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"

	authv1 "k8s.io/api/authentication/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/fattyatom/clusterdeck/internal/gitops"
	"github.com/fattyatom/clusterdeck/internal/kube"
	"github.com/fattyatom/clusterdeck/internal/rollback"
)

// demoGit opens and merges pull requests that exist nowhere.
type demoGit struct {
	n     int
	allow func(app string) error
}

func (g *demoGit) BeforeWriting(allow func(app string) error) { g.allow = allow }

func (g *demoGit) OpenRollback(_ context.Context, req gitops.Request) (*gitops.PullRequest, error) {
	if err := g.allow(req.App); err != nil {
		return nil, err
	}
	g.n++
	return &gitops.PullRequest{Number: 40 + g.n, URL: fmt.Sprintf("https://github.com/example/infra/pull/%d", 40+g.n), Branch: gitops.BranchFor(req.App, req.FromRevision)}, nil
}

func (g *demoGit) RollBack(ctx context.Context, req gitops.RestoreRequest) (*gitops.PullRequest, error) {
	return g.OpenRollback(ctx, req.Request)
}

func (g *demoGit) RolledBackSince(context.Context, gitops.Source, string, string) (bool, error) {
	return false, nil
}

// demoRollbackService runs the real rollback service on a port of its own, and
// returns the client clusterdeck asks it with.
func demoRollbackService(cs *fake.Clientset, cluster *kube.Client) *rollback.Client {
	const account, audience, token = "system:serviceaccount:clusterdeck:clusterdeck", "clusterdeck-rollback", "demo"
	cs.PrependReactor("create", "tokenreviews", func(a k8stesting.Action) (bool, runtime.Object, error) {
		review := a.(k8stesting.CreateAction).GetObject().(*authv1.TokenReview).DeepCopy()
		if review.Spec.Token == token {
			review.Status = authv1.TokenReviewStatus{Authenticated: true, Audiences: review.Spec.Audiences, User: authv1.UserInfo{Username: account}}
		}
		return true, review, nil
	})
	dir, err := os.MkdirTemp("", "clusterdeck-demo")
	if err != nil {
		log.Fatal(err)
	}
	tokenFile := filepath.Join(dir, "token")
	if err := os.WriteFile(tokenFile, []byte(token), 0o600); err != nil {
		log.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	git := &demoGit{}
	// No interval and a high limit, so the same rollback can be tried over and over.
	service := rollback.NewService(cluster, git, rollback.Rules{
		Repo: "example/infra", Branch: "main", ArgoNamespace: "argocd", Namespaces: cluster.ActionNamespaces, HourlyLimit: 1000,
	}, logger)
	callers := &rollback.Callers{Core: cs, User: account, Audience: audience, Logger: logger}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	go func() { log.Fatal(http.Serve(listener, rollback.Handler(callers, service))) }()
	return &rollback.Client{Reader: git, URL: "http://" + listener.Addr().String(), TokenFile: tokenFile, Logger: logger}
}
