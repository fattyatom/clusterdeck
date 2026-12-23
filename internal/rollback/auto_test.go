package rollback

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/fattyatom/clusterdeck/internal/gitops"
)

func autoWorld() *world {
	w := stackWorld()
	w.rules.AutoApps = []string{"shop-testing", "photos-testing", "blog-testing", "docker/testing-shop"}
	return w
}

func askAuto() Request {
	return Request{Application: "shop-testing", From: current, To: earlier, Auto: true, Reason: "checks failed", Merge: true}
}

func askAutoStack() Request {
	return Request{Stack: "testing-shop", From: current, To: earlier, Auto: true, Reason: "unhealthy\nfor 10 minutes", Merge: true}
}

func TestAListedAppIsRolledBackWithoutAPerson(t *testing.T) {
	w := autoWorld()
	req := askAuto()
	req.User, req.Release, req.Snapshot = "someone@example.com", "testing-shop-3333333", dump
	if _, err := w.RollBack(ctx, req); err != nil {
		t.Fatal(err)
	}
	got := w.git.merged[0]
	if !got.Auto || got.User != "clusterdeck" || got.Reason != "checks failed" || got.Snapshot != dump || got.ReleaseID != req.Release {
		t.Fatalf("merged %+v, want it in clusterdeck's name with the data", got)
	}
	if _, err := w.RollBack(ctx, askAutoStack()); err != nil {
		t.Fatal(err)
	}
	if got := w.git.stacks[0]; !got.Auto || got.User != "clusterdeck" || got.Reason != "unhealthy for 10 minutes" || got.Name != "testing-shop" || got.To != earlier {
		t.Fatalf("stack %+v, want it automatic with a reason on one line", got)
	}
}

func TestAutomaticRollbacksThatAreRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		auto []string
		req  Request
		says string
	}{
		"nothing is listed":                    {nil, askAuto(), "automatic"},
		"an application that is not listed":    {[]string{"photos-testing"}, askAuto(), "automatic"},
		"a stack that is not listed":           {[]string{"shop-testing"}, askAutoStack(), "automatic"},
		"a stack listed like an application":   {[]string{"testing-shop"}, askAutoStack(), "automatic"},
		"only data":                            {[]string{"shop-testing"}, Request{Application: "shop-testing", From: current, Auto: true, Merge: true, DataOnly: true, Release: "x", Snapshot: dump}, "never only"},
		"a stack's data from before an update": {[]string{"docker/testing-shop"}, Request{Stack: "testing-shop", From: current, To: earlier, Auto: true, Merge: true, Snapshot: gitops.BeforeUpdate}, "data of a stack"},
		"the data of a stack":                  {[]string{"docker/testing-shop"}, Request{Stack: "testing-shop", From: current, To: earlier, Auto: true, Merge: true, Release: "x", Snapshot: dump}, "data of a stack"},
		"a stack in a pull request left open":  {[]string{"docker/testing-shop"}, Request{Stack: "testing-shop", From: current, To: earlier, Auto: true}, "merged"},
	} {
		w := autoWorld()
		w.rules.AutoApps = tc.auto
		if _, err := w.RollBack(ctx, tc.req); !errors.Is(err, gitops.ErrInvalid) || !strings.Contains(err.Error(), tc.says) || w.git.writes() != 0 {
			t.Errorf("%s: %v, %d writes, want it refused about %q", name, err, w.git.writes(), tc.says)
		}
	}
}

func TestAnAppIsNotRolledBackAutomaticallyTwiceADay(t *testing.T) {
	for name, first := range map[string]Request{"after an automatic one": askAuto(), "after a person's": ask()} {
		w := autoWorld()
		if _, err := w.RollBack(ctx, first); err != nil {
			t.Fatal(err)
		}
		w.at = w.at.Add(24*time.Hour - time.Second)
		if _, err := w.RollBack(ctx, askAuto()); !errors.Is(err, gitops.ErrInvalid) || !strings.Contains(err.Error(), "24 hours") {
			t.Errorf("%s, within a day: %v", name, err)
		}
		if _, err := w.RollBack(ctx, ask()); err != nil {
			t.Errorf("%s, a person within a day: %v", name, err)
		}
		w.at = w.at.Add(24 * time.Hour)
		if _, err := w.RollBack(ctx, askAuto()); err != nil {
			t.Errorf("%s, a day later: %v", name, err)
		}
	}
}

func TestAutomaticRollbacksStopWhenManyAppsFail(t *testing.T) {
	w := autoWorld()
	for i, app := range []string{"shop-testing", "photos-testing", "blog-testing"} {
		req := askAuto()
		req.Application = app
		_, err := w.RollBack(ctx, req)
		if i < 2 && err != nil {
			t.Fatalf("%s: %v", app, err)
		}
		if i == 2 && (!errors.Is(err, gitops.ErrInvalid) || !strings.Contains(err.Error(), "automatic rollbacks within an hour")) {
			t.Fatalf("the third: %v", err)
		}
	}
	person := ask()
	person.Application = "blog-testing"
	if _, err := w.RollBack(ctx, person); err != nil {
		t.Fatalf("a person still can: %v", err)
	}
	w.at = w.at.Add(time.Hour)
	req := askAuto()
	req.Application = "photos-testing"
	w.opened = w.opened[:0]
	if _, err := w.RollBack(ctx, req); err != nil {
		t.Fatalf("an hour later: %v", err)
	}
}

func TestTheClientPassesOnWhyAStackGoesBackByItself(t *testing.T) {
	service := &fakeRoller{pr: &gitops.PullRequest{Number: 9}}
	url, _ := serve(t, service)
	c, _ := client(t, url)
	if _, err := c.RollBackStack(ctx, gitops.StackRequest{Name: "testing-shop", From: current, To: earlier, Auto: true, Reason: "unhealthy"}); err != nil {
		t.Fatal(err)
	}
	want := Request{Stack: "testing-shop", From: current, To: earlier, Auto: true, Reason: "unhealthy", Merge: true}
	if len(service.asked) != 1 || service.asked[0] != want {
		t.Fatalf("asked %+v, want %+v", service.asked, want)
	}
}
