package release

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/fattyatom/clusterdeck/internal/gitops"
	"github.com/fattyatom/clusterdeck/internal/kube"
	"github.com/fattyatom/clusterdeck/internal/platform"
	"github.com/fattyatom/clusterdeck/internal/verify"
)

const EventRollbackAsked = "rollback-asked"

const (
	// PlanRollback puts git back on an earlier release, with its data if wanted.
	PlanRollback = "rollback"
	// PlanRestore puts back only the data: a rollback in git already happened.
	PlanRestore = "restore"
)

type Git interface {
	RollBack(ctx context.Context, req gitops.RestoreRequest) (*gitops.PullRequest, error)
}

// Plan is what a rollback of a release would do, for a person to confirm.
type Plan struct {
	Release  string
	Kind     string
	App      string
	Env      string
	To       Target
	Snapshot *Snapshot
	NoData   string
	WithData bool
	Confirm  string
	Checked  verify.State

	from string
}

type Target struct {
	ID       string
	Revision string
	Images   []string
}

type Snapshot struct {
	File    string
	TakenAt time.Time
}

// Offer is what the Releases page may offer for a release.
type Offer struct {
	Kind      string `json:"kind"`
	To        string `json:"to"`
	Namespace string `json:"namespace"`
	// CanAct says that the user asking may act on it. The server sets it for each request.
	CanAct bool `json:"canAct"`
}

func refuse(format string, args ...any) error {
	return fmt.Errorf("%w: %s", kube.ErrInvalid, fmt.Sprintf(format, args...))
}

// ranWell says whether a release may be gone back to: it ran, was not rolled
// back, and its checks did not fail.
func (r *Release) ranWell() bool {
	return r.State == StateApplied && (r.Check == nil || r.Check.State != verify.Failed)
}

func (r *Release) hasShort(revision string) bool {
	return strings.HasPrefix(r.Revision, revision) || slices.ContainsFunc(r.Revisions, func(s string) bool { return strings.HasPrefix(s, revision) })
}

func (r *Release) isRollback() bool {
	return r.Merged != nil && (r.Merged.Kind == KindRollback || r.Merged.Kind == KindRestore)
}

// synced says that Argo CD is done with a release, also when the app does not start.
// Until its backup is known, a rollback may still be bringing data back.
func (r *Release) synced() bool {
	return r.State == StateApplied || r.State == StateFailed ||
		r.State == StateRollingOut && strings.HasPrefix(r.Message, notHealthyYet) && r.Backup != nil
}

// planFor decides what rolling back the release at i means. The list is one
// application's, oldest first.
func planFor(list []Release, i int) (Plan, error) {
	x, last := list[i], len(list)-1
	p := Plan{Release: x.ID, App: x.App, Env: x.Env, Confirm: x.Env + "/" + x.App}
	if x.State == StateReverted {
		r := list[last]
		switch {
		case i != last-1 || !r.isRollback() || !r.synced():
			return p, refuse("only the release that was just rolled back can have its data restored")
		case x.Restored != nil || r.Backup != nil && r.Backup.State == BackupReplaced:
			return p, refuse("its data was already restored")
		}
		j := i - 1
		if back := r.Merged.BackTo; back != "" {
			for j >= 0 && !list[j].hasShort(back) {
				j--
			}
			if j < 0 {
				return p, refuse("the release it went back to is no longer recorded")
			}
		}
		snapshot, reason := snapshotBefore(list[j+1 : i+1])
		if snapshot == nil {
			return p, refuse("%s", reason)
		}
		p.Kind, p.To, p.from, p.WithData = PlanRestore, Target{r.ID, r.Revision, r.Images}, r.Revision, true
		p.Snapshot = snapshot
		return p, nil
	}
	switch {
	case i != last:
		return p, refuse("only an application's latest release can be rolled back")
	case x.isRollback():
		return p, refuse("it is a rollback itself")
	case x.State == StateBackingUp:
		return p, refuse("its backup is still running")
	}
	j := i - 1
	for j >= 0 && !list[j].ranWell() {
		j--
	}
	if j < 0 {
		return p, refuse("there is no earlier release that ran well")
	}
	t := list[j]
	p.Kind, p.To, p.from = PlanRollback, Target{t.ID, t.Revision, t.Images}, x.Revision
	if t.Check != nil {
		p.Checked = t.Check.State
	}
	p.Snapshot, p.NoData = snapshotBefore(list[j+1 : i+1])
	// A blocked release may never have touched the data, so restoring it is a choice, not the default.
	p.WithData = p.Snapshot != nil && x.State != StateBlocked
	return p, nil
}

