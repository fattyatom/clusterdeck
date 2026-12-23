package kube

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/fattyatom/clusterdeck/internal/gitops"
)

type fakeGit struct {
	opened  []gitops.Request
	landed  bool
	openErr error
	result  *gitops.PullRequest
}

func (f *fakeGit) OpenRollback(_ context.Context, req gitops.Request) (*gitops.PullRequest, error) {
	f.opened = append(f.opened, req)
	if f.openErr != nil {
		return nil, f.openErr
	}
	if f.result != nil {
		return f.result, nil
	}
	return &gitops.PullRequest{Number: 9, URL: "https://github.com/o/r/pull/9"}, nil
}

func (f *fakeGit) RolledBackSince(context.Context, gitops.Source, string, string) (bool, error) {
	return f.landed, nil
}

func gitApp(source map[string]any, sources []any) map[string]any {
	obj := argoAppObj("shop", map[string]any{"selfHeal": true})
	spec := obj["spec"].(map[string]any)
	if source != nil {
		spec["source"] = source
	}
	if sources != nil {
		spec["sources"] = sources
	}
	return obj
}

var gitSource = map[string]any{"repoURL": "https://github.com/o/r.git", "path": "apps/shop", "targetRevision": "main"}

func TestRollbackModes(t *testing.T) {
	cases := []struct {
		name    string
		app     map[string]any
		git     bool
		mode    string
		allowed bool
		reason  string
	}{
		{"self-heal without git", gitApp(gitSource, nil), false, ModeNone, false, "Configure a GitHub token"},
		{"self-heal with git", gitApp(gitSource, nil), true, ModePullRequest, true, "opens a pull request"},
		{"helm chart", gitApp(map[string]any{"repoURL": "https://charts.example.com", "chart": "x", "targetRevision": "1.0"}, nil), true, ModeNone, false, "Helm repository"},
		{"multi-source", gitApp(nil, []any{gitSource, gitSource}), true, ModeNone, false, "several sources"},
		{"gitlab", gitApp(map[string]any{"repoURL": "https://gitlab.com/o/r.git", "path": "apps/shop"}, nil), true, ModeNone, false, "not a github.com repository"},
		{"no self-heal stays in the cluster", argoAppObj("shop", map[string]any{"prune": true}), true, ModeCluster, true, "OutOfSync"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := newClient(t, argoDyn(t, tc.app), rolloutDeployment(2, nil), rs(1, "web:1", time.Hour), rs(2, "web:2", time.Minute))
			if tc.git {
				c.Git = &fakeGit{}
			}
			r, err := c.Rollouts(context.Background(), "shop", "shop")
			if err != nil {
				t.Fatal(err)
			}
			p := r[0].Rollback
			if p.Mode != tc.mode || p.Allowed != tc.allowed || !strings.Contains(p.Reason, tc.reason) {
				t.Fatalf("policy = %+v", p)
			}
			if tc.mode == ModePullRequest && r[0].Manager.PreviousRevision != "1111111" {
				t.Fatalf("previous revision = %q", r[0].Manager.PreviousRevision)
			}
		})
	}
}

func TestRollbackPR(t *testing.T) {
	ctx := context.Background()
	git := &fakeGit{}
	c, _ := newClient(t, argoDyn(t, gitApp(gitSource, nil)), rolloutDeployment(2, nil), rs(1, "web:1", time.Hour), rs(2, "web:2", time.Minute))

	if _, err := c.RollbackPR(ctx, "argocd", "shop", "", "me"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("without git: %v", err)
	}
	c.Git = git

	for _, rev := range []string{"abcdef1234", "deadbeef"} {
		if _, err := c.RollbackPR(ctx, "argocd", "shop", rev, "me"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("revision %s: %v", rev, err)
		}
	}
	msg, err := c.RollbackPR(ctx, "argocd", "shop", "", "me")
	if err != nil || !strings.Contains(msg, "#9") {
		t.Fatalf("msg = %q err = %v", msg, err)
	}
	req := git.opened[len(git.opened)-1]
	if req.FromRevision != "abcdef1234" || req.ToRevision != "1111111" || req.User != "me" || req.Auto || req.Source.Path != "apps/shop" {
		t.Fatalf("request = %+v", req)
	}

	if _, err := c.Rollback(ctx, "shop", "web", 0, "me"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("a cluster rollback must be refused in pull-request mode: %v", err)
	}

	git.result = &gitops.PullRequest{Number: 3, URL: "u3", Existing: true}
	if msg, _ := c.RollbackPR(ctx, "argocd", "shop", "1111111", "me"); !strings.Contains(msg, "already open") {
		t.Fatalf("msg = %q", msg)
	}
	git.result, git.openErr = nil, gitops.ErrNoChange
	if _, err := c.RollbackPR(ctx, "argocd", "shop", "1111111", "me"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("no change: %v", err)
	}
	git.openErr = gitops.ErrInvalid
	if _, err := c.RollbackPR(ctx, "argocd", "shop", "1111111", "me"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a commit git refuses: %v", err)
	}
	git.openErr = errors.New("boom")
	if _, err := c.RollbackPR(ctx, "argocd", "shop", "1111111", "me"); err == nil || errors.Is(err, ErrInvalid) {
		t.Fatalf("GitHub failing is not the request's fault: %v", err)
	}
}

