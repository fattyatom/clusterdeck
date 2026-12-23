package stack

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fattyatom/clusterdeck/internal/doco"
	"github.com/fattyatom/clusterdeck/internal/gitops"
	"github.com/fattyatom/clusterdeck/internal/kube"
	"github.com/fattyatom/clusterdeck/internal/rollback"
)

var (
	_ Reader = (*gitops.GitHub)(nil)
	_ Writer = (*gitops.GitHub)(nil)
	_ Writer = (*rollback.Client)(nil)
	_ Docker = (*doco.Client)(nil)

	ctx  = context.Background()
	from = gitops.Stacks{RepoURL: "https://github.com/acme/infra", Branch: "main", Config: ".doco-cd.testing.yml"}
)

type fakeGit struct {
	reads    int
	deployed string
	wrote    []gitops.StackRequest
	pr       gitops.PullRequest
	err      error
	writeErr error
	during   func()
	versions []gitops.StackVersion
	deadline time.Time
	limited  bool
}

func (f *fakeGit) StackNames(ctx context.Context, s gitops.Stacks) ([]string, error) {
	f.reads++
	f.deadline, f.limited = ctx.Deadline()
	if s != from {
		return nil, fmt.Errorf("asked for %+v", s)
	}
	return []string{"testing-shop"}, f.err
}

func (f *fakeGit) StackVersions(_ context.Context, _ gitops.Stacks, name, deployed string) ([]gitops.StackVersion, error) {
	f.deployed = deployed
	if f.versions != nil {
		return f.versions, f.err
	}
	return []gitops.StackVersion{{Revision: "3333333", Title: name}}, f.err
}

func (f *fakeGit) RollBackStack(_ context.Context, req gitops.StackRequest) (*gitops.PullRequest, error) {
	f.wrote = append(f.wrote, req)
	if f.during != nil {
		f.during()
	}
	return &f.pr, f.writeErr
}

type fakeDocker struct{ err error }

var taken = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

const backup = "2026-01-02T03:04:05Z/2026-01-02T03:05:00Z"

func (f fakeDocker) Backups(context.Context, string) ([]doco.Backup, error) {
	return []doco.Backup{{Start: taken, End: taken.Add(55 * time.Second)}}, f.err
}

func (f fakeDocker) Runs(context.Context) ([]doco.Run, error) { return nil, f.err }

func (f fakeDocker) App(context.Context, string) (*doco.App, error) {
	return &doco.App{Revision: "2222222"}, f.err
}

func newRollbacks() (*Rollbacks, *fakeGit) {
	git := &fakeGit{pr: gitops.PullRequest{Number: 9, URL: "https://github.com/acme/infra/pull/9"}}
	return &Rollbacks{From: from, Reader: git, Writer: git, Docker: fakeDocker{}}, git
}

func ask() Request { return Request{From: "3333333", To: "1111111", Confirm: "testing-shop"} }

func TestNamesAreReadOnceAMinute(t *testing.T) {
	r, git := newRollbacks()
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	r.Now = func() time.Time { return at }
	for _, step := range []struct {
		wait  time.Duration
		reads int
	}{{0, 1}, {59 * time.Second, 1}, {time.Second, 2}} {
		at = at.Add(step.wait)
		if names, err := r.Names(ctx); err != nil || len(names) != 1 || git.reads != step.reads {
			t.Errorf("after another %s: %v, %v, %d reads, want %d", step.wait, names, err, git.reads, step.reads)
		}
	}
	at = at.Add(time.Hour)
	git.err = errors.New("github: HTTP 502")
	if names, err := r.Names(ctx); err != nil || len(names) != 1 || git.reads != 3 {
		t.Errorf("git unreadable: %v, %v, want the last list", names, err)
	}
}

func TestAnUnreadableGitIsNotAskedOnEveryRefresh(t *testing.T) {
	r, git := newRollbacks()
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	r.Now = func() time.Time { return at }
	git.err = errors.New("github: HTTP 502")
	for range 3 {
		if _, err := r.Names(ctx); err == nil || git.reads != 1 {
			t.Fatalf("%v, %d reads, want the failure remembered", err, git.reads)
		}
	}
	at, git.err = at.Add(time.Minute), nil
	if names, err := r.Names(ctx); err != nil || len(names) != 1 {
		t.Fatalf("back again: %v, %v", names, err)
	}
	if at, ok := git.deadline, git.limited; !ok || time.Until(at) > namesWait {
		t.Fatalf("deadline %v, %v: a slow GitHub must not hold up the page", at, ok)
	}
}

