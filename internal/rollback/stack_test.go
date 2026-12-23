package rollback

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/fattyatom/clusterdeck/internal/gitops"
)

const (
	deployFile = ".doco-cd.testing.yml"
	backup     = "2026-01-02T03:04:05Z/2026-01-02T03:05:00Z"
)

func stackWorld() *world {
	w := newWorld()
	w.rules.StackConfig = deployFile
	return w
}

func askStack() Request {
	return Request{Stack: "testing-shop", From: current, To: earlier, User: "me@example.com", Merge: true}
}

func TestAStackIsRolledBackInTheServicesOwnDeploymentFile(t *testing.T) {
	w := stackWorld()
	if pr, err := w.RollBack(ctx, askStack()); err != nil || pr.Number != 9 {
		t.Fatalf("%+v, %v", pr, err)
	}
	want := gitops.StackRequest{
		Stacks: gitops.Stacks{RepoURL: "https://github.com/acme/infra", Branch: "main", Config: deployFile},
		Name:   "testing-shop", From: current, To: earlier, User: "me@example.com",
	}
	if w.git.writes() != 1 || len(w.git.stacks) != 1 || w.git.stacks[0] != want {
		t.Fatalf("git = %+v, want %+v", w.git, want)
	}
	if !strings.Contains(w.log.String(), `"stack":"testing-shop"`) {
		t.Fatalf("log = %s, want the stack", w.log)
	}
}

func TestTheDataOfAStackGoesBackToo(t *testing.T) {
	for name, to := range map[string]string{"with a version": earlier, "alone": ""} {
		w := stackWorld()
		req := askStack()
		req.To, req.Snapshot, req.DataOnly = to, backup, to == ""
		if _, err := w.RollBack(ctx, req); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := w.git.stacks[0]; got.Backup != backup || got.To != to || got.From != current {
			t.Errorf("%s: asked git for %+v", name, got)
		}
		if !strings.Contains(w.log.String(), backup) {
			t.Errorf("%s: log = %s, want the backup", name, w.log)
		}
	}
}

func TestStackRequestsThatAreRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*Request)
		says   string
	}{
		"an application too":                      {func(r *Request) { r.Application = "shop-testing" }, "alone"},
		"with a release":                          {func(r *Request) { r.Release, r.Snapshot = "testing-shop-3333333", dump }, "without a release"},
		"only data, of a backup it does not name": {func(r *Request) { r.DataOnly, r.To = true, "" }, "needs a backup"},
		"only data, and a version":                {func(r *Request) { r.DataOnly, r.Snapshot = true, backup }, "names no version"},
		"nobody asked":                            {func(r *Request) { r.Auto = true }, "automatic"},
		"nobody asked, with data":                 {func(r *Request) { r.Auto, r.Snapshot = true, backup }, "never restored automatically"},
		"data, left open":                         {func(r *Request) { r.Merge, r.Snapshot = false, backup }, "merged"},
		"data, no target":                         {func(r *Request) { r.To, r.Snapshot = "", backup }, "not a commit"},
		"left open":                               {func(r *Request) { r.Merge = false }, "merged"},
		"no user":                                 {func(r *Request) { r.User = "" }, "user"},
		"a name that is a path":                   {func(r *Request) { r.Stack = "../shop" }, "not the name"},
		"a target that is a ref":                  {func(r *Request) { r.To = "main" }, "not a commit"},
		"no target":                               {func(r *Request) { r.To = "" }, "not a commit"},
		"a start that is a ref":                   {func(r *Request) { r.From = "main" }, "not a commit"},
	} {
		w := stackWorld()
		req := askStack()
		tc.change(&req)
		if _, err := w.RollBack(ctx, req); !errors.Is(err, gitops.ErrInvalid) || !strings.Contains(err.Error(), tc.says) || w.git.writes() != 0 {
			t.Errorf("%s: %v, %d writes, want it refused about %q", name, err, w.git.writes(), tc.says)
		}
	}
	w := newWorld()
	if _, err := w.RollBack(ctx, askStack()); !errors.Is(err, gitops.ErrInvalid) || w.git.writes() != 0 {
		t.Errorf("without a deployment file: %v, %d writes", err, w.git.writes())
	}
}

func TestAStackThatIsNotListedIsRefused(t *testing.T) {
	w := stackWorld()
	w.rules.Stacks = []string{"testing-shop"}
	if _, err := w.RollBack(ctx, askStack()); err != nil || w.git.writes() != 1 {
		t.Fatalf("the listed one: %v, %d writes", err, w.git.writes())
	}
	for _, auto := range []bool{false, true} {
		w := stackWorld()
		w.rules.Stacks, w.rules.AutoApps = []string{"testing-shop"}, []string{"docker/testing-blog"}
		req := askStack()
		req.Stack, req.Auto = "testing-blog", auto
		if _, err := w.RollBack(ctx, req); !errors.Is(err, gitops.ErrInvalid) || !strings.Contains(err.Error(), "testing-blog") || w.git.writes() != 0 {
			t.Errorf("auto %v: %v, %d writes, want testing-blog refused", auto, err, w.git.writes())
		}
	}
}

func TestStacksCountTowardsTheLimits(t *testing.T) {
	w := stackWorld()
	if _, err := w.RollBack(ctx, askStack()); err != nil {
		t.Fatal(err)
	}
	if _, err := w.RollBack(ctx, askStack()); !errors.Is(err, gitops.ErrInvalid) || !strings.Contains(err.Error(), "testing-shop") {
		t.Fatalf("again at once: %v", err)
	}
	w.at = w.at.Add(10 * time.Minute)
	for _, name := range []string{"testing-shop", "testing-blog"} {
		req := askStack()
		req.Stack = name
		if _, err := w.RollBack(ctx, req); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := w.RollBack(ctx, ask()); !errors.Is(err, gitops.ErrInvalid) || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("the fourth within an hour, an application: %v", err)
	}
}

func TestTheClientNamesOnlyTheStack(t *testing.T) {
	service := &fakeRoller{pr: &gitops.PullRequest{Number: 9}}
	url, _ := serve(t, service)
	c, _ := client(t, url)
	if pr, err := c.RollBackStack(ctx, gitops.StackRequest{
		Stacks: gitops.Stacks{RepoURL: "https://github.com/acme/other", Branch: "next", Config: "x.yml"}, Name: "testing-shop", From: current, To: earlier, User: "me@example.com",
	}); err != nil || pr.Number != 9 {
		t.Fatalf("%+v, %v", pr, err)
	}
	if len(service.asked) != 1 || service.asked[0] != askStack() {
		t.Fatalf("asked %+v, want %+v", service.asked, askStack())
	}
	for to, only := range map[string]bool{earlier: false, "": true} {
		service.asked = nil
		if _, err := c.RollBackStack(ctx, gitops.StackRequest{Name: "testing-shop", From: current, To: to, Backup: backup, User: "me@example.com"}); err != nil {
			t.Fatal(err)
		}
		want := askStack()
		want.To, want.Snapshot, want.DataOnly = to, backup, only
		if service.asked[0] != want {
			t.Errorf("asked %+v, want %+v", service.asked[0], want)
		}
	}
}
