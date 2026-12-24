package release

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"sort"
	"sync"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/fattyatom/clusterdeck/internal/kube"
	"github.com/fattyatom/clusterdeck/internal/verify"
)

var ErrNotConfigured = errors.New("releases are not recorded: set RELEASES_ENV and RELEASES_NAMESPACE")

const (
	DefaultInterval = 15 * time.Second
	recentWindow    = 24 * time.Hour
	lookupsPerPass  = 5
	lookupRetry     = 10 * time.Minute
)

// Recorder follows Argo CD and keeps a release per merge for one environment.
// The other environment's records are written by the clusterdeck that owns it,
// in PeerNamespace, and are only read here.
type Recorder struct {
	Argo          ArgoLister
	Promotions    *Promotions
	Store         Store
	Env           string
	Namespace     string
	PeerNamespace string
	Logger        *slog.Logger
	Now           func() time.Time

	// Checker judges applied releases; without one they stay "applied".
	Checker   Checker
	Workloads Workloads
	// Statuses publishes each verdict on the merge commit, linking to PublicURL.
	Statuses  Statuses
	PublicURL string
	// Cluster reads the backup hooks. With Git, releases can be rolled back.
	Cluster Cluster
	Git     Git

	// Auto names the applications whose failed releases are rolled back without
	// a person. It only works in testing.
	Auto []string

	acting  sync.Mutex
	tried   map[string]time.Time // when an automatic rollback was last tried, by release
	passing sync.Mutex
	unsaved map[string]Release
	asked   map[string]time.Time

	statusRetryAt time.Time
	statusNotice  string

	mu      sync.Mutex
	view    []Release
	notices []string
	at      time.Time
	apps    map[string]kube.ArgoApplication
	stuck   []Row
	notes   map[string][]Event
}

type List struct {
	Env         string    `json:"env"`
	Releases    []Shown   `json:"releases"`
	Notices     []string  `json:"notices"`
	GeneratedAt time.Time `json:"generatedAt"`
	// Offers names, by release, the rollback a person may ask for here.
	Offers map[string]Offer `json:"offers"`
}

// Activity is what is moving now, or did in the last day.
type Activity struct {
	List
	// Lines is all of it as the Activity page shows it, in order.
	Lines  []Line `json:"lines"`
	Queued []Row  `json:"queued"`
	Merged []Row  `json:"merged"`
	// Unsettled are the applications Argo CD reports as not synced or not
	// healthy, except those whose newest release already says so.
	Unsettled []Row `json:"unsettled"`
	// PullsAt is when Queued and Merged were read, if they were yet.
	PullsAt *time.Time `json:"pullsAt,omitempty"`
	// Refreshing says newer ones are on their way: ask again shortly.
	Refreshing bool `json:"refreshing"`
}

