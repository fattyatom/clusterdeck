package release

import (
	"cmp"
	"context"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/fattyatom/clusterdeck/internal/gitops"
	"github.com/fattyatom/clusterdeck/internal/kube"
	"github.com/fattyatom/clusterdeck/internal/verify"
)

const ActorClusterdeck = "clusterdeck"

// CheckReplaced ends the check of a release a newer one replaced before a verdict.
const CheckReplaced verify.State = "replaced"

const (
	EventCheckGood         = "check-good"
	EventCheckFailed       = "check-failed"
	EventCheckUnverifiable = "check-unverifiable"
	EventCheckNothing      = "check-nothing"
	EventCheckParked       = "check-parked"
	EventCheckConfigOnly   = "check-config-only"
)

const (
	checkStartWindow   = time.Hour
	checkInterval      = time.Minute
	slowCheckInterval  = 5 * time.Minute
	checksPerPass      = 5
	checkBudget        = 30 * time.Second
	statusesPerPass    = 5
	statusRetry        = 10 * time.Minute
	statusRecentWindow = 48 * time.Hour
)

type Checker interface {
	Check(ctx context.Context, r verify.Release, now time.Time) verify.Result
}

type Workloads interface {
	ArgoWorkloads(ctx context.Context, namespace, application string) ([]kube.WorkloadState, error)
}

type Statuses interface {
	PublishReleaseStatus(ctx context.Context, src gitops.Source, sha string, st gitops.ReleaseStatus) error
}

// Check is how the health check of an applied release stands. RolloutAt is when
// the apply began once any backup was done; BeganAt is when checking began.
type Check struct {
	State       verify.State    `json:"state"`
	BeganAt     time.Time       `json:"beganAt"`
	RolloutAt   time.Time       `json:"rolloutAt"`
	RolledOutAt time.Time       `json:"rolledOutAt,omitzero"`
	SoakEndsAt  time.Time       `json:"soakEndsAt,omitzero"`
	CheckedAt   time.Time       `json:"checkedAt,omitzero"`
	Signals     []verify.Signal `json:"signals,omitempty"`
	Reasons     []string        `json:"reasons,omitempty"`
}

func (c *Check) open() bool {
	return c != nil && (c.State == "" || c.State == verify.RollingOut || c.State == verify.Verifying)
}

func (c *Check) due(now time.Time) bool {
	every := checkInterval
	if !c.SoakEndsAt.IsZero() && !now.Before(c.SoakEndsAt.Add(verify.AnswerGrace)) {
		every = slowCheckInterval
	}
	return now.Sub(c.CheckedAt) >= every
}

func (r *Release) lastEvent(state string) (Event, bool) {
	for _, e := range slices.Backward(r.Events) {
		if e.State == state {
			return e, true
		}
	}
	return Event{}, false
}

// rolloutAt is when the current sync began to change the app: once its backup
// hook had ended, which was seen at most one interval late.
func (r *Release) rolloutAt() time.Time {
	at := r.LastSyncAt
	for i, e := range r.Events[:max(len(r.Events)-1, 0)] {
		if e.State == string(StateBackingUp) && !e.At.Before(r.LastSyncAt) {
			if ended := r.Events[i+1].At.Add(-DefaultInterval); ended.After(at) {
				at = ended
			}
		}
	}
	return at
}