// snapshotBefore finds the data as the release before these left it: the first
// snapshot any of them took, unless one before it may have changed data unsaved.
func snapshotBefore(list []Release) (*Snapshot, string) {
	for _, r := range list {
		state := BackupUnknown
		if r.Backup != nil {
			state = r.Backup.State
		}
		switch state {
		case BackupSaved:
			return &Snapshot{r.Backup.File, r.Backup.TakenAt}, ""
		case BackupNotNeeded:
		case BackupFailed:
			// The hook stops the sync, so this release changed nothing.
		case BackupNoHook:
			return nil, "this app takes no backup before a release"
		default:
			return nil, "no backup is known from before " + r.ID
		}
	}
	return nil, "no release since then changed the app's image or configuration"
}

// own returns the releases of one application this instance records, oldest first.
func (r *Recorder) own(application string) []Release {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []Release
	for _, rel := range r.view {
		if rel.Env == r.Env && rel.Application == application {
			out = append(out, rel)
		}
	}
	slices.Reverse(out)
	return out
}

func (r *Recorder) canRollBack() bool {
	return r.Git != nil && r.Cluster != nil && r.Promotions.Configured()
}

func (r *Recorder) offers(applications []string) map[string]Offer {
	out := map[string]Offer{}
	if !r.canRollBack() {
		return out
	}
	for _, name := range applications {
		r.mu.Lock()
		a, ok := r.apps[name]
		r.mu.Unlock()
		if !ok || !r.Promotions.Owns(a.Source) {
			continue
		}
		list := r.own(name)
		for i := range list {
			if p, err := planFor(list, i); err == nil {
				out[p.Release] = Offer{Kind: p.Kind, To: p.To.Revision, Namespace: a.Destination}
			}
		}
	}
	return out
}

func (r *Recorder) plan(id string) (Plan, []Release, kube.ArgoApplication, error) {
	var a kube.ArgoApplication
	if !r.canRollBack() {
		return Plan{}, nil, a, refuse("rolling back releases needs RELEASES_REPO and GitHub credentials")
	}
	application := ""
	r.mu.Lock()
	for _, rel := range r.view {
		if rel.ID == id {
			application = rel.Application
		}
	}
	a, ok := r.apps[application]
	r.mu.Unlock()
	if !ok || !r.Promotions.Owns(a.Source) {
		return Plan{}, nil, a, refuse("%q is not a release this clusterdeck can roll back", id)
	}
	list := r.own(application)
	i := slices.IndexFunc(list, func(rel Release) bool { return rel.ID == id })
	if i < 0 {
		return Plan{}, nil, a, refuse("%q is no longer recorded", id)
	}
	p, err := planFor(list, i)
	return p, list, a, err
}

// Plan says what rolling back a release would do, without doing it.
func (r *Recorder) Plan(id string) (Plan, error) {
	p, _, _, err := r.plan(id)
	return p, err
}

// Ask turns a plan into what the rollback dialog shows.
func (p Plan) Ask() platform.RollbackPlan {
	v := platform.Version{
		ID: p.To.ID, Name: revisionLabel(p.To.Revision), Images: p.To.Images, Chosen: true,
		Merge: "clusterdeck opens a pull request in git and merges it right away. Argo CD then applies it.",
	}
	out := platform.RollbackPlan{Title: "Roll back", Confirm: p.Confirm}
	restore := p.Kind == PlanRestore
	if restore {
		out.Title = "Restore data"
		v.Name, v.Title, v.Images = "Stay on "+v.Name, "and only bring back the data", nil
	} else {
		v.Data = append(v.Data, platform.KeepData(!p.WithData))
		if p.Checked != verify.Good {
			v.Warning = "The health checks never confirmed that " + v.Name + " ran well."
		}
	}
	if p.Snapshot != nil {
		d := platform.OldData(p.Snapshot.File, "From before this release", p.Snapshot.TakenAt, restore)
		d.Chosen = p.WithData
		v.Data = append(v.Data, d)
	} else {
		v.DataNote = "Its data can't go back: " + p.NoData + "."
	}
	out.Versions = []platform.Version{v}
	return out
}

// Rollback opens the pull request of a plan a person confirmed, and merges it.
func (r *Recorder) Rollback(ctx context.Context, id string, req platform.RollbackRequest, user string) (string, error) {
	if user == "" {
		return "", fmt.Errorf("%w: a rollback needs a person to ask for it", kube.ErrForbidden)
	}
	if !r.acting.TryLock() {
		return "", refuse("another rollback is being opened; try again in a moment")
	}
	defer r.acting.Unlock()

	p, list, a, err := r.plan(id)
	if err != nil {
		return "", err
	}
	switch {
	case req.Confirm != p.Confirm:
		return "", refuse("type %s to confirm", p.Confirm)
	case req.To != p.To.ID, req.Data != "" && (p.Snapshot == nil || p.Snapshot.File != req.Data):
		return "", refuse("the releases changed since you opened this; look again")
	case p.Kind == PlanRestore && req.Data == "":
		return "", refuse("there is only data to restore")
	}
	return r.carryOut(ctx, p, list[len(list)-1], a, req.Data != "", user, "")
}