func (r *Recorder) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// Run records until the context ends.
func (r *Recorder) Run(ctx context.Context, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		r.pass(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (r *Recorder) pass(ctx context.Context) {
	if r.Pass(ctx) {
		r.RollBackFailed(ctx)
	}
}

// Pass brings every release up to date once. What it could not read or save
// becomes a notice: the pages keep showing the last known state, and read is
// false when that is old news.
func (r *Recorder) Pass(ctx context.Context) (read bool) {
	r.passing.Lock()
	defer r.passing.Unlock()
	now := r.now()
	var n notices

	apps, err := r.Argo.ArgoApplications(ctx)
	if err != nil {
		r.keep("Argo CD Applications could not be read: " + err.Error())
		return false
	}
	stored, err := r.Store.List(ctx, r.Namespace)
	if err != nil {
		r.keep("release records could not be read: " + err.Error())
		return false
	}

	saved := map[string]Stored{}
	byApplication := map[string][]Release{}
	for _, s := range stored {
		if s.Release.Env != r.Env {
			continue
		}
		saved[s.Release.ID] = s
		if _, newer := r.unsaved[s.Release.ID]; !newer {
			byApplication[s.Release.Application] = append(byApplication[s.Release.Application], s.Release)
		}
	}
	for _, rel := range r.unsaved {
		byApplication[rel.Application] = append(byApplication[rel.Application], rel)
	}

	owned := map[string]kube.ArgoApplication{}
	for _, a := range apps {
		if _, env := Identify(a); env == r.Env {
			owned[a.Name] = a
			byApplication[a.Name] = Observe(a, byApplication[a.Name], now)
		}
	}
	r.attribute(ctx, now, owned, byApplication, &n)

	var keep []Release
	var gone []string
	for name, list := range byApplication {
		sortOldestFirst(list)
		list, folded := Fold(list)
		Settle(list)
		list, expired := Expired(list)
		byApplication[name] = list
		gone = append(append(gone, folded...), expired...)
	}
	r.takeNotes(byApplication)
	r.readHooks(ctx, now, owned, byApplication, &n)
	r.runChecks(ctx, now, owned, byApplication)
	for _, list := range byApplication {
		keep = append(keep, list...)
	}
	r.publishStatuses(ctx, now, owned, keep, &n)

	view := slices.Clone(keep)
	if r.PeerNamespace != "" {
		peer, err := r.Store.List(ctx, r.PeerNamespace)
		if err != nil {
			n.add("the other environment's releases could not be read: " + err.Error())
		}
		for _, s := range peer {
			if s.Release.Env != r.Env {
				view = append(view, s.Release)
			}
		}
	}
	sort.SliceStable(view, func(i, j int) bool { return view[i].StartedAt.After(view[j].StartedAt) })
	r.mu.Lock()
	r.apps, r.stuck = owned, unsettledRows(apps, view)
	r.mu.Unlock()
	r.publish(view, n.list, now)

	if err := r.save(ctx, keep, gone, saved); err != nil {
		r.warn("release records not saved", "error", err.Error())
		n.add("records not saved, so they are lost when clusterdeck restarts: " + err.Error())
		r.publish(view, n.list, now)
	}
	return true
}

// attribute asks GitHub which merge the releases without one came from, newest
// first and a few per pass, so a first start does not spend the rate limit.
func (r *Recorder) attribute(ctx context.Context, now time.Time, owned map[string]kube.ArgoApplication, lists map[string][]Release, n *notices) {
	var open []*Release
	for name, a := range owned {
		if !r.Promotions.Owns(a.Source) {
			continue
		}
		for i := range lists[name] {
			if rel := &lists[name][i]; rel.Merged == nil && now.Sub(r.asked[rel.ID]) >= lookupRetry {
				open = append(open, rel)
			}
		}
	}
	sort.Slice(open, func(i, j int) bool { return open[i].StartedAt.After(open[j].StartedAt) })
	if r.asked == nil {
		r.asked = map[string]time.Time{}
	}
	for id, at := range r.asked {
		if now.Sub(at) >= lookupRetry {
			delete(r.asked, id)
		}
	}
	for _, rel := range open[:min(len(open), lookupsPerPass)] {
		r.asked[rel.ID] = now
		m, err := r.Promotions.MergeFor(ctx, *owned[rel.Application].Source, rel.Revision)
		if err != nil {
			n.add("who merged a release could not be read: " + err.Error())
			return
		}
		if m != nil {
			rel.Attribute(*m)
		}
	}
}

func (r *Recorder) save(ctx context.Context, keep []Release, gone []string, saved map[string]Stored) error {
	r.unsaved = map[string]Release{}
	var failed error
	for _, id := range gone {
		if _, ok := saved[id]; !ok {
			continue
		}
		if err := r.Store.Delete(ctx, r.Namespace, id); err != nil && !apierrors.IsNotFound(err) {
			failed = err
			break
		}
	}
	for _, rel := range keep {
		var old *Stored
		if s, ok := saved[rel.ID]; ok {
			if same(s.Release, rel) {
				continue
			}
			old = &s
		}
		if failed == nil {
			err := r.Store.Save(ctx, r.Namespace, rel, old)
			if err == nil {
				continue
			}
			if apierrors.IsConflict(err) || apierrors.IsAlreadyExists(err) {
				continue
			}
			failed = err
		}
		r.unsaved[rel.ID] = rel
	}
	return failed
}

// same compares records as they are stored, where empty and missing are alike.
func same(a, b Release) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

func (r *Recorder) publish(view []Release, notices []string, at time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.view, r.notices, r.at = view, slices.Clone(notices), at
}

func (r *Recorder) keep(notice string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.notices = []string{notice}
}

func (r *Recorder) list(want func(Release) bool) List {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := List{Env: r.Env, Releases: []Shown{}, Notices: append([]string{}, r.notices...), GeneratedAt: r.at}
	for _, rel := range shown(r.view, r.now()) {
		if want(rel.Release) {
			out.Releases = append(out.Releases, rel)
		}
	}
	return out
}

// Releases returns the records of some Argo CD Applications, newest first.
func (r *Recorder) Releases(applications []string) List {
	out := r.list(func(rel Release) bool { return slices.Contains(applications, rel.Application) })
	out.Offers = r.offers(applications)
	return out
}

// Activity answers from memory: it never waits for GitHub or the cluster.
func (r *Recorder) Activity(context.Context) Activity {
	out := r.recent()
	out.Lines = out.lines()
	return out
}

func (r *Recorder) recent() Activity {
	since := r.now().Add(-recentWindow)
	out := Activity{Queued: []Row{}, Merged: []Row{}, List: r.list(func(rel Release) bool {
		switch rel.State {
		case StateSuperseded:
			return false
		case StateApplied, StateReverted:
			if rel.State == StateApplied && (rel.Check.open() || rel.Check != nil && rel.Check.State == verify.Failed) {
				return true
			}
			return rel.UpdatedAt.After(since)
		}
		return true
	})}
	r.mu.Lock()
	out.Unsettled = append([]Row{}, r.stuck...)
	r.mu.Unlock()
	if !r.Promotions.Configured() {
		return out
	}
	rows, refreshing := r.Promotions.Latest(r.Argo)
	out.Refreshing = refreshing
	if rows == nil {
		return out
	}
	out.PullsAt = &rows.At
	out.Queued = append(out.Queued, rows.Open...)
	out.Merged = append(out.Merged, rows.Merged...)
	out.Notices = append(out.Notices, rows.Notices...)
	return out
}