// runChecks asks for a verdict on the release each app runs, a few per pass and
// longest waiting first, so a slow backend cannot hold up the recording.
func (r *Recorder) runChecks(ctx context.Context, now time.Time, owned map[string]kube.ArgoApplication, lists map[string][]Release) {
	if r.Checker == nil {
		return
	}
	var due []*Release
	for name, list := range lists {
		a, ok := owned[name]
		if !ok || len(list) == 0 || !r.Promotions.Owns(a.Source) {
			continue
		}
		rel := &list[len(list)-1]
		if rel.State != StateApplied {
			continue
		}
		if rel.Check == nil {
			// A release applied long ago is history: its soak cannot be watched any more.
			if e, ok := rel.lastEvent(string(StateApplied)); !ok || now.Sub(e.At) > checkStartWindow {
				continue
			}
			rel.Check = &Check{BeganAt: now, RolloutAt: rel.rolloutAt()}
		}
		if rel.Check.open() && rel.Check.due(now) {
			due = append(due, rel)
		}
	}
	slices.SortFunc(due, func(a, b *Release) int {
		return cmp.Or(a.Check.CheckedAt.Compare(b.Check.CheckedAt), strings.Compare(a.ID, b.ID))
	})
	ctx, cancel := context.WithTimeout(ctx, checkBudget)
	defer cancel()
	for i, rel := range due[:min(len(due), checksPerPass)] {
		if ctx.Err() != nil {
			return
		}
		res := r.Checker.Check(ctx, r.question(ctx, *rel, owned[rel.Application]), now)
		if res.Err != nil {
			r.warn("release check got no answer", "release", rel.ID, "error", res.Err.Error())
		}
		if i > 0 && ctx.Err() != nil {
			// It had only what the others left of the budget, so it proves nothing.
			return
		}
		rel.judged(res, now)
	}
}

func (r *Recorder) warn(msg string, args ...any) {
	if r.Logger != nil {
		r.Logger.Warn(msg, args...)
	}
}

// policyKey is the folder that names an app in the policy: the one above its
// environment's, or its own when it has no environment.
func policyKey(application, folder string) string {
	folder = strings.Trim(folder, "/")
	above, base := path.Split(folder)
	above = strings.TrimSuffix(above, "/")
	env, _, beside := strings.Cut(base, "-")
	if env != EnvTesting && env != EnvProduction {
		return folder
	}
	// testing-tools may be an app, and shop/testing-jobs belongs to shop.
	if beside && !strings.HasPrefix(application, path.Base(above)) {
		return folder
	}
	return above
}

func (r *Recorder) question(ctx context.Context, rel Release, a kube.ArgoApplication) verify.Release {
	q := verify.Release{
		App: policyKey(a.Name, a.Source.Path), Kinds: a.Kinds, Managed: a.Workloads, Env: rel.Env, Revision: rel.Revision,
		StartedAt: rel.Check.RolloutAt, RolledOutAt: rel.Check.RolledOutAt,
		Deadline: rel.Check.BeganAt.Sub(rel.Check.RolloutAt) + verify.DefaultDeadline,
		Argo:     &verify.Argo{Application: a.Name, Sync: a.Sync, Health: a.Health, Revision: a.Revision},
	}
	// judge took these two for applied, so the checks have to agree.
	if a.Health == "" || a.Health == "Suspended" {
		q.Argo.Health = "Healthy"
	}
	if a.Revision == "" && a.Operation != nil {
		q.Argo.Revision = a.Operation.Revision
	}
	if r.Workloads == nil {
		return q
	}
	workloads, err := r.Workloads.ArgoWorkloads(ctx, a.Destination, a.Name)
	if err != nil {
		r.warn("workloads could not be read, so only Argo CD's health counts", "release", rel.ID, "error", err.Error())
		return q
	}
	for _, w := range workloads {
		q.Workloads = append(q.Workloads, verify.Workload{Name: w.Name, Phase: verify.Phase(w.Phase), Problems: w.Problems, Idle: w.Idle})
	}
	return q
}

func (r *Release) judged(res verify.Result, now time.Time) {
	c := r.Check
	c.State, c.RolledOutAt, c.SoakEndsAt, c.CheckedAt = res.State, res.RolledOutAt, res.SoakEndsAt, now
	c.Signals, c.Reasons = res.Signals, res.Reasons
	event := map[verify.State]string{verify.Good: EventCheckGood, verify.Failed: EventCheckFailed, verify.Unverifiable: EventCheckUnverifiable,
		verify.NothingToCheck: EventCheckNothing, verify.Parked: EventCheckParked, verify.ConfigOnly: EventCheckConfigOnly}[res.State]
	if event != "" {
		r.addEvent(Event{At: now, State: event, Actor: ActorClusterdeck, Detail: strings.Join(res.Reasons, "; ")})
	}
}