func TestOneRollbackAtATime(t *testing.T) {
	r, git := newRollbacks()
	git.during = func() {
		git.during = nil
		if _, err := r.RollBack(ctx, "testing-shop", ask(), "you"); !errors.Is(err, kube.ErrInvalid) || !strings.Contains(err.Error(), "in a moment") {
			t.Errorf("meanwhile: %v", err)
		}
	}
	for range 2 {
		if _, err := r.RollBack(ctx, "testing-shop", ask(), "me"); err != nil {
			t.Fatal(err)
		}
	}
	if len(git.wrote) != 2 {
		t.Fatalf("wrote %v", git.wrote)
	}
}

func TestOnlyTheListedStacksAreOffered(t *testing.T) {
	r, git := newRollbacks()
	r.Only = []string{"testing-shop", "testing-gone"}
	if names, err := r.Names(ctx); err != nil || !slices.Equal(names, []string{"testing-shop"}) {
		t.Errorf("%v, %v, want what is both listed and in the file", names, err)
	}
	r, git = newRollbacks()
	r.Only = []string{"testing-blog"}
	if names, err := r.Names(ctx); err != nil || len(names) != 0 {
		t.Errorf("%v, %v, want nothing", names, err)
	}
	_, versions := r.Versions(ctx, "testing-shop")
	_, backups := r.Backups(ctx, "testing-shop")
	_, rollback := r.RollBack(ctx, "testing-shop", ask(), "me")
	for asked, err := range map[string]error{"versions": versions, "backups": backups, "a rollback": rollback} {
		if !errors.Is(err, kube.ErrInvalid) || !strings.Contains(err.Error(), "testing-shop") {
			t.Errorf("%s of a stack that is not listed: %v", asked, err)
		}
	}
	if len(git.wrote) != 0 {
		t.Errorf("wrote %+v", git.wrote)
	}
}

func TestVersionsKnowWhatRuns(t *testing.T) {
	r, git := newRollbacks()
	if v, err := r.Versions(ctx, "testing-shop"); err != nil || len(v) != 1 || git.deployed != "2222222" {
		t.Fatalf("%+v, %v, deployed %q", v, err, git.deployed)
	}
	r.Docker = fakeDocker{err: errors.New("down")}
	if v, err := r.Versions(ctx, "testing-shop"); err != nil || len(v) != 1 || git.deployed != "" {
		t.Fatalf("without doco-cd: %+v, %v, deployed %q", v, err, git.deployed)
	}
}

func TestARollbackIsConfirmedAndAsksForWhatWasSeen(t *testing.T) {
	r, git := newRollbacks()
	said, err := r.RollBack(ctx, "testing-shop", ask(), "me@example.com")
	if err != nil || !strings.HasPrefix(said, "Merged pull request #9") || !strings.Contains(said, "pull/9") {
		t.Fatalf("%q, %v", said, err)
	}
	if want := (gitops.StackRequest{Stacks: from, Name: "testing-shop", From: "3333333", To: "1111111", User: "me@example.com"}); len(git.wrote) != 1 || git.wrote[0] != want {
		t.Fatalf("wrote %+v, want %+v", git.wrote, want)
	}
}

func TestTheDataGoesBackToABackupOfTheList(t *testing.T) {
	r, git := newRollbacks()
	if list, err := r.Backups(ctx, "testing-shop"); err != nil || len(list) != 1 || list[0] != (Backup{ID: backup, At: taken}) {
		t.Fatalf("%+v, %v", list, err)
	}
	for _, to := range []string{"1111111", ""} {
		git.wrote = nil
		req := ask()
		req.To, req.Backup = to, backup
		if said, err := r.RollBack(ctx, "testing-shop", req, "me"); err != nil || strings.Contains(said, "within a day") {
			t.Fatalf("to %q: %q, %v", to, said, err)
		}
		if len(git.wrote) != 1 || git.wrote[0].Backup != backup || git.wrote[0].To != to {
			t.Errorf("wrote %+v", git.wrote)
		}
	}
	git.pr.Unmerged = "a review is required"
	req := ask()
	req.Backup = backup
	if said, err := r.RollBack(ctx, "testing-shop", req, "me"); err != nil || !strings.Contains(said, "within a day") {
		t.Errorf("left open: %q, %v, want it to say how long the request counts", said, err)
	}
}

