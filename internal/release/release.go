// Package release records what each merge did to each app: the release model,
// where records are kept, and the recorder that follows Argo CD and GitHub.
package release

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/fattyatom/clusterdeck/internal/kube"
)

type State string

const (
	StateBackingUp  State = "backing-up"
	StateRollingOut State = "rolling-out"
	StateRetrying   State = "retrying"
	StateBlocked    State = "blocked"
	StateFailed     State = "failed"
	StateApplied    State = "applied"
	StateSuperseded State = "superseded"
	StateReverted   State = "reverted"
)

const (
	EnvTesting    = "testing"
	EnvProduction = "production"

	BackendArgo = "argo"
	ActorArgo   = "argo"

	// SettleDelay is how long after a sync Argo CD's health is trusted: right
	// after one it can still be the health of the version before.
	SettleDelay = 30 * time.Second
	// RolloutTimeout is how long a synced app may take to become healthy.
	RolloutTimeout = 10 * time.Minute
	// KeepPerApp is how many releases are kept for each app and environment.
	KeepPerApp = 20

	maxEvents    = 50
	maxRevisions = 30
	maxMessage   = 500
)

type Release struct {
	ID          string    `json:"id"`
	Backend     string    `json:"backend"`
	Env         string    `json:"env"`
	App         string    `json:"app"`
	Application string    `json:"application"`
	Revision    string    `json:"revision"`
	Revisions   []string  `json:"revisions,omitempty"`
	Merged      *Merge    `json:"merged,omitempty"`
	Images      []string  `json:"images,omitempty"`
	State       State     `json:"state"`
	Message     string    `json:"message,omitempty"`
	Retry       *Retry    `json:"retry,omitempty"`
	StartedAt   time.Time `json:"startedAt"`
	LastSyncAt  time.Time `json:"lastSyncAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
	Events      []Event   `json:"events"`
	Check       *Check    `json:"check,omitempty"`
	Backup      *Backup   `json:"backup,omitempty"`
	Restored    *Restored `json:"restored,omitempty"`
	// Published is the commit status last set for this release's merge.
	Published string `json:"published,omitempty"`
}

type Merge struct {
	SHA        string    `json:"sha"`
	PR         int       `json:"pr,omitempty"`
	URL        string    `json:"url,omitempty"`
	Title      string    `json:"title,omitempty"`
	By         string    `json:"by,omitempty"`
	At         time.Time `json:"at"`
	Kind       string    `json:"kind,omitempty"`
	RollbackOf int       `json:"rollbackOf,omitempty"`
	From       string    `json:"from,omitempty"`
	To         string    `json:"to,omitempty"`
	// BackTo is the short revision a clusterdeck rollback went back to.
	BackTo string `json:"backTo,omitempty"`
}

type Retry struct {
	Count int64 `json:"count"`
	Limit int64 `json:"limit"`
}

type Event struct {
	At     time.Time `json:"at"`
	State  string    `json:"state"`
	Actor  string    `json:"actor"`
	Detail string    `json:"detail,omitempty"`
}

// EventMerged and EventSynced are events that are not states of their own.
const (
	EventMerged = "merged"
	EventSynced = "synced-again"
)

func (s State) Active() bool {
	return s == StateBackingUp || s == StateRollingOut || s == StateRetrying
}

// Identify names the app and environment an Argo CD Application stands for:
// from the folder it applies, or else from a "-testing" suffix. A folder beside
// the app's own, such as testing-actions, names the environment only when the
// Application's name does too: testing-tools may be an app.
func Identify(a kube.ArgoApplication) (app, env string) {
	beside := false
	if a.Source != nil {
		if app, env = AppEnv(a.Source.Path); app != "" {
			return app, env
		}
		beside = strings.HasPrefix(path.Base(a.Source.Path), EnvTesting+"-") && strings.Contains(a.Name, "-"+EnvTesting+"-")
	}
	if beside || strings.HasSuffix(a.Name, "-"+EnvTesting) || strings.HasSuffix(a.Destination, "-"+EnvTesting) {
		return strings.TrimSuffix(a.Name, "-"+EnvTesting), EnvTesting
	}
	return a.Name, EnvProduction
}

var (
	gitSHA  = regexp.MustCompile(`^[0-9a-f]{12,}$`)
	notName = regexp.MustCompile(`[^a-z0-9.]+`)
)

func shortRevision(rev string) string {
	if gitSHA.MatchString(rev) {
		return rev[:7]
	}
	return strings.Trim(notName.ReplaceAllString(strings.ToLower(rev), "-"), "-.")
}

func ID(env, app, revision string) string {
	return fmt.Sprintf("%s-%s-%s", env, strings.Trim(notName.ReplaceAllString(strings.ToLower(app), "-"), "-."), shortRevision(revision))
}

func (r *Release) addEvent(e Event) {
	if len(e.Detail) > maxMessage {
		e.Detail = strings.ToValidUTF8(e.Detail[:maxMessage], "") + "…"
	}
	r.Events = append(r.Events, e)
	if len(r.Events) > maxEvents {
		r.Events = append(r.Events[:1:1], r.Events[len(r.Events)-maxEvents+1:]...)
	}
	if e.At.After(r.UpdatedAt) {
		r.UpdatedAt = e.At
	}
}

func (r *Release) has(revision string) bool {
	return r.Revision == revision || slices.Contains(r.Revisions, revision)
}

func sortOldestFirst(list []Release) {
	sort.SliceStable(list, func(i, j int) bool { return list[i].StartedAt.Before(list[j].StartedAt) })
}

func find(list []Release, revision string) int {
	for i := len(list) - 1; i >= 0; i-- {
		if list[i].has(revision) {
			return i
		}
	}
	return -1
}

func newRelease(a kube.ArgoApplication, revision string, at time.Time) Release {
	app, env := Identify(a)
	return Release{
		ID: ID(env, app, revision), Backend: BackendArgo, Env: env, App: app, Application: a.Name,
		Revision: revision, StartedAt: at, LastSyncAt: at, UpdatedAt: at, Events: []Event{},
	}
}

// Observe returns the app's releases, oldest first, brought up to date with
// what Argo CD reports now. It never changes the list it was given.
func Observe(a kube.ArgoApplication, known []Release, now time.Time) []Release {
	list := make([]Release, len(known))
	for i, r := range known {
		r.Events, r.Revisions = slices.Clone(r.Events), slices.Clone(r.Revisions)
		if r.Check != nil {
			check := *r.Check
			r.Check = &check
		}
		if r.Backup != nil {
			backup := *r.Backup
			r.Backup = &backup
		}
		list[i] = r
	}
	sortOldestFirst(list)

	op := a.Operation
	for i := len(a.History) - 1; i >= 0; i-- {
		h := a.History[i]
		if h.Revision == "" || h.DeployedAt == nil || find(list, h.Revision) >= 0 || (op != nil && op.Revision == h.Revision) {
			continue
		}
		if len(list) > 0 && !h.DeployedAt.After(list[len(list)-1].LastSyncAt) {
			continue
		}
		r := newRelease(a, h.Revision, *h.DeployedAt)
		r.State = StateApplied
		r.addEvent(Event{At: *h.DeployedAt, State: string(StateApplied), Actor: ActorArgo, Detail: "read from Argo CD's sync history"})
		list = append(list, r)
	}
	if op == nil || op.Revision == "" || op.StartedAt == nil {
		return list
	}

	actor := ActorArgo
	if op.User != "" {
		actor = op.User
	}
	i := find(list, op.Revision)
	unseen := i < 0
	if unseen {
		if len(list) > 0 && op.StartedAt.Before(list[len(list)-1].LastSyncAt) {
			return list
		}
		r := newRelease(a, op.Revision, *op.StartedAt)
		r.State = StateRollingOut
		r.addEvent(Event{At: *op.StartedAt, State: string(StateRollingOut), Actor: actor, Detail: "sync to " + shortRevision(op.Revision) + " started"})
		list = append(list, r)
		i = len(list) - 1
	}
	r := &list[i]
	state, detail, at := judge(a, *op, now)
	if unseen && op.FinishedAt != nil {
		at = *op.FinishedAt
	}
	again := op.StartedAt.After(r.LastSyncAt)
	settled := r.State == StateApplied || r.State == StateReverted || r.State == StateSuperseded
	if settled && !again {
		return list
	}
	if settled {
		// Self-heal re-applies an app that runs well; only its end is news.
		if state != StateBlocked && op.FinishedAt == nil {
			return list
		}
		if i == len(list)-1 && r.State == StateApplied && state != StateBlocked {
			r.LastSyncAt = *op.StartedAt
			if op.User != "" {
				r.addEvent(Event{At: at, State: EventSynced, Actor: actor, Detail: "synced again at " + shortRevision(op.Revision)})
			}
			return list
		}
		if i < len(list)-1 {
			r.StartedAt, r.Check, r.Backup, r.Restored = *op.StartedAt, nil, nil, nil
		}
	}
	if again {
		r.LastSyncAt = *op.StartedAt
	}
	r.enter(state, detail, at, *op)
	if state == StateApplied || state == StateFailed {
		r.Images = slices.Clone(a.Images)
	}
	sortOldestFirst(list)
	return list
}

// enter moves the release to a state, and records an event when that is news.
func (r *Release) enter(state State, detail string, at time.Time, op kube.ArgoOperation) {
	var retry *Retry
	if op.RetryCount > 0 {
		retry = &Retry{Count: op.RetryCount, Limit: op.RetryLimit}
	}
	attempt := state == StateRetrying && (r.Retry == nil || r.Retry.Count != op.RetryCount)
	if state != r.State || attempt {
		r.addEvent(Event{At: at, State: string(state), Actor: ActorArgo, Detail: detail})
	}
	if len(detail) > maxMessage {
		detail = strings.ToValidUTF8(detail[:maxMessage], "") + "…"
	}
	r.State, r.Message, r.Retry = state, detail, retry
}

// judge says what state Argo CD's operation puts its release in, why, and when.
func judge(a kube.ArgoApplication, op kube.ArgoOperation, now time.Time) (State, string, time.Time) {
	finished := now
	if op.FinishedAt != nil {
		finished = *op.FinishedAt
	}
	switch op.Phase {
	case "Failed", "Error":
		return StateBlocked, op.Message, finished
	case "Succeeded":
	default:
		switch {
		case op.RetryCount > 0:
			return StateRetrying, op.Message, now
		case op.BackingUp:
			return StateBackingUp, op.Message, now
		}
		return StateRollingOut, op.Message, now
	}
	since := now.Sub(finished)
	switch {
	case since < SettleDelay:
		return StateRollingOut, "synced, waiting for Argo CD to report health", now
	case a.Health == "" || a.Health == "Healthy" || a.Health == "Suspended":
		return StateApplied, "", now
	case a.Health == "Degraded":
		return StateFailed, "Argo CD reports Degraded", now
	case since > RolloutTimeout:
		return StateFailed, fmt.Sprintf("still %s %d minutes after the sync", a.Health, int(RolloutTimeout/time.Minute)), now
	}
	return StateRollingOut, "synced, Argo CD reports " + a.Health, now
}

// Fold joins a release to the one before it when both come from the same
// commit: Argo CD applied a newer revision of the repository that changed
// nothing in this app. It returns the joined list and the IDs that went away.
func Fold(list []Release) (out []Release, gone []string) {
	for _, b := range list {
		if n := len(out); n > 0 && sameChange(out[n-1], b) {
			a := &out[n-1]
			a.Revisions = append(append(a.Revisions, b.Revision), b.Revisions...)
			if len(a.Revisions) > maxRevisions {
				a.Revisions = a.Revisions[len(a.Revisions)-maxRevisions:]
			}
			a.addEvent(Event{At: b.StartedAt, State: EventSynced, Actor: b.starter(), Detail: "synced again at " + shortRevision(b.Revision) + ", which changed nothing in this app"})
			a.State, a.Message, a.Retry, a.LastSyncAt = b.State, b.Message, b.Retry, b.LastSyncAt
			if len(b.Images) > 0 {
				a.Images = b.Images
			}
			if b.Check != nil || a.Check != nil && a.Check.State == CheckReplaced {
				a.Check = b.Check
			}
			if b.UpdatedAt.After(a.UpdatedAt) {
				a.UpdatedAt = b.UpdatedAt
			}
			gone = append(gone, b.ID)
			continue
		}
		out = append(out, b)
	}
	return out, gone
}

func sameChange(a, b Release) bool {
	return a.Merged != nil && b.Merged != nil && a.Merged.SHA != "" && a.Merged.SHA == b.Merged.SHA
}

func (r *Release) starter() string {
	for _, e := range r.Events {
		if e.State != EventMerged {
			return e.Actor
		}
	}
	return ActorArgo
}

// Settle closes releases a later one replaced: superseded when they had not
// finished, reverted when the later one is a rollback. Their checks end too.
func Settle(list []Release) {
	for i := 0; i+1 < len(list); i++ {
		if c := list[i].Check; c.open() {
			replaced := *c
			replaced.State = CheckReplaced
			list[i].Check = &replaced
		}
		if r := &list[i]; r.State.Active() || r.State == StateBlocked {
			next := list[i+1]
			r.State = StateSuperseded
			r.addEvent(Event{At: next.StartedAt, State: string(StateSuperseded), Actor: next.starter(), Detail: "replaced by " + next.ID})
		}
	}
	for i := 1; i < len(list); i++ {
		m := list[i].Merged
		if m == nil || m.Kind != KindRollback {
			continue
		}
		target := i - 1
		for j := i - 1; j >= 0 && m.RollbackOf != 0; j-- {
			if list[j].Merged != nil && list[j].Merged.PR == m.RollbackOf {
				target = j
				break
			}
		}
		if r := &list[target]; r.State != StateReverted {
			r.State = StateReverted
			r.addEvent(Event{At: m.At, State: string(StateReverted), Actor: m.By, Detail: rollbackDetail(*m)})
		}
	}
}

func rollbackDetail(m Merge) string {
	if m.PR == 0 {
		return "rolled back by commit " + shortRevision(m.SHA)
	}
	return fmt.Sprintf("rolled back by #%d", m.PR)
}

// Attribute records which merge a release came from, as its first event.
func (r *Release) Attribute(m Merge) {
	r.Merged = &m
	detail := m.Title
	if m.PR != 0 {
		detail = strings.TrimSpace(fmt.Sprintf("#%d %s", m.PR, m.Title))
	}
	r.Events = append([]Event{{At: m.At, State: EventMerged, Actor: m.By, Detail: detail}}, r.Events...)
}

// Expired splits off the oldest releases beyond KeepPerApp.
func Expired(list []Release) (keep []Release, gone []string) {
	n := max(len(list)-KeepPerApp, 0)
	for _, r := range list[:n] {
		gone = append(gone, r.ID)
	}
	return list[n:], gone
}
