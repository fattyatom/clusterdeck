package stack

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fattyatom/clusterdeck/internal/doco"
	"github.com/fattyatom/clusterdeck/internal/gitops"
)

const (
	// settled is how long an app must run without a break to count as running well.
	settled = 10 * time.Minute
	// broken is how long it may be unhealthy: autoheal and doco-cd's own retries come first.
	broken = 10 * time.Minute
	// recovered ends a failure. Shorter, because an app that crashes in a loop
	// looks healthy between two crashes.
	recovered = 2 * time.Minute
	// blame is how long after a change a failure is still put down to it.
	blame = time.Hour
	retry = 10 * time.Minute
	// once is how long an app that was rolled back is left to people.
	once = 24 * time.Hour
)

// Watcher rolls back the Docker apps that stop running well after a change, to
// the version it saw running well before. It only knows what it saw since
// clusterdeck started, and leaves an app alone when that is not enough.
type Watcher struct {
	*Rollbacks
	// Stacks are the only ones it acts on.
	Stacks []string
	Logger *slog.Logger

	seen map[string]*sight

	noting sync.Mutex // guards notes, which pages read
	notes  map[string]*Note
}

// sight is what was seen of one app. Revisions are commits of the repository.
type sight struct {
	revision     string
	wellSince    time.Time
	failingSince time.Time
	triedAt      time.Time
	blindSince   time.Time
	toldBlind    bool
	// good is the last revision that ran well, and done one that is settled either way.
	good, done string
	// goodSince and goodUntil are when good was last seen to run well.
	goodSince, goodUntil time.Time
}

// Note is what the watcher last did, or would not do, about an app.
type Note struct {
	At   time.Time `json:"at"`
	Text string    `json:"text"`
}

