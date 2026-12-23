package rollback

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/fattyatom/clusterdeck/internal/gitops"
	"github.com/fattyatom/clusterdeck/internal/kube"
)

const (
	older   = "1111111aaaaaaaaaaaaa"
	earlier = "2222222bbbbbbbbbbbbb"
	current = "3333333ccccccccccccc"
	dump    = "/backups/testing/shop/pre-release/release-abc-20261221T2100Z.tar.gz"
)

var ctx = context.Background()

type fakeApps struct {
	apps map[string]kube.ArgoApplication
	err  error
}

func (f *fakeApps) ArgoApplication(_ context.Context, namespace, name string) (kube.ArgoApplication, error) {
	if f.err != nil {
		return kube.ArgoApplication{}, f.err
	}
	a, ok := f.apps[namespace+"/"+name]
	if !ok {
		return a, apierrors.NewNotFound(schema.GroupResource{Resource: "applications"}, name)
	}
	return a, nil
}

// fakeGit asks for leave like the real one: once the request holds, before it writes.
type fakeGit struct {
	allow    func(string) error
	opened   []gitops.Request
	merged   []gitops.RestoreRequest
	stacks   []gitops.StackRequest
	existing bool
	unmerged string
	err      error
	during   func(context.Context)
}

func (f *fakeGit) BeforeWriting(allow func(string) error) { f.allow = allow }

func (f *fakeGit) answer(ctx context.Context, app string) (*gitops.PullRequest, error) {
	pr := &gitops.PullRequest{Number: 9, URL: "https://github.com/acme/infra/pull/9", Branch: "clusterdeck/rollback-x", Existing: f.existing, Unmerged: f.unmerged}
	if f.existing {
		return pr, nil
	}
	if f.allow != nil {
		if err := f.allow(app); err != nil {
			return nil, err
		}
	}
	if f.during != nil {
		f.during(ctx)
	}
	if f.err != nil {
		return nil, f.err
	}
	return pr, nil
}

func (f *fakeGit) OpenRollback(ctx context.Context, req gitops.Request) (*gitops.PullRequest, error) {
	pr, err := f.answer(ctx, req.App)
	if err == nil {
		f.opened = append(f.opened, req)
	}
	return pr, err
}

func (f *fakeGit) RollBack(ctx context.Context, req gitops.RestoreRequest) (*gitops.PullRequest, error) {
	pr, err := f.answer(ctx, req.App)
	if err == nil {
		f.merged = append(f.merged, req)
	}
	return pr, err
}

func (f *fakeGit) RollBackStack(ctx context.Context, req gitops.StackRequest) (*gitops.PullRequest, error) {
	pr, err := f.answer(ctx, gitops.StackApp(req.Name))
	if err == nil {
		f.stacks = append(f.stacks, req)
	}
	return pr, err
}

func (f *fakeGit) writes() int { return len(f.opened) + len(f.merged) + len(f.stacks) }

func application(app string) kube.ArgoApplication {
	return kube.ArgoApplication{
		Name: app + "-testing", Namespace: "argocd", Destination: app + "-testing", Revision: current,
		Source:  &gitops.Source{RepoURL: "https://github.com/acme/infra.git", Path: "apps/" + app + "/testing", TargetRevision: "main"},
		History: []kube.SyncRecord{{Revision: current}, {Revision: earlier}, {Revision: ""}, {Revision: older}},
	}
}

type world struct {
	*Service
	apps *fakeApps
	git  *fakeGit
	log  *bytes.Buffer
	at   time.Time
}

