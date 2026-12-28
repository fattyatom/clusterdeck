package stack

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fattyatom/clusterdeck/internal/doco"
	"github.com/fattyatom/clusterdeck/internal/gitops"
)

const (
	oldRepo, newRepo = "aaaaaaa", "bbbbbbb"
	oldVersion       = "1111111"
	newVersion       = "3333333"
)

// deck is a Docker host and its repository. Commit aaaaaaa of the repository
// holds version 1111111 of the app, and bbbbbbb holds 3333333.
type deck struct {
	*Watcher
	at       time.Time
	app      doco.App
	down     error
	versions []gitops.StackVersion
	runs     map[string]string
	passes   []doco.Run
	passErr  error
	gitErr   error
	reads    int
	wrote    []gitops.StackRequest
	pr       gitops.PullRequest
	writeErr error
	log      bytes.Buffer
}

func (d *deck) App(context.Context, string) (*doco.App, error) { a := d.app; return &a, d.down }

func (d *deck) Backups(context.Context, string) ([]doco.Backup, error) { return nil, d.down }

func (d *deck) Runs(context.Context) ([]doco.Run, error) { return d.passes, d.passErr }

func (d *deck) StackNames(context.Context, gitops.Stacks) ([]string, error) {
	return []string{"testing-shop", "testing-blog"}, nil
}

func (d *deck) StackVersions(_ context.Context, _ gitops.Stacks, _, deployed string) ([]gitops.StackVersion, error) {
	d.reads++
	out := append([]gitops.StackVersion{}, d.versions...)
	for i := range out {
		out[i].Running = out[i].Revision == d.runs[deployed]
	}
	return out, d.gitErr
}

func (d *deck) RollBackStack(_ context.Context, req gitops.StackRequest) (*gitops.PullRequest, error) {
	d.wrote = append(d.wrote, req)
	pr := d.pr
	return &pr, d.writeErr
}

func newDeck() *deck {
	d := &deck{
		at:   time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC),
		app:  doco.App{Revision: oldRepo, Health: doco.Healthy},
		runs: map[string]string{oldRepo: oldVersion, newRepo: newVersion},
		pr:   gitops.PullRequest{Number: 9, URL: "https://github.com/acme/infra/pull/9"},
	}
	d.versions = []gitops.StackVersion{{Revision: newVersion, Title: "shop: 2.1.0"}, {Revision: "2222222", Title: "shop: broken"}, {Revision: oldVersion, Title: "shop: 2.0.0"}}
	d.Watcher = &Watcher{
		Rollbacks: &Rollbacks{From: from, Reader: d, Writer: d, Docker: d, Now: func() time.Time { return d.at }},
		Stacks:    []string{"testing-shop"}, Logger: slog.New(slog.NewTextHandler(&d.log, nil)),
	}
	return d
}

// watch looks every 30 seconds for a while, both ends included.
func (d *deck) watch(span time.Duration) {
	d.Pass(ctx)
	for end := d.at.Add(span); d.at.Before(end); {
		d.at = d.at.Add(30 * time.Second)
		d.Pass(ctx)
	}
}

// release deploys the new version, merged a minute ago, in some health.
func (d *deck) release(health string) {
	d.app = doco.App{Revision: newRepo, Health: health}
	d.versions[0].At = d.at.Add(-time.Minute)
}

func (d *deck) note() string {
	if n := d.Notes()["testing-shop"]; n != nil {
		return n.Text
	}
	return ""
}

func TestADockerAppThatBreaksAfterAChangeGoesBackToWhatRan(t *testing.T) {
	d := newDeck()
	d.watch(settled)
	d.release(doco.Degraded)
	d.watch(broken - 30*time.Second)
	if len(d.wrote) != 0 || d.reads != 0 {
		t.Fatalf("too soon: %+v, %d reads of git", d.wrote, d.reads)
	}
	d.watch(time.Hour)
	want := gitops.StackRequest{Stacks: from, Name: "testing-shop", From: newVersion, To: oldVersion, User: "clusterdeck", Auto: true, Reason: "unhealthy for 10 minutes since it was deployed at bbbbbbb"}
	if len(d.wrote) != 1 || d.wrote[0] != want {
		t.Fatalf("wrote %+v, want %+v once", d.wrote, want)
	}
	if !strings.Contains(d.note(), "Merged pull request #9") || !strings.Contains(d.log.String(), "pull/9") {
		t.Fatalf("note = %q, log = %s", d.note(), &d.log)
	}
}