// Watch looks at the apps until the context ends.
func (w *Watcher) Watch(ctx context.Context, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		w.Pass(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Pass looks at every app once.
func (w *Watcher) Pass(ctx context.Context) {
	if w.seen == nil {
		w.seen = map[string]*sight{}
	}
	for _, name := range w.Stacks {
		s := w.seen[name]
		if s == nil {
			s = &sight{}
			w.seen[name] = s
		}
		app, err := w.Docker.App(ctx, name)
		if err != nil {
			s.wellSince, s.failingSince = time.Time{}, time.Time{}
			w.unseen(name, s, err)
			continue
		}
		s.blindSince, s.toldBlind = time.Time{}, false
		now := w.now()
		s.look(app, now)
		if app.Health != doco.Degraded || now.Sub(s.failingSince) < broken || s.good == s.revision || s.done == s.revision || now.Sub(s.triedAt) < retry {
			continue
		}
		if !w.acting.TryLock() {
			continue
		}
		s.triedAt = now
		w.goBack(ctx, name, s, now)
		w.acting.Unlock()
	}
}

// unseen logs once that an app cannot be watched, so that it is not found out
// only when it breaks. A restart of doco-cd takes far less than broken.
func (w *Watcher) unseen(name string, s *sight, err error) {
	if s.blindSince.IsZero() {
		s.blindSince = w.now()
	}
	if !s.toldBlind && w.now().Sub(s.blindSince) >= broken {
		s.toldBlind = true
		w.Logger.Error("automatic rollback cannot see an app", "stack", name, "since", s.blindSince, "error", err.Error())
	}
}

func (s *sight) look(app *doco.App, now time.Time) {
	if app.Revision != s.revision {
		*s = sight{revision: app.Revision, good: s.good, goodSince: s.goodSince, goodUntil: s.goodUntil}
	}
	if app.Health != doco.Healthy {
		s.wellSince = time.Time{}
		if app.Health == doco.Degraded && s.failingSince.IsZero() {
			s.failingSince = now
		}
		return
	}
	if s.wellSince.IsZero() {
		s.wellSince = now
	}
	if now.Sub(s.wellSince) >= recovered {
		s.failingSince = time.Time{}
	}
	if now.Sub(s.wellSince) >= settled {
		s.good, s.goodSince, s.goodUntil = s.revision, s.wellSince, now
	}
}

func (w *Watcher) goBack(ctx context.Context, name string, s *sight, now time.Time) {
	from, to, err := w.choose(ctx, name, s, now)
	if err != nil {
		w.hold(name, now, err, "its versions could not be read from git")
		return
	}
	if from == "" {
		s.done = s.revision
		return
	}
	reason := fmt.Sprintf("unhealthy for %d minutes since it was deployed at %.7s", int(now.Sub(s.failingSince)/time.Minute), s.revision)
	pr, err := w.Writer.RollBackStack(ctx, gitops.StackRequest{Stacks: w.From, Name: name, From: from, To: to, User: "clusterdeck", Auto: true, Reason: reason})
	if err != nil {
		w.hold(name, now, err, "the rollback failed; look on GitHub for an open pull request")
		return
	}
	s.done = s.revision
	w.Logger.Warn("automatic rollback", "user", "clusterdeck", "stack", name, "from", from, "to", to, "reason", reason, "pull_request", pr.URL, "unmerged", pr.Unmerged)
	w.note(name, Note{At: now, Text: "Automatic rollback, " + reason + ". " + outcome(pr)})
}

// choose finds the newest version and the one that ran well before, or neither
// when the failure did not come from a change.
func (w *Watcher) choose(ctx context.Context, name string, s *sight, now time.Time) (from, to string, err error) {
	versions, err := w.Reader.StackVersions(ctx, w.From, name, s.revision)
	if err != nil {
		return "", "", err
	}
	if len(versions) == 0 || now.Sub(versions[0].At) >= blame {
		return "", "", nil
	}
	back := gitops.TitleFor(gitops.StackApp(name), "")
	switch {
	case slices.ContainsFunc(versions, func(v gitops.StackVersion) bool { return strings.HasPrefix(v.Title, back) && now.Sub(v.At) < once }):
		return "", "", held("it was already rolled back within 24 hours")
	case !versions[0].Running:
		return "", "", held("git has a newer change to it that does not run yet")
	case s.good == "":
		return "", "", held("no version was seen running well since clusterdeck started")
	}
	before, err := w.Reader.StackVersions(ctx, w.From, name, s.good)
	if err != nil {
		return "", "", err
	}
	i := slices.IndexFunc(before, func(v gitops.StackVersion) bool { return v.Running })
	switch {
	case i < 0:
		return "", "", held("the version that ran well is not among the last ones in git")
	case i == 0:
		// It runs the version that ran well, deployed again.
		return "", "", nil
	}
	if before[i].Blocked != "" {
		if j, err := w.stillGood(ctx, name, before[:i], s); err != nil {
			return "", "", err
		} else if j > 0 {
			i = j
		}
	}
	if before[i].Blocked != "" {
		return "", "", held(before[i].Blocked)
	}
	return versions[0].Revision, before[i].Revision, nil
}

// stillGood finds the newest version that was deployed for a while as the app ran
// well, or 0. Where a change needs no new container the app keeps naming the
// commit before it, which can be much older than what doco-cd deploys now.
func (w *Watcher) stillGood(ctx context.Context, name string, newer []gitops.StackVersion, s *sight) (int, error) {
	runs, err := w.Docker.Runs(ctx)
	if err != nil {
		return 0, err
	}
	for i := 1; i < len(newer); i++ {
		until := s.goodUntil
		if next := newer[i-1].At; next.Before(until) {
			until = next
		}
		if until.Sub(s.goodSince) >= settled && slices.ContainsFunc(runs, func(r doco.Run) bool {
			return r.Deployed(name) && !r.CreatedAt.Before(newer[i].At) && until.Sub(*r.FinishedAt) >= settled
		}) {
			return i, nil
		}
	}
	return 0, nil
}

func held(why string) error { return fmt.Errorf("%w: %s", gitops.ErrInvalid, why) }

// hold leaves the app to a person. An error that is no refusal can name
// internal hosts, so the page gets other words for it.
func (w *Watcher) hold(name string, now time.Time, err error, otherwise string) {
	w.Logger.Warn("automatic rollback held", "stack", name, "error", err.Error())
	why := otherwise
	if gitops.Refused(err) {
		_, why, _ = strings.Cut(err.Error(), ": ")
	}
	w.note(name, Note{At: now, Text: "Not rolled back automatically: " + why + "."})
}

func (w *Watcher) note(name string, n Note) {
	w.noting.Lock()
	defer w.noting.Unlock()
	if w.notes == nil {
		w.notes = map[string]*Note{}
	}
	w.notes[name] = &n
}

// Notes names the stacks that are watched, with what was last done about each, if anything.
func (w *Watcher) Notes() map[string]*Note {
	out := map[string]*Note{}
	w.noting.Lock()
	defer w.noting.Unlock()
	for _, name := range w.Stacks {
		out[name] = w.notes[name]
	}
	return out
}
