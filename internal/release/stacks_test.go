package release

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/fattyatom/clusterdeck/internal/doco"
	"github.com/fattyatom/clusterdeck/internal/gitops"
	"github.com/fattyatom/clusterdeck/internal/metrics"
	"github.com/fattyatom/clusterdeck/internal/platform"
	"github.com/fattyatom/clusterdeck/internal/verify"
)

// host is a Docker host with one app, shop, in testing. Its rule reads the logs.
type host struct {
	*StackChecks
	metrics.Health
	apps      []doco.AppReport
	down      error
	folders   map[string]string
	folderErr error
	policy    string
	errors    int64
	scopes    []string
	clock     time.Time
	log       bytes.Buffer
	kube      *fake.Clientset
}

func (h *host) Report(context.Context) (*doco.Report, error) {
	return &doco.Report{Apps: h.apps, Notices: []string{"Apps: refused"}}, h.down
}

func (h *host) StackFolders(context.Context, gitops.Stacks) (map[string]string, error) {
	return h.folders, h.folderErr
}

func (h *host) Policy(context.Context) (verify.Policy, error) {
	return verify.ParsePolicy([]byte(h.policy))
}

func (h *host) CountLogs(_ context.Context, filter string, _, _ time.Time) (int64, error) {
	h.scopes = append(h.scopes, filter)
	if strings.Contains(filter, "AND (") {
		return h.errors, nil
	}
	return 50, nil
}

func (h *host) again() {
	h.StackChecks = &StackChecks{
		Env: EnvTesting, Docker: h, Folders: h, Checker: &verify.Checker{Health: h, Policies: h},
		Store: StackConfigMap{Core: h.kube}, Namespace: "deck-testing", PeerNamespace: "deck", Logger: slog.New(slog.NewJSONHandler(&h.log, nil)),
		Now: func() time.Time { return h.clock },
	}
}

func service(name, state, health string) doco.Service {
	return doco.Service{Name: name, Role: doco.RoleService, State: state, Health: health, Status: platform.Status{Text: health}}
}

func shopStack(env, revision string, at time.Time) doco.AppReport {
	ended := at.Add(20 * time.Second)
	return doco.AppReport{DeployedRun: &doco.Run{CreatedAt: at.Add(-time.Minute), FinishedAt: &ended}, App: doco.App{Stack: env + "-shop", Env: env, App: "shop", Revision: revision, DeployedAt: &at, Health: doco.Healthy,
		Services: []doco.Service{service("web", "running", "healthy")}}}
}

func newHost(t *testing.T) *host {
	t.Helper()
	h := &host{clock: now, kube: fake.NewSimpleClientset(), folders: map[string]string{"testing-shop": "apps/shop/testing"},
		policy: `{"apps": {"apps/shop": {"slug": "shop"}}}`, apps: []doco.AppReport{shopStack("testing", "aaaaaaa", now)}}
	h.again()
	return h
}

func (h *host) becomes(health string) {
	h.apps[0].Health = health
	h.apps[0].Services[0] = service("web", "running", map[string]string{doco.Healthy: "healthy", doco.Degraded: "unhealthy", doco.Progressing: "starting"}[health])
}

// pass looks every minute for a while.
func (h *host) pass(d time.Duration) {
	for end := h.clock.Add(d); h.clock.Before(end); h.clock = h.clock.Add(time.Minute) {
		h.Pass(ctx)
	}
}

func (h *host) says(t *testing.T, want string) {
	t.Helper()
	got := "nothing"
	a := h.apps[0]
	if c := h.Shown(a.Stack, a.Revision); c != nil {
		got = c.Status.Text + ": " + c.Text
	}
	if !strings.HasPrefix(got, want) {
		t.Fatalf("after %s it says %q, want %q", h.clock.Sub(now), got, want)
	}
}

func (h *host) told() int { return strings.Count(h.log.String(), "failed its checks") }