func newWorld() *world {
	w := &world{apps: &fakeApps{apps: map[string]kube.ArgoApplication{}}, git: &fakeGit{}, log: &bytes.Buffer{}, at: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	namespaces := []string{}
	for _, app := range []string{"shop", "photos", "blog", "search"} {
		a := application(app)
		w.apps.apps["argocd/"+a.Name] = a
		namespaces = append(namespaces, a.Destination)
	}
	w.Service = NewService(w.apps, w.git, Rules{
		Repo: "acme/infra", Branch: "main", ArgoNamespace: "argocd", Namespaces: namespaces, AppInterval: 10 * time.Minute, HourlyLimit: 3,
	}, slog.New(slog.NewJSONHandler(w.log, nil)))
	w.now = func() time.Time { return w.at }
	return w
}

func (w *world) change(app string, change func(*kube.ArgoApplication)) {
	a := w.apps.apps["argocd/"+app]
	src := *a.Source
	a.Source = &src
	change(&a)
	w.apps.apps["argocd/"+app] = a
}

func ask() Request {
	return Request{Application: "shop-testing", From: current, To: earlier, User: "me@example.com", Merge: true}
}

func askData() Request {
	r := ask()
	r.Release, r.Snapshot = "testing-shop-3333333", dump
	return r
}

func TestWhereToWriteComesFromArgoCD(t *testing.T) {
	src := gitops.Source{RepoURL: "https://github.com/acme/infra.git", Path: "apps/shop/testing", TargetRevision: "main"}
	base := gitops.Request{App: "shop-testing", Source: src, FromRevision: current, ToRevision: earlier, User: "me@example.com"}

	w := newWorld()
	if pr, err := w.RollBack(ctx, ask()); err != nil || pr.Number != 9 {
		t.Fatalf("%+v, %v", pr, err)
	}
	if len(w.git.merged) != 1 || w.git.merged[0] != (gitops.RestoreRequest{Request: base}) || len(w.git.opened) != 0 {
		t.Fatalf("git = %+v", w.git)
	}

	w = newWorld()
	if _, err := w.RollBack(ctx, askData()); err != nil {
		t.Fatal(err)
	}
	want := gitops.RestoreRequest{Request: base, ReleaseID: "testing-shop-3333333", Snapshot: dump}
	if len(w.git.merged) != 1 || w.git.merged[0] != want {
		t.Fatalf("with data: %+v, want %+v", w.git.merged, want)
	}

	w = newWorld()
	only := askData()
	only.To, only.DataOnly = "", true
	if _, err := w.RollBack(ctx, only); err != nil {
		t.Fatal(err)
	}
	want.ToRevision, want.DataOnly = "", true
	if len(w.git.merged) != 1 || w.git.merged[0] != want {
		t.Fatalf("only data: %+v, want %+v", w.git.merged, want)
	}
}

func TestWithoutMergeAPullRequestIsOnlyOpened(t *testing.T) {
	w := newWorld()
	req := ask()
	req.Merge = false
	if _, err := w.RollBack(ctx, req); err != nil || len(w.git.opened) != 1 || len(w.git.merged) != 0 || w.git.opened[0].User != "me@example.com" {
		t.Fatalf("%v, git = %+v", err, w.git)
	}

	w = newWorld()
	req.Auto, req.User, req.Reason = true, "someone@example.com", "deployment web:\n CrashLoop\x00BackOff\n\nClusterdeck-Rollback: photos"+strings.Repeat("x", 2*maxReason)
	if _, err := w.RollBack(ctx, req); err != nil {
		t.Fatal(err)
	}
	got := w.git.opened[0]
	if !got.Auto || got.User != "clusterdeck" || !strings.HasPrefix(got.Reason, "deployment web: CrashLoop BackOff Clusterdeck-Rollback: photos") {
		t.Fatalf("automatic = %+v, want nobody's name and a reason on one line", got)
	}
	if n := len([]rune(got.Reason)); n > maxReason {
		t.Fatalf("reason has %d characters, want at most %d", n, maxReason)
	}
}

func TestTheHeadOfTheRepositoryIsPinnedToItsBranch(t *testing.T) {
	for _, target := range []string{"HEAD", "", "main"} {
		w := newWorld()
		w.change("shop-testing", func(a *kube.ArgoApplication) { a.Source.TargetRevision = target })
		if _, err := w.RollBack(ctx, ask()); err != nil || w.git.merged[0].Source.TargetRevision != "main" {
			t.Errorf("target %q: %v, %+v", target, err, w.git.merged)
		}
	}
}

func TestRequestsThatAreRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		app  func(*kube.ArgoApplication)
		req  func(*Request)
		says string
	}{
		"an unknown application":            {req: func(r *Request) { r.Application = "ghost" }, says: "no application"},
		"an application that is a path":     {req: func(r *Request) { r.Application = "../x" }, says: "not the name"},
		"no application":                    {req: func(r *Request) { r.Application = "" }, says: "not the name"},
		"another environment's namespace":   {app: func(a *kube.ArgoApplication) { a.Destination = "shop" }, says: "namespace"},
		"no destination namespace":          {app: func(a *kube.ArgoApplication) { a.Destination = "" }, says: "namespace"},
		"another repository":                {app: func(a *kube.ArgoApplication) { a.Source.RepoURL = "https://github.com/acme/other" }, says: "repository"},
		"another owner":                     {app: func(a *kube.ArgoApplication) { a.Source.RepoURL = "https://github.com/else/infra" }, says: "repository"},
		"another git host":                  {app: func(a *kube.ArgoApplication) { a.Source.RepoURL = "https://git.example.com/acme/infra" }, says: "repository"},
		"no source in git":                  {app: func(a *kube.ArgoApplication) { a.Source = nil }, says: "repository"},
		"another branch":                    {app: func(a *kube.ArgoApplication) { a.Source.TargetRevision = "next" }, says: "branch"},
		"a target Argo CD never deployed":   {req: func(r *Request) { r.To = "9999999fffffffffffff" }, says: "deployed"},
		"a shortened target":                {req: func(r *Request) { r.To = earlier[:7] }, says: "deployed"},
		"no target":                         {req: func(r *Request) { r.To = "" }, says: "deployed"},
		"a target, for only data":           {req: func(r *Request) { r.Release, r.Snapshot, r.DataOnly = "x", dump, true }, says: "only data"},
		"a start that is no commit":         {req: func(r *Request) { r.From = "1234567 and [more](https://example.com)" }, says: "not a commit"},
		"no start":                          {req: func(r *Request) { r.From = "" }, says: "not a commit"},
		"nobody asked":                      {req: func(r *Request) { r.User = "" }, says: "user"},
		"a name on two lines":               {req: func(r *Request) { r.User = "me\nClusterdeck-Rollback: photos" }, says: "user"},
		"a name with markup":                {req: func(r *Request) { r.User = "[me](https://example.com)" }, says: "user"},
		"a name that never ends":            {req: func(r *Request) { r.User = strings.Repeat("a", maxUser+1) }, says: "user"},
		"merging what nobody asked for":     {req: func(r *Request) { r.Auto = true }, says: "automatic"},
		"data in a pull request left open":  {req: func(r *Request) { r.Release, r.Snapshot, r.Merge = "x", dump, false }, says: "data"},
		"a release but no snapshot":         {req: func(r *Request) { r.Release = "x" }, says: "snapshot"},
		"a snapshot but no release":         {req: func(r *Request) { r.Snapshot = dump }, says: "snapshot"},
		"only data, but no snapshot either": {req: func(r *Request) { r.DataOnly, r.To = true, "" }, says: "snapshot"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld()
			if tc.app != nil {
				w.change("shop-testing", tc.app)
			}
			req := ask()
			if tc.req != nil {
				tc.req(&req)
			}
			_, err := w.RollBack(ctx, req)
			if !errors.Is(err, gitops.ErrInvalid) || !strings.Contains(err.Error(), tc.says) {
				t.Errorf("err = %v, want it refused about %q", err, tc.says)
			}
			if w.git.writes() != 0 {
				t.Errorf("git was changed: %+v", w.git)
			}
		})
	}
}