func TestACrashLoopIsAFailureAllTheSame(t *testing.T) {
	d := newDeck()
	d.watch(settled)
	d.release(doco.Degraded)
	for i := range 24 {
		d.app.Health = []string{doco.Degraded, doco.Progressing, doco.Healthy, doco.Degraded}[i%4]
		d.watch(0)
		d.at = d.at.Add(30 * time.Second)
	}
	if len(d.wrote) != 1 {
		t.Fatalf("wrote %+v; an app that is up for seconds at a time does not run", d.wrote)
	}
}

func TestDockerAppsThatAreLeftAlone(t *testing.T) {
	for name, run := range map[string]func(*deck){
		"one that recovers": func(d *deck) {
			d.release(doco.Degraded)
			d.watch(broken - time.Minute)
			d.app.Health = doco.Healthy
			d.watch(recovered)
			d.app.Health = doco.Degraded
			d.watch(broken - time.Minute)
		},
		"one that is still starting": func(d *deck) { d.release(doco.Progressing); d.watch(30 * time.Minute) },
		"one that breaks without a change": func(d *deck) {
			d.app.Health = doco.Degraded
			d.watch(time.Hour)
		},
		"one that ran well on the new version first": func(d *deck) {
			d.release(doco.Healthy)
			d.watch(settled)
			d.app.Health = doco.Degraded
			d.watch(time.Hour)
		},
		"one whose change is long ago": func(d *deck) {
			d.release(doco.Degraded)
			d.versions[0].At = d.at.Add(-blame)
			d.watch(time.Hour)
		},
		"one doco-cd does not answer for": func(d *deck) {
			d.release(doco.Degraded)
			for range 10 {
				d.down = nil
				d.watch(broken - time.Minute)
				d.down = errors.New("down")
				d.watch(0)
			}
		},
		"one that is not listed": func(d *deck) { d.Stacks = nil; d.release(doco.Degraded); d.watch(time.Hour) },
	} {
		d := newDeck()
		d.watch(settled)
		run(d)
		if len(d.wrote) != 0 || d.note() != "" {
			t.Errorf("%s: wrote %+v, note %q", name, d.wrote, d.note())
		}
	}
}

func TestAWatcherThatSeesNothingSaysSo(t *testing.T) {
	d := newDeck()
	d.watch(time.Minute)
	d.down = errors.New("no answer")
	d.watch(broken - 30*time.Second)
	if d.log.Len() != 0 {
		t.Fatalf("too soon: %s", &d.log)
	}
	d.watch(time.Hour)
	if got := d.log.String(); strings.Count(got, "level=ERROR") != 1 || !strings.Contains(got, "testing-shop") || !strings.Contains(got, "no answer") {
		t.Fatalf("log = %s, want one error with the app and the reason", got)
	}
	d.down = nil
	d.watch(time.Minute)
	d.log.Reset()
	d.down = errors.New("no answer")
	d.watch(broken)
	if got := d.log.String(); strings.Count(got, "level=ERROR") != 1 {
		t.Fatalf("log = %s, want an error for the next time too", got)
	}
}

