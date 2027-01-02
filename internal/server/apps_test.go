package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fattyatom/clusterdeck/internal/doco"
	"github.com/fattyatom/clusterdeck/internal/kube"
	"github.com/fattyatom/clusterdeck/internal/stack"
)

func readApps(t *testing.T, s http.Handler) (appList, map[string]kube.Group) {
	t.Helper()
	rec := do(s, "GET", "/api/apps", "", authed)
	var got appList
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("apps = %d %s (%v)", rec.Code, rec.Body, err)
	}
	groups := map[string]kube.Group{}
	for _, e := range got.Environments {
		for _, g := range e.Groups {
			groups[e.ID+"/"+g.Key] = g
		}
	}
	return got, groups
}

func TestAppsStillAnswerWithoutTheirBackups(t *testing.T) {
	for name, tc := range map[string]struct {
		jobsErr, restoreErr error
		want                string
		jobs, templates     bool
	}{
		"all read":            {nil, nil, "", true, true},
		"jobs refused":        {errors.New("no cronjobs"), nil, "no cronjobs", false, true},
		"templates refused":   {nil, errors.New("no configmaps"), "no configmaps", true, false},
		"neither can be read": {errors.New("no cronjobs"), errors.New("no configmaps"), "no cronjobs", false, false},
	} {
		t.Run(name, func(t *testing.T) {
			s, fc, _, logs := newServer(Options{AuthHeader: "X-User"})
			fc.jobsErr, fc.restoreErr = tc.jobsErr, tc.restoreErr
			if rec := do(s, "GET", "/api/apps", "", nil); rec.Code != http.StatusUnauthorized {
				t.Fatalf("signed out = %d, want 401", rec.Code)
			}
			rec := do(s, "GET", "/api/apps", "", map[string]string{"X-User": "alex@example.com"})
			var got appList
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK || len(got.Environments) != 1 {
				t.Fatalf("apps = %d %s", rec.Code, rec.Body)
			}
			g := got.Environments[0].Groups[0]
			if got.BackupError != tc.want || (g.Jobs != nil) != tc.jobs || (g.Templates != nil) != tc.templates {
				t.Errorf("error %q, group %+v", got.BackupError, g)
			}
			if tc.want != "" && !strings.Contains(logs.String(), tc.want) {
				t.Errorf("the log does not say why: %s", logs)
			}
		})
	}
}

func TestAppsHoldsThoseOfBothPlatforms(t *testing.T) {
	s, _, _, _ := newServer(Options{Docker: fakeDocker{}, ActionsEnabled: true, AuthHeader: "X-Forwarded-Email"})
	got, groups := readApps(t, s)
	if !slices.Equal(got.Notices, []string{"Docker: Runs: no"}) || len(groups) != 3 {
		t.Fatalf("apps = %+v", got)
	}
	if g := groups["production/shop"]; !g.CanAct || g.Apps[0].Stack != nil {
		t.Errorf("the cluster's shop = %+v", g)
	}

	web := groups["testing/web"]
	if web.CanAct || web.Unhealthy != 0 || web.Ready != 1 || web.Desired != 1 || web.Pods != 3 || web.Backup != nil {
		t.Errorf("web = %+v, want only the service that must run waited for, and no action", web)
	}
	if len(web.Jobs) != 2 || web.Jobs[0].Name != "cleanup" {
		t.Errorf("tasks of web = %+v", web.Jobs)
	}
	st := web.Apps[0].Stack
	if st == nil || st.Status.Text != "healthy" || st.Revision != "abc1234" || st.DeployedAt == nil || st.Failed != nil || st.Auto != nil || st.CanRollBack {
		t.Errorf("stack of web = %+v", st)
	}

	shop := groups["testing/shop"]
	if shop.Unhealthy != 1 || shop.Ready != 1 || shop.Desired != 2 || len(shop.Apps[0].Workloads) != 1 {
		t.Fatalf("shop = %+v, want one service with two containers", shop)
	}
	w := shop.Apps[0].Workloads[0]
	if w.Kind != "Service" || w.Status.Text != "exited (1)" || len(w.Pods) != 2 || w.Pods[1].Name != "shop-web-2" || w.Pods[0].Restarts != nil || w.Images[0] != "example/shop:2" {
		t.Errorf("service = %+v, want the state of its worst container", w)
	}
	if f := shop.Apps[0].Stack.Failed; f == nil || f.Text != "no image" || f.At == nil || f.At.IsZero() {
		t.Errorf("failed deployment = %+v", f)
	}
}

