package release

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/fattyatom/clusterdeck/internal/kube"
	"github.com/fattyatom/clusterdeck/internal/netfail"
	"github.com/fattyatom/clusterdeck/internal/verify"
)

// EventRollbackHeld is a failed release that only a person may roll back.
const EventRollbackHeld = "rollback-held"

const (
	// autoGrace lets an app that is slow to start recover on its own.
	autoGrace = 5 * time.Minute
	// autoWindow is how long after a failure it is still acted on. Later, for
	// example when clusterdeck was down, people may already be at work on it.
	autoWindow = time.Hour
	autoRetry  = 10 * time.Minute
	// autoOnce is how long an app that was rolled back is left to people.
	autoOnce = 24 * time.Hour
	// autoMaxLoss is how much written data may be lost without a person.
	autoMaxLoss = 2 * time.Hour
)

func (r *Recorder) rollsBackAlone(application string) bool {
	return r.Env == EnvTesting && r.canRollBack() && slices.Contains(r.Auto, application)
}

// RollBackFailed rolls back the releases that failed, where that is allowed
// without a person. What it may not do it says on the release's timeline.
func (r *Recorder) RollBackFailed(ctx context.Context) {
	for _, name := range r.Auto {
		if !r.rollsBackAlone(name) {
			continue
		}
		list := r.own(name)
		if len(list) == 0 {
			continue
		}
		current := list[len(list)-1]
		reason, since := current.failure()
		now := r.now()
		if waited := now.Sub(since); reason == "" || waited < 0 || waited >= autoWindow || !current.toBlame(now) || current.State == StateFailed && waited < autoGrace {
			continue
		}
		// Who merged it is read within minutes; until then nothing says what it is.
		if current.Merged == nil || current.askedBack() || now.Sub(r.tried[current.ID]) < autoRetry || !r.acting.TryLock() {
			continue
		}
		r.rollBackAlone(ctx, current, reason, now)
		r.acting.Unlock()
	}
}

func (r *Recorder) rollBackAlone(ctx context.Context, current Release, reason string, now time.Time) {
	if r.tried == nil {
		r.tried = map[string]time.Time{}
	}
	for id, at := range r.tried {
		if now.Sub(at) >= autoWindow {
			delete(r.tried, id)
		}
	}
	r.tried[current.ID] = now
	p, list, a, err := r.plan(current.ID)
	if err == nil {
		err = mayGoAlone(p, list, now)
	}
	said := ""
	if err == nil {
		said, err = r.carryOut(ctx, p, current, a, p.WithData, ActorClusterdeck, reason)
	}
	if err != nil {
		r.warn("automatic rollback held", "release", current.ID, "reason", reason, "error", err.Error())
		why := strings.ReplaceAll(netfail.Text(err), kube.ErrInvalid.Error()+": ", "")
		if last, ok := current.lastEvent(EventRollbackHeld); !ok || last.Detail != why {
			r.note(current.ID, Event{At: now, State: EventRollbackHeld, Actor: ActorClusterdeck, Detail: why})
		}
		return
	}
	r.warn("automatic rollback", "release", current.ID, "reason", reason, "to", p.To.ID, "with_data", p.WithData, "result", said)
}

// failure says why and since when a release does not run well, or "". A sync
// that failed is none: the version before it still runs.
func (r *Release) failure() (string, time.Time) {
	switch {
	case r.State == StateFailed:
		if e, ok := r.lastEvent(string(StateFailed)); ok && r.Message != "" {
			return r.Message, e.At
		}
	case r.State == StateApplied && r.Check != nil && r.Check.State == verify.Failed:
		if e, ok := r.lastEvent(EventCheckFailed); ok && len(r.Check.Reasons) > 0 {
			return strings.Join(r.Check.Reasons, "; "), e.At
		}
	}
	return "", time.Time{}
}

// toBlame says whether a failure may come from the release: not when it ran well
// first, or when it is long out. When a failure began is not known, only when it
// was noticed, which after a pause of clusterdeck is much later.
func (r *Release) toBlame(now time.Time) bool {
	from := r.StartedAt
	if r.Check != nil {
		if r.Check.State == verify.Good {
			return false
		}
		if r.Check.SoakEndsAt.After(from) {
			from = r.Check.SoakEndsAt
		}
	}
	return now.Sub(from) < autoWindow
}

func (r *Release) askedBack() bool {
	_, ok := r.lastEvent(EventRollbackAsked)
	return ok
}

// mayGoAlone refuses what a person might still choose to do, but which could
// make things worse with nobody watching.
func mayGoAlone(p Plan, list []Release, now time.Time) error {
	if p.Checked != verify.Good {
		return refuse("the health checks never confirmed that %s ran well", p.To.ID)
	}
	for _, rel := range list {
		if rel.isRollback() && now.Sub(rel.StartedAt) < autoOnce {
			return refuse("the app was already rolled back within 24 hours")
		}
	}
	if p.Snapshot != nil && now.Sub(p.Snapshot.TakenAt) > autoMaxLoss {
		return refuse("its data is from %s, and all that was written since would be lost", p.Snapshot.TakenAt.UTC().Format("2006-01-02 15:04 UTC"))
	}
	to := slices.IndexFunc(list, func(rel Release) bool { return rel.ID == p.To.ID })
	for _, rel := range list[to+1:] {
		if p.Snapshot == nil && (rel.Backup == nil || rel.Backup.State == BackupUnknown) {
			return refuse("%s, so the older version could meet data it cannot read", p.NoData)
		}
	}
	return nil
}