func TestADockerAppPassesOnceItWasWatched(t *testing.T) {
	h := newHost(t)
	h.pass(10 * time.Minute)
	h.says(t, "checking: watching for another")
	h.pass(8 * time.Minute)
	h.says(t, "checks passed")
	if c := h.Shown("testing-shop", "aaaaaaa"); len(c.Signals) != 2 || c.Signals[1].Name != "errors" || c.Signals[1].State != "ok" || c.Icon != "✓" {
		t.Errorf("check = %+v", c)
	}
	if len(h.scopes) == 0 || !strings.Contains(h.scopes[0], "service.name = 'shop' AND deployment.environment = 'testing'") {
		t.Errorf("asked for %q", h.scopes)
	}
	asked := len(h.scopes)
	h.pass(5 * time.Minute)
	if len(h.scopes) != asked || h.told() != 0 {
		t.Errorf("still asking after the verdict, or told of a failure: %s", h.log.String())
	}
	if h.Shown("testing-shop", "bbbbbbb") != nil || h.Shown("testing-blog", "aaaaaaa") != nil {
		t.Error("the result stands for another version or app")
	}
}

func TestADockerAppThatLogsErrorsFailsAndIsToldOnce(t *testing.T) {
	h := newHost(t)
	h.errors = 3
	h.pass(5 * time.Minute)
	h.says(t, "checks failed: 3 error log lines from shop")
	if h.told() != 1 || !strings.Contains(h.log.String(), `"level":"ERROR"`) || !strings.Contains(h.log.String(), "testing-shop") {
		t.Fatalf("log = %s", h.log.String())
	}
	again := h.clock
	h.apps[0].DeployedAt = &again
	h.pass(5 * time.Minute)
	if h.says(t, "checks failed"); h.told() != 1 {
		t.Errorf("the same version is told %d times", h.told())
	}
	h.apps = []doco.AppReport{shopStack("testing", "bbbbbbb", h.clock)}
	h.pass(5 * time.Minute)
	if h.says(t, "checks failed"); h.told() != 2 {
		t.Errorf("the next version is told %d times, want once more", h.told()-1)
	}
}

func TestADockerAppMayBeUnhealthyForAWhile(t *testing.T) {
	h := newHost(t)
	h.becomes(doco.Progressing)
	h.pass(2 * time.Minute)
	h.says(t, "checking: waiting: web is progressing")
	h.becomes(doco.Healthy)
	h.pass(3 * time.Minute)
	h.becomes(doco.Degraded)
	h.pass(8 * time.Minute)
	h.says(t, "checking")
	h.becomes(doco.Healthy)
	h.pass(12 * time.Minute)
	h.says(t, "checks passed")
}

func TestADockerAppThatStaysUnhealthyFails(t *testing.T) {
	h := newHost(t)
	h.pass(3 * time.Minute)
	h.becomes(doco.Degraded)
	h.pass(10 * time.Minute)
	h.says(t, "checking")
	h.pass(time.Minute)
	h.says(t, "checks failed: web failed: unhealthy")
}

func TestADockerAppThatCrashesInALoopFails(t *testing.T) {
	h := newHost(t)
	h.pass(3 * time.Minute)
	for range 6 {
		h.becomes(doco.Degraded)
		h.pass(time.Minute)
		h.becomes(doco.Healthy)
		h.pass(time.Minute)
	}
	h.says(t, "checks failed")

	h = newHost(t)
	h.pass(3 * time.Minute)
	for range 3 {
		h.becomes(doco.Degraded)
		h.pass(time.Minute)
		h.becomes(doco.Progressing)
		h.pass(3 * time.Minute)
	}
	h.says(t, "checks failed")
}

func TestADeploymentRetriedForEverStillGetsAVerdict(t *testing.T) {
	h := newHost(t)
	h.becomes(doco.Degraded)
	for range 5 {
		at := h.clock
		h.apps[0].DeployedAt = &at
		h.pass(3 * time.Minute)
		if h.told() == 1 {
			return
		}
	}
	h.says(t, "checks failed")
}

func TestADeploymentThatDidNotFinishIsNotAPass(t *testing.T) {
	h := newHost(t)
	ended := now.Add(20 * time.Second)
	h.apps[0].DeployedRun = nil
	h.apps[0].FailedRun = &doco.Run{CreatedAt: now.Add(-time.Minute), FinishedAt: &ended, Reason: "an image could not be pulled"}
	h.pass(11 * time.Minute)
	h.says(t, "checks failed: ")
	if c := h.Shown("testing-shop", "aaaaaaa"); !strings.Contains(c.Text, "the last deployment failed: an image could not be pulled") {
		t.Errorf("text = %q", c.Text)
	}

	h = newHost(t)
	before := now.Add(-time.Second)
	h.apps[0].FailedRun = &doco.Run{CreatedAt: now.Add(-time.Minute), FinishedAt: &before}
	h.apps[0].DeployedRun = nil
	h.pass(12 * time.Minute)
	h.says(t, "checking")
	h.apps[0].DeployedRun = &doco.Run{CreatedAt: now, FinishedAt: &ended}
	h.pass(6 * time.Minute)
	h.says(t, "checks passed")
}