func TestOneArgoApplicationReadsLikeTheList(t *testing.T) {
	ctx := context.Background()
	c, _ := newClient(t, argoDyn(t, gitApp(gitSource, nil)))
	list, err := c.ArgoApplications(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	one, err := c.ArgoApplication(ctx, "argocd", "shop")
	if err != nil || !reflect.DeepEqual(one, list[0]) {
		t.Fatalf("one = %+v, %v, want %+v", one, err, list[0])
	}
	if one.Source == nil || one.Source.Path != "apps/shop" || one.Destination != "shop" || len(one.History) == 0 {
		t.Fatalf("one = %+v", one)
	}
	for _, at := range [][2]string{{"argocd", "ghost"}, {"elsewhere", "shop"}} {
		if _, err := c.ArgoApplication(ctx, at[0], at[1]); !apierrors.IsNotFound(err) {
			t.Errorf("%v: %v, want not found", at, err)
		}
	}
	c.Dynamic = nil
	if _, err := c.ArgoApplication(ctx, "argocd", "shop"); !errors.Is(err, ErrInvalid) {
		t.Errorf("without Argo CD: %v", err)
	}
}

func TestRollbackPRRespectsActionNamespaces(t *testing.T) {
	ctx := context.Background()
	git := &fakeGit{}
	c, _ := newClient(t, argoDyn(t, gitApp(gitSource, nil)), rolloutDeployment(2, nil), rs(1, "web:1", time.Hour), rs(2, "web:2", time.Minute))
	c.Git = git

	c.ActionNamespaces = []string{"photos-testing"}
	if _, err := c.RollbackPR(ctx, "argocd", "shop", "", "me"); !errors.Is(err, ErrForbidden) || !strings.Contains(err.Error(), "ACTIONS_NAMESPACES") {
		t.Fatalf("an app outside ACTIONS_NAMESPACES: %v", err)
	}
	if len(git.opened) != 0 {
		t.Fatal("a pull request was opened for an app outside ACTIONS_NAMESPACES")
	}

	c.ActionNamespaces = []string{"photos-testing", "shop"}
	if _, err := c.RollbackPR(ctx, "argocd", "shop", "", "me"); err != nil || len(git.opened) != 1 {
		t.Fatalf("an app inside ACTIONS_NAMESPACES: %v", err)
	}
}

func TestAutoRollbackByPR(t *testing.T) {
	ctx := context.Background()
	opted := map[string]string{AnnAutoRollback: "true"}
	setup := func(git *fakeGit) *Client {
		c, _ := newClient(t, argoDyn(t, gitApp(gitSource, nil)), rolloutDeployment(2, opted), rs(1, "web:1", time.Hour), rs(2, "web:2", 10*time.Minute), crashingPod(2))
		c.Git = git
		return c
	}

	git := &fakeGit{}
	res, err := setup(git).AutoRollback(ctx, nil)
	if err != nil || len(res) != 1 || res[0].PullRequest != "https://github.com/o/r/pull/9" {
		t.Fatalf("res = %+v err = %v", res, err)
	}
	req := git.opened[0]
	if !req.Auto || req.ToRevision != "1111111" || !strings.Contains(req.Reason, "CrashLoopBackOff") {
		t.Fatalf("request = %+v", req)
	}

	for name, g := range map[string]*fakeGit{
		"a rollback already landed": {landed: true},
		"pull request already open": {result: &gitops.PullRequest{Existing: true}},
		"branch already exists":     {openErr: gitops.ErrExists},
	} {
		t.Run(name, func(t *testing.T) {
			res, err := setup(g).AutoRollback(ctx, nil)
			if err != nil || len(res) != 0 {
				t.Fatalf("res = %+v err = %v", res, err)
			}
		})
	}
	covered := setup(&fakeGit{})
	covered.ReleasedApps = []string{"shop"}
	if res, err := covered.AutoRollback(ctx, nil); err != nil || len(res) != 0 {
		t.Fatalf("an application whose releases are rolled back whole: %+v, %v", res, err)
	}
	if g := (&fakeGit{landed: true}); len(func() []gitops.Request { setup(g).AutoRollback(ctx, nil); return g.opened }()) != 0 {
		t.Fatal("no pull request may be opened after a rollback landed")
	}
}

func TestARefusedAutoRollbackDoesNotStopTheOthers(t *testing.T) {
	opted := map[string]string{AnnAutoRollback: "true"}
	first, second := rolloutDeployment(2, opted), rolloutDeployment(2, opted)
	second.Name = "worker"
	before, after := rs(1, "web:1", time.Hour), rs(2, "web:2", 10*time.Minute)
	before.Name, after.Name = "worker-h1", "worker-h2"
	before.OwnerReferences[0].Name, after.OwnerReferences[0].Name = "worker", "worker"
	git := &fakeGit{openErr: fmt.Errorf("%w: shop had a rollback a moment ago", gitops.ErrInvalid)}
	c, _ := newClient(t, argoDyn(t, gitApp(gitSource, nil)), first, second, before, after, rs(1, "web:1", time.Hour), rs(2, "web:2", 10*time.Minute), crashingPod(2))
	c.Git = git
	_, err := c.AutoRollback(context.Background(), nil)
	if len(git.opened) != 2 {
		t.Fatalf("asked for %d rollbacks, want 2", len(git.opened))
	}
	for _, want := range []string{"shop/web: ", "shop/worker: ", "a moment ago"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to name %q", err, want)
		}
	}
}