// carryOut opens the pull request of a plan and merges it. Only an automatic
// rollback has a reason. The caller holds acting.
func (r *Recorder) carryOut(ctx context.Context, p Plan, current Release, a kube.ArgoApplication, data bool, user, reason string) (string, error) {
	if err := r.Cluster.CheckActions(a.Destination); err != nil {
		return "", err
	}
	if err := r.nothingElseMoves(ctx, a, current); err != nil {
		return "", err
	}

	id := p.Release
	git := gitops.RestoreRequest{Request: gitops.Request{App: a.Name, Source: *a.Source, FromRevision: p.from, ToRevision: p.To.Revision, User: user, Auto: reason != "", Reason: reason}}
	if data {
		git.ReleaseID, git.Snapshot, git.DataOnly = p.Release, p.Snapshot.File, p.Kind == PlanRestore
	}
	if git.DataOnly {
		git.ToRevision = ""
	}
	pr, err := r.Git.RollBack(ctx, git)
	if gitops.Refused(err) {
		return "", refuse("%v", err)
	}
	if err != nil {
		return "", err
	}

	what := "back to " + shortRevision(p.To.Revision)
	switch {
	case p.Kind == PlanRestore:
		what = "restore data from " + p.Snapshot.File
	case data:
		what += ", with the data from " + p.Snapshot.File
	}
	if pr.Existing {
		return fmt.Sprintf("Pull request #%d already asks for this, so nothing was merged. Check it and merge it there: %s", pr.Number, pr.URL), nil
	}
	if pr.Unmerged != "" {
		r.note(id, Event{At: r.now(), State: EventRollbackAsked, Actor: user, Detail: fmt.Sprintf("#%d opened, not merged: %s", pr.Number, what)})
		r.warn("rollback pull request not merged", "release", id, "pull_request", pr.URL, "error", pr.Unmerged)
		return fmt.Sprintf("Opened pull request #%d, but it is not merged: %s. Nothing changes until you merge it: %s", pr.Number, pr.Unmerged, pr.URL), nil
	}
	r.note(id, Event{At: r.now(), State: EventRollbackAsked, Actor: user, Detail: fmt.Sprintf("#%d merged: %s", pr.Number, what)})
	return fmt.Sprintf("Merged pull request #%d. Argo CD applies it at its next sync, within a few minutes: %s", pr.Number, pr.URL), nil
}

// nothingElseMoves refuses when git already holds a newer change to the app,
// which the merge would undo unseen, or pin-promoter is rolling it back.
func (r *Recorder) nothingElseMoves(ctx context.Context, a kube.ArgoApplication, current Release) error {
	if current.Merged == nil {
		return refuse("which merge the current release came from is not known yet; try again in a few minutes")
	}
	branch := a.Source.TargetRevision
	if branch == "" || branch == "HEAD" {
		branch = r.Promotions.branch()
	}
	newest, err := r.Promotions.MergeFor(ctx, *a.Source, branch)
	if err != nil {
		return fmt.Errorf("the newest change could not be read: %w", err)
	}
	seen := current.Merged
	if (newest == nil || newest.SHA != seen.SHA) && a.Sync == "Synced" {
		// In sync without a release: what was merged since changes nothing in the cluster.
		if seen, err = r.Promotions.MergeFor(ctx, *a.Source, a.Revision); err != nil {
			return fmt.Errorf("the change Argo CD is in sync with could not be read: %w", err)
		}
	}
	if newest == nil || seen == nil || newest.SHA != seen.SHA {
		return refuse("git has a newer change to this app that is not a release yet; wait for Argo CD to apply it")
	}
	open, err := r.Promotions.OpenRollback(ctx, a.Name, current.App, current.Env)
	if err != nil {
		return fmt.Errorf("open pull requests could not be read: %w", err)
	}
	if open != nil {
		return refuse("pull request #%d already takes this app back; merge or close it first: %s", open.PR, open.URL)
	}
	return nil
}

func (r *Recorder) note(id string, e Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.notes == nil {
		r.notes = map[string][]Event{}
	}
	r.notes[id] = append(r.notes[id], e)
}

// takeNotes adds what people asked for since the last pass to the timelines.
func (r *Recorder) takeNotes(lists map[string][]Release) {
	r.mu.Lock()
	notes := r.notes
	r.notes = nil
	r.mu.Unlock()
	for _, list := range lists {
		for i := range list {
			for _, e := range notes[list[i].ID] {
				list[i].addEvent(e)
			}
		}
	}
}