func TestOnlyAVersionDeployedLatelyInThisEnvironmentIsWatched(t *testing.T) {
	for name, change := range map[string]func(*doco.AppReport){
		"long ago":                func(a *doco.AppReport) { at := now.Add(-checkStartWindow - time.Second); a.DeployedAt = &at },
		"at a time not known":     func(a *doco.AppReport) { a.DeployedAt = nil },
		"from a commit not known": func(a *doco.AppReport) { a.Revision = "" },
		"in production":           func(a *doco.AppReport) { a.Env = EnvProduction },
	} {
		h := newHost(t)
		change(&h.apps[0])
		h.pass(20 * time.Minute)
		if c := h.Shown(h.apps[0].Stack, h.apps[0].Revision); c != nil || len(h.scopes) != 0 {
			t.Errorf("%s: %+v, asked %d times", name, c, len(h.scopes))
		}
	}
}

func TestAnOldVersionThatComesBackDropsTheResultOfTheNewer(t *testing.T) {
	h := newHost(t)
	h.pass(18 * time.Minute)
	h.apps = []doco.AppReport{shopStack("testing", "0000000", now.Add(-48*time.Hour))}
	h.pass(time.Minute)
	h.says(t, "nothing")

	h = newHost(t)
	h.pass(3 * time.Minute)
	h.apps = []doco.AppReport{shopStack("testing", "0000000", now.Add(-48*time.Hour))}
	h.errors = 1
	h.pass(20 * time.Minute)
	if h.told() != 0 {
		t.Error("told of the errors of a version that runs no more")
	}
}

func TestAResultIsForgottenWithItsApp(t *testing.T) {
	h := newHost(t)
	h.pass(18 * time.Minute)
	h.apps = []doco.AppReport{}
	h.pass(time.Minute)
	if h.Shown("testing-shop", "aaaaaaa") != nil {
		t.Error("an app that is gone still has a result")
	}
}

func TestASilentDocoCDProvesNothing(t *testing.T) {
	for name, silent := range map[string]func(*host){
		"no answer":       func(h *host) { h.down = errors.New("down") },
		"no list of apps": func(h *host) { h.apps = nil },
	} {
		h := newHost(t)
		h.pass(3 * time.Minute)
		silent(h)
		h.pass(80 * time.Minute)
		c := h.Shown("testing-shop", "aaaaaaa")
		if c == nil || c.Status.Text != "can't be verified" || !strings.Contains(c.Text, "no containers") || h.told() != 0 {
			t.Errorf("%s: %+v", name, c)
		}
	}
}

func TestAnAppThatIsGoneForAMomentIsStillWatched(t *testing.T) {
	h := newHost(t)
	apps := h.apps
	h.pass(3 * time.Minute)
	h.apps = []doco.AppReport{}
	h.pass(3 * time.Minute)
	h.apps = apps
	h.pass(12 * time.Minute)
	h.says(t, "checks passed")
}

func TestACheckWaitsForTheFoldersFromGit(t *testing.T) {
	h := newHost(t)
	h.folderErr = errors.New("down")
	h.pass(95 * time.Minute)
	h.says(t, "checking")
	if len(h.scopes) != 0 {
		t.Error("checked without knowing the app's rules")
	}
	h.folderErr = nil
	h.pass(time.Minute)
	h.folderErr, h.folders = errors.New("down"), nil
	h.pass(18 * time.Minute)
	h.says(t, "checks passed")
}

func TestAnAppWithoutARuleCannotBeVerified(t *testing.T) {
	h := newHost(t)
	h.policy = `{"apps": {"apps/blog": {"slug": "blog"}}}`
	h.pass(30 * time.Minute)
	h.says(t, "can't be verified: no health mapping")
}