func TestDockerAppsThatAreHeldForAPerson(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*deck)
		says   string
	}{
		"a rollback itself": {func(d *deck) { d.versions[0].Title = "Roll back docker/testing-shop to 1111111 (#8)" }, "24 hours"},
		"rolled back that day": {func(d *deck) {
			d.versions[1].Title, d.versions[1].At = "Roll back docker/testing-shop to 1111111 (#8)", d.at.Add(-23*time.Hour)
		}, "24 hours"},
		"git is ahead of what runs":    {func(d *deck) { d.runs[newRepo] = "2222222" }, "newer change"},
		"what ran is no longer listed": {func(d *deck) { d.runs[oldRepo] = "0000000" }, "not among"},
		"what ran cannot be put back":  {func(d *deck) { d.versions[2].Blocked = "in another folder then" }, "in another folder then"},
		"the service refuses":          {func(d *deck) { d.writeErr = fmt.Errorf("%w: not allowed for docker/testing-shop", gitops.ErrInvalid) }, "not allowed"},
		"git cannot be read":           {func(d *deck) { d.gitErr = errors.New("github: HTTP 502 at 10.0.0.1") }, "could not be read"},
		"the service fails":            {func(d *deck) { d.writeErr = errors.New("dial 10.0.0.1") }, "failed"},
	} {
		d := newDeck()
		d.watch(settled)
		d.release(doco.Degraded)
		tc.change(d)
		d.watch(broken)
		if len(d.wrote) != 0 && d.writeErr == nil || !strings.Contains(d.note(), tc.says) || strings.Contains(d.note(), "10.0.0.1") {
			t.Errorf("%s: wrote %+v, note %q, want it to say %q", name, d.wrote, d.note(), tc.says)
		}
		tried := d.reads
		d.watch(retry - 30*time.Second)
		if d.reads != tried {
			t.Errorf("%s: asked git again at once", name)
		}
	}
	d := newDeck()
	d.release(doco.Degraded)
	d.watch(broken)
	if len(d.wrote) != 0 || !strings.Contains(d.note(), "since clusterdeck started") {
		t.Errorf("never seen well: wrote %+v, note %q", d.wrote, d.note())
	}
	d = newDeck()
	d.watch(settled)
	d.release(doco.Degraded)
	d.versions[1].Title, d.versions[1].At = "Roll back docker/testing-shop to 1111111 (#8)", d.at.Add(-once)
	d.watch(broken)
	if len(d.wrote) != 1 {
		t.Errorf("rolled back a day before: note %q", d.note())
	}
}

func TestAHeldDockerAppIsTriedAgain(t *testing.T) {
	d := newDeck()
	d.watch(settled)
	d.release(doco.Degraded)
	d.gitErr = errors.New("github: HTTP 502")
	d.watch(broken)
	d.gitErr = nil
	d.watch(retry)
	if len(d.wrote) != 1 || !strings.Contains(d.note(), "Merged") {
		t.Fatalf("wrote %+v, note %q", d.wrote, d.note())
	}
}

func TestADockerRollbackThatNeedsALookIsNotAskedForAgain(t *testing.T) {
	d := newDeck()
	d.pr.Unmerged = "it needs a look first: its entry changed"
	d.watch(settled)
	d.release(doco.Degraded)
	d.watch(broken + 30*time.Minute)
	if len(d.wrote) != 1 || !strings.Contains(d.note(), "not merged: it needs a look first") {
		t.Fatalf("wrote %+v, note %q", d.wrote, d.note())
	}
}

func TestTheWatcherWaitsForAPersonsRollback(t *testing.T) {
	d := newDeck()
	d.watch(settled)
	d.release(doco.Degraded)
	d.acting.Lock()
	d.watch(broken)
	d.acting.Unlock()
	if len(d.wrote) != 0 {
		t.Fatalf("wrote %+v", d.wrote)
	}
	d.watch(30 * time.Second)
	if len(d.wrote) != 1 {
		t.Fatal("not tried once the other was done")
	}
}

func TestEveryWatchedAppIsNamed(t *testing.T) {
	d := newDeck()
	if n, ok := d.Notes()["testing-shop"]; !ok || n != nil || len(d.Notes()) != 1 {
		t.Fatalf("notes = %+v", d.Notes())
	}
}

// unchanged merges 2222222 an hour before the app was first seen. doco-cd ran it
// without a new container, so the app still names the commit before it, which
// cannot be put back.
func unchanged(d *deck) {
	d.versions[2].Blocked = "there is no deployment file at 1111111"
	d.versions[2].At, d.versions[1].At = d.at.Add(-24*time.Hour), d.at.Add(-time.Hour)
	d.pass(-51*time.Minute, -50*time.Minute)
}

// pass makes doco-cd's only run one between two times from now.
func (d *deck) pass(created, finished time.Duration) {
	end := d.at.Add(finished)
	d.passes = []doco.Run{{Trigger: "poll", Status: "succeeded", Stacks: []string{"testing-blog", "testing-shop"}, CreatedAt: d.at.Add(created), FinishedAt: &end}}
}

