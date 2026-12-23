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
	"slices"
	"strings"
	"time"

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

func (g *demoGit) RollBackStack(ctx context.Context, req gitops.StackRequest) (*gitops.PullRequest, error) {
	versions, err := g.StackVersions(ctx, req.Stacks, req.Name, "")
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(versions, func(v gitops.StackVersion) bool { return v.Revision == req.To })
	dataOnly := req.To == "" && req.Backup != ""
	if req.From != versions[0].Revision || !dataOnly && (i < 1 || versions[i].Blocked != "") {
		return nil, fmt.Errorf("%w: git has a newer change to %s; look again", gitops.ErrInvalid, req.Name)
	}
	pr, err := g.OpenRollback(ctx, gitops.Request{App: gitops.StackApp(req.Name), FromRevision: req.From})
	if err == nil && i > 0 && versions[i].Review != "" {
		pr.Unmerged = "it needs a look first: " + versions[i].Review
	}
	return pr, err
}

func (g *demoGit) StackNames(context.Context, gitops.Stacks) ([]string, error) {
	return []string{"testing-status", "testing-wiki"}, nil
}

// StackVersions has one version of each kind the dialog can show. Only the data
// of testing-wiki can go back too.
func (g *demoGit) StackVersions(_ context.Context, _ gitops.Stacks, name, _ string) ([]gitops.StackVersion, error) {
	app := strings.TrimPrefix(name, "testing-")
	at := func(days int) time.Time { return time.Now().AddDate(0, 0, -days).UTC() }
	image := func(tag string) []string { return []string{"ghcr.io/example/" + app + ":" + tag} }
	restores := app == "wiki"
	var copiedAt *time.Time
	updated := time.Now().Add(-12 * time.Hour).UTC()
	if restores {
		copiedAt = &updated
	}
	return []gitops.StackVersion{
		{Revision: "3f2a9c1e5b7d44aa0c1d2e3f4a5b6c7d8e9f0a1b", Title: app + ": update to 7.4 (#431)", At: updated, Images: image("7.4"), Running: true, Restores: restores},
		{Revision: "8d0e4b2aa1c30b7e5f6a7b8c9d0e1f2a3b4c5d6e", Title: app + ": update to 7.3 (#418)", At: at(3), Images: image("7.3"), Restores: restores, CopiedAt: copiedAt},
		{Revision: "c41d7e90b2a35f68d1e2f3a4b5c6d7e8f9a0b1c2", Title: app + ": add a cache (#402)", At: at(12), Images: image("7.2"),
			Review: "its entry in .doco-cd.testing.yml also changed since then, and stays as it is"},
		{Revision: "0a9b8c7d6e5f4a3b2c1d0e9f8a7b6c5d4e3f2a1b", Title: app + ": first version (#377)", At: at(30), Images: image("7.0"),
			Blocked: ".doco-cd.testing.yml does not deploy " + name + " at 0a9b8c7"},
	}, nil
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
		Repo: "example/infra", Branch: "main", StackConfig: ".doco-cd.testing.yml", AutoApps: []string{"calendar-testing"}, ArgoNamespace: "argocd", Namespaces: cluster.ActionNamespaces, HourlyLimit: 1000,
	}, logger)
	callers := &rollback.Callers{Core: cs, User: account, Audience: audience, Logger: logger}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	go func() { log.Fatal(http.Serve(listener, rollback.Handler(callers, service))) }()
	return &rollback.Client{Reader: git, URL: "http://" + listener.Addr().String(), TokenFile: tokenFile, Logger: logger}
}