func TestChecksOutliveARestartAndShowInBothEnvironments(t *testing.T) {
	h := newHost(t)
	h.pass(10 * time.Minute)
	h.again()
	h.pass(8 * time.Minute)
	h.says(t, "checks passed")

	list, err := ConfigMaps{Core: h.kube}.List(ctx, "deck-testing")
	if err != nil || len(list) != 0 {
		t.Errorf("read as releases: %v, %v", list, err)
	}
	cm, err := h.kube.CoreV1().ConfigMaps("deck-testing").Get(ctx, "release-testing-docker-checks", metav1.GetOptions{})
	if err != nil || cm.Labels[RoleLabel] != RoleRelease {
		t.Fatalf("%v, %v: an installation may allow no other name or label", cm, err)
	}

	other := newHost(t)
	other.kube = h.kube
	other.again()
	other.Env, other.Namespace, other.PeerNamespace = EnvProduction, "deck", "deck-testing"
	other.pass(time.Minute)
	if c := other.Shown("testing-shop", "aaaaaaa"); c == nil || c.Status.Text != "checks passed" {
		t.Errorf("the other environment sees %+v", c)
	}
}

func TestACheckIsNotLostWhenItCannotBeSaved(t *testing.T) {
	h := newHost(t)
	h.pass(time.Minute)
	cm, err := h.kube.CoreV1().ConfigMaps("deck-testing").Get(ctx, "release-testing-docker-checks", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.kube.Tracker().Delete(corev1.SchemeGroupVersion.WithResource("configmaps"), cm.Namespace, cm.Name); err != nil {
		t.Fatal(err)
	}
	h.pass(18 * time.Minute)
	h.says(t, "checks passed")
	if !strings.Contains(h.log.String(), "not saved") {
		t.Error("nothing says that it was not saved")
	}
	h.again()
	h.pass(time.Minute)
	h.says(t, "checks passed")
}

func TestAFailedDeploymentOfTheNextVersionIsNotBlamedOnThisOne(t *testing.T) {
	h := newHost(t)
	h.pass(3 * time.Minute)
	ended := h.clock
	h.apps[0].FailedRun = &doco.Run{CreatedAt: ended, FinishedAt: &ended, Reason: "the next one could not be pulled"}
	h.pass(15 * time.Minute)
	if h.says(t, "checks passed"); h.told() != 0 {
		t.Errorf("told: %s", h.log.String())
	}

	h = newHost(t)
	h.apps[0].DeployedRun, h.apps[0].FailedRun = nil, &doco.Run{CreatedAt: ended, FinishedAt: &ended}
	h.pass(90 * time.Minute)
	if h.says(t, "can't be verified: doco-cd has not said"); h.told() != 0 {
		t.Errorf("told: %s", h.log.String())
	}
}

func TestAFailedDeploymentIsRememberedWhenItsRetryFailsToo(t *testing.T) {
	h := newHost(t)
	first, retry := now.Add(20*time.Second), now.Add(5*time.Minute)
	h.apps[0].DeployedRun = nil
	h.apps[0].FailedRun = &doco.Run{CreatedAt: now.Add(-time.Minute), FinishedAt: &first, Reason: "no image"}
	h.pass(5 * time.Minute)
	h.apps[0].FailedRun = &doco.Run{CreatedAt: retry, FinishedAt: &retry, Reason: "no image"}
	h.pass(6 * time.Minute)
	h.says(t, "checks failed: the last deployment failed: no image")
}

func TestTroubleNobodyWatchedDoesNotFailAnApp(t *testing.T) {
	for name, gap := range map[string]func(*host){
		"clusterdeck was away": func(h *host) { h.clock = h.clock.Add(30 * time.Minute); h.again() },
		"doco-cd was silent": func(h *host) {
			h.down = errors.New("down")
			h.pass(12 * time.Minute)
			h.down = nil
		},
	} {
		for _, after := range []string{doco.Healthy, doco.Progressing} {
			h := newHost(t)
			h.pass(time.Minute)
			h.becomes(doco.Progressing)
			h.pass(time.Minute)
			gap(h)
			h.becomes(after)
			h.pass(time.Minute)
			if h.says(t, "checking"); h.told() != 0 {
				t.Errorf("%s: told: %s", name, h.log.String())
			}
			h.becomes(doco.Healthy)
			h.pass(20 * time.Minute)
			h.says(t, "checks passed")
		}
	}
}

func TestAnAppThatRecoversJustInTimePasses(t *testing.T) {
	h := newHost(t)
	h.pass(3 * time.Minute)
	h.becomes(doco.Degraded)
	h.pass(9 * time.Minute)
	h.becomes(doco.Healthy)
	h.pass(2 * time.Minute)
	h.says(t, "checking")
	h.pass(15 * time.Minute)
	if h.says(t, "checks passed"); h.told() != 0 {
		t.Errorf("told: %s", h.log.String())
	}
}

func TestACopyGoesOnFromWhatAnotherWrote(t *testing.T) {
	h := newHost(t)
	h.pass(2 * time.Minute)
	store := StackConfigMap{Core: h.kube}
	saved, err := store.Load(ctx, "deck-testing", EnvTesting)
	if err != nil {
		t.Fatal(err)
	}
	failed := strings.Replace(saved.Raw, `"state":"verifying"`, `"state":"failed"`, 1)
	if failed == saved.Raw {
		t.Fatalf("no open check in %s", saved.Raw)
	}
	if _, err := store.Save(ctx, "deck-testing", EnvTesting, failed, saved); err != nil {
		t.Fatal(err)
	}
	conflicts := 1
	h.kube.PrependReactor("update", "configmaps", func(k8stesting.Action) (bool, runtime.Object, error) {
		conflicts--
		return conflicts == 0, nil, errors.New("conflict")
	})
	h.pass(5 * time.Minute)
	h.says(t, "checks failed")
}

func TestADeploymentDocoCDDoesNotSpeakForIsNotAPass(t *testing.T) {
	h := newHost(t)
	finished := h.apps[0].DeployedRun
	h.apps[0].DeployedRun = nil
	h.pass(18 * time.Minute)
	h.says(t, "checking: waiting: doco-cd has not said")
	h.apps[0].DeployedRun = finished
	h.pass(time.Minute)
	h.says(t, "checks passed")

	h = newHost(t)
	before := now.Add(-time.Second)
	h.apps[0].DeployedRun = &doco.Run{CreatedAt: before, FinishedAt: &before}
	h.pass(90 * time.Minute)
	if h.says(t, "can't be verified: doco-cd has not said"); h.told() != 0 {
		t.Errorf("told: %s", h.log.String())
	}

	h = newHost(t)
	failed := now.Add(20 * time.Second)
	h.apps[0].DeployedRun, h.apps[0].FailedRun = nil, &doco.Run{CreatedAt: now, FinishedAt: &failed}
	h.pass(5 * time.Minute)
	h.apps[0].FailedRun = nil
	h.pass(10 * time.Minute)
	h.says(t, "checks failed: the last deployment failed")
}

func TestTroubleLateInACheckMayLastAsLongAsEarlyTrouble(t *testing.T) {
	for _, health := range []string{doco.Progressing, doco.Degraded} {
		h := newHost(t)
		h.pass(5 * time.Minute)
		h.clock = now.Add(2 * time.Hour)
		h.becomes(health)
		h.pass(10 * time.Minute)
		h.says(t, "checking")
		h.pass(time.Minute)
		h.says(t, "checks failed: web failed")
	}
}

func TestAFailureStaysOnThePageWhileTheSameVersionIsTriedAgain(t *testing.T) {
	h := newHost(t)
	h.becomes(doco.Degraded)
	h.pass(11 * time.Minute)
	h.says(t, "checks failed")
	at := h.clock
	h.apps[0].DeployedAt = &at
	h.pass(5 * time.Minute)
	h.says(t, "checks failed")
	h.becomes(doco.Healthy)
	h.apps[0].DeployedRun = &doco.Run{CreatedAt: at, FinishedAt: &at}
	h.pass(20 * time.Minute)
	h.says(t, "checks passed")
}

func TestAnAppFirstSeenLateGetsTheSameTimeToComeBack(t *testing.T) {
	h := newHost(t)
	apps := h.apps
	h.clock = now.Add(50 * time.Minute)
	h.becomes(doco.Progressing)
	h.pass(time.Minute)
	h.apps = []doco.AppReport{}
	h.pass(5 * time.Minute)
	h.apps = apps
	h.says(t, "checking")
}

func TestChecksAreNotStartedAfreshWhenTheSavedOnesCannotBeRead(t *testing.T) {
	h := newHost(t)
	h.pass(18 * time.Minute)
	h.again()
	h.kube.PrependReactor("get", "configmaps", func(k8stesting.Action) (bool, runtime.Object, error) {
		return h.clock.Before(now.Add(20 * time.Minute)), nil, errors.New("down")
	})
	asked := len(h.scopes)
	h.pass(time.Minute)
	h.says(t, "nothing")
	h.pass(3 * time.Minute)
	if h.says(t, "checks passed"); len(h.scopes) != asked {
		t.Error("the version is checked twice")
	}
}

func TestACopyDoesNotOverwriteWhatItHasNotRead(t *testing.T) {
	h := newHost(t)
	h.pass(time.Minute)
	h.kube.PrependReactor("update", "configmaps", func(a k8stesting.Action) (bool, runtime.Object, error) {
		cm := a.(k8stesting.UpdateAction).GetObject().(*corev1.ConfigMap)
		if cm.ResourceVersion != "7" {
			return true, nil, errors.New("conflict")
		}
		return true, cm, nil
	})
	store := StackConfigMap{Core: h.kube}
	if _, err := store.Save(ctx, "deck-testing", EnvTesting, "[]", &SavedChecks{Version: "6"}); err == nil {
		t.Error("saved over a newer one")
	}
	if got, err := store.Save(ctx, "deck-testing", EnvTesting, "[]", &SavedChecks{Version: "7"}); err != nil || got.Version != "7" {
		t.Errorf("%+v, %v", got, err)
	}
}

func TestARetryThatSucceedsEndsTheTrouble(t *testing.T) {
	h := newHost(t)
	first, retry := now.Add(20*time.Second), now.Add(5*time.Minute)
	h.apps[0].DeployedRun = nil
	h.apps[0].FailedRun = &doco.Run{CreatedAt: now, FinishedAt: &first}
	h.pass(5 * time.Minute)
	h.apps[0].DeployedRun, h.apps[0].FailedRun = &doco.Run{CreatedAt: retry, FinishedAt: &retry}, nil
	h.pass(20 * time.Minute)
	h.says(t, "checks passed")
}

func TestACheckGoesOnWhileItCannotBeSaved(t *testing.T) {
	h := newHost(t)
	h.pass(time.Minute)
	h.kube.PrependReactor("update", "configmaps", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("down")
	})
	h.pass(18 * time.Minute)
	h.says(t, "checks passed")
}