func TestTheDataFromBeforeAnUpdateNeedsNoList(t *testing.T) {
	r, git := newRollbacks()
	r.Docker = fakeDocker{err: errors.New("down")}
	req := ask()
	req.Backup = gitops.BeforeUpdate
	if _, err := r.RollBack(ctx, "testing-shop", req, "me"); err != nil || len(git.wrote) != 1 || git.wrote[0].Backup != gitops.BeforeUpdate {
		t.Fatalf("%v, wrote %+v", err, git.wrote)
	}
}

func TestDataRollbacksThatAreRefused(t *testing.T) {
	r, git := newRollbacks()
	req := ask()
	req.Backup = "2026-01-01T03:04:05Z/2026-01-01T03:05:00Z"
	if _, err := r.RollBack(ctx, "testing-shop", req, "me"); !errors.Is(err, kube.ErrInvalid) || !strings.Contains(err.Error(), "look again") || len(git.wrote) != 0 {
		t.Errorf("a backup not on the list: %v, wrote %v", err, git.wrote)
	}
	req = ask()
	req.To = ""
	if _, err := r.RollBack(ctx, "testing-shop", req, "me"); !errors.Is(err, kube.ErrInvalid) || len(git.wrote) != 0 {
		t.Errorf("nothing chosen: %v, wrote %v", err, git.wrote)
	}
	if _, err := r.Backups(ctx, "production-shop"); !errors.Is(err, kube.ErrInvalid) {
		t.Errorf("backups of an app not on the list: %v", err)
	}
	r.Docker = fakeDocker{err: errors.New("down")}
	req.Backup = backup
	if _, err := r.RollBack(ctx, "testing-shop", req, "me"); err == nil || errors.Is(err, kube.ErrInvalid) || len(git.wrote) != 0 {
		t.Errorf("doco-cd down: %v, wrote %v", err, git.wrote)
	}
	if _, err := r.RollBack(ctx, "testing-shop", ask(), "me"); err != nil {
		t.Errorf("doco-cd down, without data: %v", err)
	}
}

func TestAPullRequestLeftOpenSaysSo(t *testing.T) {
	for want, change := range map[string]func(*gitops.PullRequest){
		"already takes this app back":             func(pr *gitops.PullRequest) { pr.Existing = true },
		"not merged: a review is required. Nothi": func(pr *gitops.PullRequest) { pr.Unmerged = "a review is required" },
	} {
		r, git := newRollbacks()
		change(&git.pr)
		if said, err := r.RollBack(ctx, "testing-shop", ask(), "me"); err != nil || !strings.Contains(said, want) || strings.HasPrefix(said, "Merged") {
			t.Errorf("%q, %v, want %q", said, err, want)
		}
	}
}

func TestRollbacksThatAreRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		stack, user string
		confirm     string
		want        error
	}{
		"nobody":                  {"testing-shop", "", "testing-shop", kube.ErrForbidden},
		"another word":            {"testing-shop", "me", "yes", kube.ErrInvalid},
		"no confirmation":         {"testing-shop", "me", "", kube.ErrInvalid},
		"an app not on the list":  {"production-shop", "me", "production-shop", kube.ErrInvalid},
		"an app that has no name": {"", "me", "", kube.ErrInvalid},
	} {
		r, git := newRollbacks()
		req := ask()
		req.Confirm = tc.confirm
		if _, err := r.RollBack(ctx, tc.stack, req, tc.user); !errors.Is(err, tc.want) || len(git.wrote) != 0 {
			t.Errorf("%s: %v, wrote %v", name, err, git.wrote)
		}
	}
	r, _ := newRollbacks()
	if _, err := r.Versions(ctx, "production-shop"); !errors.Is(err, kube.ErrInvalid) {
		t.Errorf("versions of an app not on the list: %v", err)
	}
}

func TestARefusalIsTheUsersAndAFailureIsNot(t *testing.T) {
	r, git := newRollbacks()
	git.writeErr = fmt.Errorf("%w: git has a newer change", gitops.ErrInvalid)
	if _, err := r.RollBack(ctx, "testing-shop", ask(), "me"); !errors.Is(err, kube.ErrInvalid) || !strings.Contains(err.Error(), "newer change") {
		t.Errorf("refused: %v", err)
	}
	git.writeErr = errors.New("github: HTTP 502")
	if _, err := r.RollBack(ctx, "testing-shop", ask(), "me"); err == nil || errors.Is(err, kube.ErrInvalid) {
		t.Errorf("failed: %v", err)
	}
}