// statusOf is a release as a commit status, or "" when there is nothing to say.
// GitHub has no neutral state: "error" stands for "no verdict", never for "bad".
func statusOf(r Release) (state, description string) {
	switch r.State {
	case StateBackingUp:
		return "pending", "backing up"
	case StateRollingOut:
		return "pending", "rolling out"
	case StateRetrying:
		return "pending", "retrying the sync"
	case StateBlocked:
		return "failure", "the sync failed"
	case StateFailed:
		return "failure", "not healthy after the sync"
	case StateReverted:
		return "failure", "rolled back"
	case StateSuperseded:
		return "error", "replaced before it finished"
	}
	if r.Check == nil {
		return "", ""
	}
	why := ""
	if len(r.Check.Reasons) > 0 {
		why = ": " + strings.Join(r.Check.Reasons, ", ")
	}
	switch r.Check.State {
	case verify.Good:
		return "success", "checks passed"
	case verify.Failed:
		return "failure", "checks failed" + why
	case verify.Unverifiable:
		return "error", "can't be verified" + why
	case verify.NothingToCheck:
		return "success", "nothing to check"
	case verify.Parked:
		return "success", "parked, so not checked"
	case verify.ConfigOnly:
		return "success", "config only, so there is no program to check"
	case CheckReplaced:
		return "error", "replaced before its checks finished"
	}
	return "pending", "applied, checking its health"
}

var statusRank = map[string]int{"failure": 0, "error": 1, "pending": 2, "success": 3}

// publishStatuses sets one status per merge commit. A commit can release
// several apps, so the status is the worst of them and names each.
func (r *Recorder) publishStatuses(ctx context.Context, now time.Time, owned map[string]kube.ArgoApplication, list []Release, n *notices) {
	if r.Statuses == nil {
		return
	}
	if now.Before(r.statusRetryAt) {
		n.add(r.statusNotice)
		return
	}
	type entry struct {
		rel         *Release
		state, text string
	}
	commits := map[string][]entry{}
	for i := range list {
		rel := &list[i]
		if rel.Merged == nil || rel.Merged.SHA == "" || !r.Promotions.Owns(owned[rel.Application].Source) {
			continue
		}
		if state, text := statusOf(*rel); state != "" {
			commits[rel.Merged.SHA] = append(commits[rel.Merged.SHA], entry{rel, state, rel.App + ": " + text})
		}
	}
	sent := 0
	for sha, entries := range commits {
		if !slices.ContainsFunc(entries, func(e entry) bool { return e.rel.newsworthy(now) }) {
			continue
		}
		slices.SortFunc(entries, func(a, b entry) int {
			return cmp.Or(statusRank[a.state]-statusRank[b.state], strings.Compare(a.text, b.text))
		})
		var texts []string
		for _, e := range entries {
			texts = append(texts, e.text)
		}
		st := gitops.ReleaseStatus{Env: r.Env, State: entries[0].state, Description: strings.Join(texts, "; ")}
		if r.PublicURL != "" {
			st.TargetURL = r.PublicURL + "/#releases/" + entries[0].rel.Application
		}
		published := st.State + ": " + st.Description
		if !slices.ContainsFunc(entries, func(e entry) bool { return e.rel.Published != published }) {
			continue
		}
		if sent == statusesPerPass {
			return
		}
		sent++
		if err := r.Statuses.PublishReleaseStatus(ctx, *owned[entries[0].rel.Application].Source, sha, st); err != nil {
			r.statusRetryAt, r.statusNotice = now.Add(statusRetry), "release statuses could not be published: "+err.Error()
			n.add(r.statusNotice)
			return
		}
		for _, e := range entries {
			e.rel.Published = published
		}
	}
}

// newsworthy keeps a first start from writing statuses on old commits.
func (r *Release) newsworthy(now time.Time) bool {
	return now.Sub(r.UpdatedAt) <= statusRecentWindow && (r.Published != "" || r.Check != nil || now.Sub(r.StartedAt) < checkStartWindow)
}