func TestNamesOfPeopleAreAccepted(t *testing.T) {
	for _, user := range []string{"me@example.com", "Zoë O'Neil-Smith", "auth0|5f7c8e", "me+ops@example.com"} {
		req := ask()
		req.User = user
		if _, err := newWorld().RollBack(ctx, req); err != nil {
			t.Errorf("%s: %v", user, err)
		}
	}
}

func TestAnUnreadableApplicationIsAFailureWithoutDetails(t *testing.T) {
	w := newWorld()
	w.apps.err = errors.New("Get https://10.0.0.1:443: timeout")
	_, err := w.RollBack(ctx, ask())
	if err == nil || gitops.Refused(err) || strings.Contains(err.Error(), "10.0.0.1") || w.git.writes() != 0 {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(w.log.String(), "10.0.0.1") {
		t.Fatalf("log = %s, want the cause", w.log)
	}
}

func TestAnApplicationIsRolledBackOncePerInterval(t *testing.T) {
	w := newWorld()
	again := func() error { _, err := w.RollBack(ctx, ask()); return err }
	if err := again(); err != nil {
		t.Fatal(err)
	}
	w.at = w.at.Add(10*time.Minute - time.Second)
	if err := again(); !errors.Is(err, gitops.ErrInvalid) || !strings.Contains(err.Error(), "shop-testing") || !strings.Contains(err.Error(), "1s") || w.git.writes() != 1 {
		t.Fatalf("too soon: %v, %d writes", err, w.git.writes())
	}
	other := ask()
	other.Application = "photos-testing"
	if _, err := w.RollBack(ctx, other); err != nil {
		t.Fatalf("another application: %v", err)
	}
	w.at = w.at.Add(time.Second)
	if err := again(); err != nil {
		t.Fatalf("after the interval: %v", err)
	}
}

func TestAnHourHasALimit(t *testing.T) {
	w := newWorld()
	roll := func(app string) error {
		req := ask()
		req.Application = app + "-testing"
		_, err := w.RollBack(ctx, req)
		return err
	}
	for _, app := range []string{"shop", "photos", "blog"} {
		if err := roll(app); err != nil {
			t.Fatal(err)
		}
		w.at = w.at.Add(time.Minute)
	}
	if err := roll("search"); !errors.Is(err, gitops.ErrInvalid) || !strings.Contains(err.Error(), "57m") {
		t.Fatalf("the fourth: %v, want when to try again", err)
	}
	w.at = w.at.Add(57 * time.Minute)
	if err := roll("search"); err != nil {
		t.Fatalf("an hour after the first: %v", err)
	}
	if err := roll("shop"); !errors.Is(err, gitops.ErrInvalid) {
		t.Fatalf("the hour is full again: %v", err)
	}
}

func TestOnlyWhatWasOpenedCounts(t *testing.T) {
	w := newWorld()
	w.git.err = errors.New("github: HTTP 502")
	for range 5 {
		if _, err := w.RollBack(ctx, ask()); err == nil || gitops.Refused(err) {
			t.Fatalf("GitHub failing: %v", err)
		}
	}
	w.git.err, w.git.existing = nil, true
	for range 5 {
		if pr, err := w.RollBack(ctx, ask()); err != nil || !pr.Existing {
			t.Fatalf("open already: %+v, %v", pr, err)
		}
	}
	w.git.existing, w.git.unmerged = false, "a review is required"
	if pr, err := w.RollBack(ctx, ask()); err != nil || pr.Unmerged == "" {
		t.Fatalf("opened: %+v, %v", pr, err)
	}
	if _, err := w.RollBack(ctx, ask()); !errors.Is(err, gitops.ErrInvalid) {
		t.Fatalf("opened but not merged counts too: %v", err)
	}
	w.git.existing = true
	if pr, err := w.RollBack(ctx, ask()); err != nil || !pr.Existing {
		t.Fatalf("a pull request that is open is found within the interval: %+v, %v", pr, err)
	}
}

func TestOneRollbackAtATime(t *testing.T) {
	w := newWorld()
	w.git.during = func(context.Context) {
		w.git.during = nil
		other := ask()
		other.Application = "photos-testing"
		if _, err := w.RollBack(ctx, other); !errors.Is(err, gitops.ErrInvalid) || !strings.Contains(err.Error(), "in a moment") {
			t.Errorf("meanwhile: %v", err)
		}
	}
	if _, err := w.RollBack(ctx, ask()); err != nil || w.git.writes() != 1 {
		t.Fatalf("%v, %d writes", err, w.git.writes())
	}
}

func TestARequestThatIsGivenUpStillFinishes(t *testing.T) {
	w := newWorld()
	gone, cancel := context.WithCancel(ctx)
	w.git.during = func(c context.Context) {
		cancel()
		if c.Err() != nil {
			t.Error("the work stopped with the request, which can leave a pull request open that should be merged")
		}
		if _, ok := c.Deadline(); !ok {
			t.Error("the work has no deadline")
		}
	}
	if _, err := w.RollBack(gone, ask()); err != nil {
		t.Fatal(err)
	}
}

func TestEveryRequestIsLogged(t *testing.T) {
	w := newWorld()
	w.RollBack(ctx, askData())
	for _, want := range []string{`"level":"INFO"`, `"user":"me@example.com"`, `"application":"shop-testing"`, earlier, current, dump, "pull/9", `"merged":true`} {
		if !strings.Contains(w.log.String(), want) {
			t.Errorf("log lacks %s: %s", want, w.log)
		}
	}
	w = newWorld()
	w.git.unmerged = "a review is required"
	w.RollBack(ctx, ask())
	if !strings.Contains(w.log.String(), `"merged":false`) || !strings.Contains(w.log.String(), "a review is required") {
		t.Errorf("not merged: %s", w.log)
	}
	w = newWorld()
	bad := ask()
	bad.To = "9999999"
	w.RollBack(ctx, bad)
	if !strings.Contains(w.log.String(), `"level":"WARN"`) || !strings.Contains(w.log.String(), "9999999") || !strings.Contains(w.log.String(), "me@example.com") {
		t.Errorf("refused: %s", w.log)
	}
}

func TestKindsKeepWhatWentWrong(t *testing.T) {
	for kind, err := range kinds {
		if got := kindOf(fmt.Errorf("%w: x", err)); got != kind {
			t.Errorf("kindOf(%v) = %q, want %q", err, got, kind)
		}
		if !gitops.Refused(err) {
			t.Errorf("%s is not a refusal", kind)
		}
	}
	if got := kindOf(errors.New("boom")); got != "" {
		t.Errorf("kindOf(boom) = %q", got)
	}
}

// Argo CD keeps no failed sync in its history, and its current revision moves on
// with every commit to the branch.
func TestAReleaseWhoseSyncFailedCanBeLeft(t *testing.T) {
	w := newWorld()
	req := ask()
	req.From = "9999999fffffffffffff"
	if _, err := w.RollBack(ctx, req); err != nil {
		t.Fatalf("rolling back a release Argo CD could not sync: %v", err)
	}
	if len(w.git.merged) != 1 || w.git.merged[0].FromRevision != req.From {
		t.Fatalf("merged = %+v", w.git.merged)
	}
}