func TestSilenceIsNoRecovery(t *testing.T) {
	h := newHost(t)
	h.becomes(doco.Degraded)
	h.pass(time.Minute)
	h.becomes(doco.Healthy)
	h.pass(time.Minute)
	h.down = errors.New("down")
	h.pass(3 * time.Minute)
	h.down = nil
	h.pass(time.Minute)
	h.says(t, "checking: waiting: the app is progressing")
}

func TestABrokenAppFailsAlsoWhenDocoCDWasSilentForAWhile(t *testing.T) {
	for at, silence := range map[time.Duration]time.Duration{
		2 * time.Minute:  9 * time.Minute,
		10 * time.Minute: time.Minute,
		time.Minute:      40 * time.Minute,
	} {
		h := newHost(t)
		h.becomes(doco.Degraded)
		h.pass(at)
		h.down = errors.New("down")
		h.pass(silence)
		h.says(t, "checking")
		h.down = nil
		h.pass(12 * time.Minute)
		if h.says(t, "checks failed: web failed: unhealthy"); h.told() != 1 {
			t.Errorf("silent after %s: told %d times", at, h.told())
		}
	}
}

func TestADeploymentMayFinishLongAfterItsContainersAreHealthy(t *testing.T) {
	h := newHost(t)
	h.apps[0].DeployedRun = nil
	h.pass(50 * time.Minute)
	h.says(t, "checking: waiting: doco-cd has not said")
	h.apps[0].DeployedRun = &doco.Run{CreatedAt: now, FinishedAt: &h.clock}
	h.pass(time.Minute)
	h.says(t, "checks passed")
}