func TestAppsSayWhichStacksCanBeRolledBack(t *testing.T) {
	at := time.Date(2026, 1, 1, 4, 0, 0, 0, time.UTC)
	may := Options{Docker: fakeDocker{}, Stacks: &fakeStacks{}, ActionsEnabled: true, AuthHeader: "X-Forwarded-Email"}
	stacks := func(opts Options) (appList, *kube.Stack, *kube.Stack) {
		s, _, _, _ := newServer(opts)
		got, groups := readApps(t, s)
		return got, groups["testing/web"].Apps[0].Stack, groups["testing/shop"].Apps[0].Stack
	}

	if _, web, shop := stacks(may); !web.CanRollBack || shop.CanRollBack {
		t.Errorf("web %v, shop %v: want only the stack git names", web.CanRollBack, shop.CanRollBack)
	}
	viewer := may
	viewer.ViewOnlyUsers = []string{"me@example.com"}
	if _, web, _ := stacks(viewer); web.CanRollBack {
		t.Error("offered to a viewer")
	}
	unread := may
	unread.Stacks = &fakeStacks{err: errors.New("github: secret detail")}
	if got, web, _ := stacks(unread); web.CanRollBack || !strings.HasPrefix(got.Notices[1], "Rollbacks: ") || strings.Contains(strings.Join(got.Notices, ""), "secret detail") {
		t.Errorf("git unreadable: %+v", got.Notices)
	}

	if _, web, _ := stacks(may); web.Check != nil {
		t.Errorf("check = %+v with none configured", web.Check)
	}
	checked := may
	checked.StackChecks = func(name, revision string) *kube.StackCheck {
		if name != "testing-web" {
			return nil
		}
		return &kube.StackCheck{Text: "of " + revision}
	}
	if _, web, shop := stacks(checked); web.Check == nil || web.Revision == "" || web.Check.Text != "of "+web.Revision || shop.Check != nil {
		t.Errorf("checks: web %+v, shop %+v", web.Check, shop.Check)
	}

	auto := may
	auto.AutoStacks = func() map[string]*stack.Note {
		return map[string]*stack.Note{"testing-web": {At: at, Text: "Merged #9"}, "testing-shop": nil}
	}
	_, web, shop := stacks(auto)
	if web.Auto == nil || web.Auto.Text != "Merged #9" || web.Auto.At == nil || !web.Auto.At.Equal(at) {
		t.Errorf("what was done = %+v", web.Auto)
	}
	if shop.Auto == nil || shop.Auto.At != nil || !strings.HasPrefix(shop.Auto.Text, "Rolled back automatically") {
		t.Errorf("nothing done yet = %+v", shop.Auto)
	}
}

func TestAppsShowWithoutArgoCD(t *testing.T) {
	s, fc, _, logs := newServer(Options{})
	fc.argoErr = errors.New("no answer")
	if got, groups := readApps(t, s); !slices.Equal(got.Notices, []string{"Argo CD: no answer"}) || len(groups) != 1 {
		t.Errorf("apps = %+v, want the cluster's and one notice", got)
	}
	if !strings.Contains(logs.String(), `"level":"ERROR"`) || !strings.Contains(logs.String(), "no answer") {
		t.Errorf("log = %q, want the reason", logs)
	}
}

func TestAppsOfTheClusterShowWithoutDocker(t *testing.T) {
	s, _, _, logs := newServer(Options{Docker: fakeDocker{err: errors.New("no answer")}})
	got, groups := readApps(t, s)
	if !slices.Equal(got.Notices, []string{"Docker: no answer"}) || len(groups) != 1 {
		t.Errorf("apps = %+v, want the cluster's and one notice", got)
	}
	if !strings.Contains(logs.String(), "no answer") {
		t.Errorf("log = %q, want the reason", logs)
	}
	s, _, _, _ = newServer(Options{})
	if got, _ := readApps(t, s); got.Notices == nil || len(got.Notices) != 0 {
		t.Errorf("without doco-cd: %#v", got.Notices)
	}
}

type silentDocker struct{ fakeDocker }

func (silentDocker) Report(ctx context.Context) (*doco.Report, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func (silentDocker) Jobs(ctx context.Context) ([]doco.Job, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestADockerThatNeverAnswersDoesNotHoldUpTheCluster(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _, _, _ := newServer(Options{Docker: silentDocker{}})
		start := time.Now()
		got, groups := readApps(t, s)
		if waited := time.Since(start); waited > 2*dockerWait || len(groups) != 1 || len(got.Notices) != 1 {
			t.Errorf("after %v: %+v", waited, got)
		}
		start = time.Now()
		if activity := readActivity(t, s); time.Since(start) > dockerWait || len(activity.Notices) != 1 {
			t.Errorf("activity after %v: %+v", time.Since(start), activity)
		}
	})
}

type envlessDocker struct{ fakeDocker }

func (envlessDocker) Report(context.Context) (*doco.Report, error) {
	return &doco.Report{Apps: []doco.AppReport{{App: doco.App{Stack: "proxy", App: "proxy"}}}}, nil
}

func TestADockerAppWithoutAnEnvironmentIsShared(t *testing.T) {
	s, _, _, _ := newServer(Options{Docker: envlessDocker{}})
	if _, groups := readApps(t, s); groups["platform/proxy"].Key != "proxy" {
		t.Errorf("groups = %+v", groups)
	}
}