func (d *deck) breaks() {
	d.watch(settled + time.Minute)
	d.release(doco.Degraded)
	d.watch(broken)
}

func TestAChangeThatNeededNoNewContainerIsGoneBackToWhenWhatRanCannotBe(t *testing.T) {
	d := newDeck()
	unchanged(d)
	d.breaks()
	if len(d.wrote) != 1 || d.wrote[0].To != "2222222" {
		t.Fatalf("wrote %+v, note %q; want it back at 2222222, which ran well", d.wrote, d.note())
	}
}

func TestWhatTheContainersNameIsGoneBackToFirst(t *testing.T) {
	d := newDeck()
	unchanged(d)
	d.versions[2].Blocked = ""
	d.breaks()
	if len(d.wrote) != 1 || d.wrote[0].To != oldVersion {
		t.Fatalf("wrote %+v, note %q; want it back at %s", d.wrote, d.note(), oldVersion)
	}
}

func TestAChangeNotKnownToHaveRunWellIsNotGoneBackTo(t *testing.T) {
	for name, change := range map[string]func(*deck){
		"its deployment failed":     func(d *deck) { d.passes[0].Status = "failed" },
		"the run was of other apps": func(d *deck) { d.passes[0].Stacks = []string{"testing-blog"} },
		"the run was a job":         func(d *deck) { d.passes[0].Trigger = "scheduled_job" },
		"the run came before it":    func(d *deck) { d.pass(-61*time.Minute, -50*time.Minute) },
		"the run has not ended":     func(d *deck) { d.passes[0].FinishedAt = nil },
		"it ran too briefly":        func(d *deck) { d.pass(0, 2*time.Minute) },
		"doco-cd restarted":         func(d *deck) { d.passes = nil },
	} {
		d := newDeck()
		unchanged(d)
		change(d)
		d.breaks()
		if len(d.wrote) != 0 || !strings.Contains(d.note(), "no deployment file") {
			t.Errorf("%s: wrote %+v, note %q", name, d.wrote, d.note())
		}
	}
}

// The app was unwell under 2222222 and only got better with the change after it.
func TestAChangeReplacedBeforeTheAppRecoveredIsNotGoneBackTo(t *testing.T) {
	d := newDeck()
	unchanged(d)
	d.app.Health = doco.Degraded
	d.versions = slices.Insert(d.versions, 1, gitops.StackVersion{Revision: "2222223", At: d.at.Add(5 * time.Minute)})
	d.watch(5 * time.Minute)
	d.app.Health = doco.Healthy
	d.breaks()
	if len(d.wrote) != 0 || !strings.Contains(d.note(), "no deployment file") {
		t.Fatalf("wrote %+v, note %q; want it held", d.wrote, d.note())
	}
}

func TestTheNewestChangeThatRanWellIsNotPassedOverWhenItCannotBePutBack(t *testing.T) {
	d := newDeck()
	unchanged(d)
	d.versions = slices.Insert(d.versions, 1, gitops.StackVersion{Revision: "2222223", At: d.at.Add(-30 * time.Minute), Blocked: "in another folder then"})
	d.pass(-29*time.Minute, -28*time.Minute)
	later := d.passes[0]
	d.pass(-51*time.Minute, -50*time.Minute)
	d.passes = append([]doco.Run{later}, d.passes...)
	d.breaks()
	if len(d.wrote) != 0 || !strings.Contains(d.note(), "in another folder then") {
		t.Fatalf("wrote %+v, note %q; want it held", d.wrote, d.note())
	}
}

func TestRunsThatCannotBeReadAreTriedAgain(t *testing.T) {
	d := newDeck()
	unchanged(d)
	d.passErr = errors.New("dial tcp 192.0.2.1: refused")
	d.breaks()
	if len(d.wrote) != 0 || d.note() == "" || strings.Contains(d.note(), "192.0.2.1") {
		t.Fatalf("wrote %+v, note %q; want it held without the address", d.wrote, d.note())
	}
	d.passErr = nil
	d.watch(retry)
	if len(d.wrote) != 1 || d.wrote[0].To != "2222222" {
		t.Fatalf("wrote %+v, note %q; want it back at 2222222", d.wrote, d.note())
	}
}
