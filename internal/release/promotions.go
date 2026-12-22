package release

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fattyatom/clusterdeck/internal/gitops"
	"github.com/fattyatom/clusterdeck/internal/kube"
)

const (
	LabelPromotion       = "pin-promotion"
	LabelRollback        = "pin-rollback"
	LabelFolderPromotion = "folder-promotion"
	LabelNeedsHuman      = "needs-human"
	LabelWatchOK         = "watch-ok"
	LabelRolledBack      = "rolled-back"

	HealthContext    = "pin-promoter/testing-health"
	CICheck          = "ci-ok"
	CIFallbackCheck  = "ci-ok-fallback"
	WatchGrace       = 15 * time.Minute
	DefaultCacheTTL  = 60 * time.Second
	refreshTimeout   = 2 * time.Minute
	maxBumpCommits   = 10
	maxBumpCacheSize = 2000

	MissingStatuses = "missing permission: Commit statuses read"
	MissingActions  = "missing permission: Actions read"
)

const (
	KindPromotion = "promotion"
	KindRollback  = "rollback"
	// KindRestore puts data back and leaves the release as it is.
	KindRestore = "restore"
	KindSync    = "sync"

	WaitSoak   = "soak"
	WaitHealth = "health"
	WaitCI     = "CI"
	WaitHuman  = "human"
	WaitMerge  = "merge"
	WaitWatch  = "watch"
	WaitSync   = "sync"
)

var metaRE = regexp.MustCompile(`(?s)<!--\s*pin-promoter:(\{.*?\})\s*-->`)

type Argo struct {
	Namespace   string `json:"namespace,omitempty"`
	Application string `json:"application"`
	Sync        string `json:"sync"`
	Health      string `json:"health"`
	Revision    string `json:"revision"`
}

type Row struct {
	App             string     `json:"app"`
	Env             string     `json:"env"`
	Kind            string     `json:"kind"`
	PR              int        `json:"pr,omitempty"`
	URL             string     `json:"url,omitempty"`
	Title           string     `json:"title,omitempty"`
	From            string     `json:"from"`
	To              string     `json:"to"`
	Health          string     `json:"health"`
	HealthDetail    string     `json:"health_detail,omitempty"`
	CI              string     `json:"ci"`
	CIDetail        string     `json:"ci_detail,omitempty"`
	SoakRemainingS  *int64     `json:"soak_remaining_s"`
	WatchRemainingS *int64     `json:"watch_remaining_s"`
	Argo            *Argo      `json:"argo"`
	WaitingOn       string     `json:"waiting_on"`
	Since           *time.Time `json:"since,omitempty"`
	Notes           []string   `json:"notes,omitempty"`
}

type GitHub interface {
	Get(ctx context.Context, path string, out any) error
}

type ArgoLister interface {
	ArgoApplications(ctx context.Context) ([]kube.ArgoApplication, error)
}

// Promotions reads pin-promoter's pull requests from GitHub. One value is shared
// by every view, so they spend the rate limit once per TTL.
type Promotions struct {
	GitHub GitHub
	Owner  string
	Repo   string
	Branch string
	Soak   time.Duration
	Watch  time.Duration
	TTL    time.Duration
	Now    func() time.Time

	reading sync.Mutex // held while GitHub is asked; guards bumps
	bumps   map[string]*time.Time

	mu         sync.Mutex
	cached     *PromotionRows
	refreshing chan struct{} // closed when the background refresh ends; nil without one
}

type PromotionRows struct {
	Open    []Row
	Merged  []Row
	Notices []string
	At      time.Time
}

func (s *Promotions) Configured() bool {
	return s != nil && s.GitHub != nil && s.Owner != "" && s.Repo != ""
}

func (s *Promotions) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Promotions) fresh(rows *PromotionRows) bool {
	ttl := s.TTL
	if ttl <= 0 {
		ttl = DefaultCacheTTL
	}
	return rows != nil && s.now().Sub(rows.At) < ttl
}

func (s *Promotions) last() *PromotionRows {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cached
}

// Latest returns the last rows read, nil before the first read, and never waits
// for GitHub: rows older than the TTL are refreshed in the background.
func (s *Promotions) Latest(argo ArgoLister) (rows *PromotionRows, refreshing bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fresh(s.cached) {
		return s.cached, false
	}
	if s.refreshing == nil {
		done := make(chan struct{})
		s.refreshing = done
		go func() {
			defer func() {
				s.mu.Lock()
				defer s.mu.Unlock()
				s.refreshing = nil
				close(done)
			}()
			ctx, cancel := context.WithTimeout(context.Background(), refreshTimeout)
			defer cancel()
			apps, err := argo.ArgoApplications(ctx)
			if err != nil {
				apps = nil
			}
			s.Rows(ctx, apps)
		}()
	}
	return s.cached, true
}

// Rows returns rows no older than the TTL, and waits for GitHub to get them.
func (s *Promotions) Rows(ctx context.Context, apps []kube.ArgoApplication) *PromotionRows {
	s.reading.Lock()
	defer s.reading.Unlock()
	if rows := s.last(); s.fresh(rows) {
		return rows
	}
	// The rows are shared, so a viewer who leaves must not cut the read short.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), refreshTimeout)
	defer cancel()
	now := s.now()
	argoByName := map[string]kube.ArgoApplication{}
	for _, a := range apps {
		argoByName[a.Name] = a
	}
	var n notices
	out := &PromotionRows{At: now}
	out.Open = s.openRows(ctx, now, argoByName, &n)
	out.Merged = s.mergedRows(ctx, now, argoByName, &n)
	out.Notices = n.list
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cached = out
	return out
}

type notices struct {
	seen map[string]bool
	list []string
}

func (n *notices) add(msg string) {
	if n.seen == nil {
		n.seen = map[string]bool{}
	}
	if !n.seen[msg] {
		n.seen[msg] = true
		n.list = append(n.list, msg)
	}
}

type label struct {
	Name string `json:"name"`
}

type pull struct {
	Number         int        `json:"number"`
	Title          string     `json:"title"`
	HTMLURL        string     `json:"html_url"`
	Body           string     `json:"body"`
	CreatedAt      *time.Time `json:"created_at"`
	MergedAt       *time.Time `json:"merged_at"`
	MergeCommitSHA string     `json:"merge_commit_sha"`
	Labels         []label    `json:"labels"`
	Head           struct {
		SHA string `json:"sha"`
		Ref string `json:"ref"`
	} `json:"head"`
	MergedBy struct {
		Login string `json:"login"`
	} `json:"merged_by"`
}

func (p pull) labels() map[string]bool {
	out := map[string]bool{}
	for _, l := range p.Labels {
		out[l.Name] = true
	}
	return out
}

type Meta struct {
	Repo         string `json:"repo"`
	Slug         string `json:"slug"`
	NewTag       string `json:"new_tag"`
	OldTag       string `json:"old_tag"`
	Path         string `json:"path"`
	Source       string `json:"source"`
	Cls          string `json:"cls"`
	Rollback     int    `json:"rollback"`
	Mode         string `json:"mode"`
	App          string `json:"app"`
	SourceCommit string `json:"source_commit"`
}

func ParseMeta(body string) *Meta {
	m := metaRE.FindStringSubmatch(body)
	if m == nil {
		return nil
	}
	var meta Meta
	if err := json.Unmarshal([]byte(m[1]), &meta); err != nil {
		return nil
	}
	return &meta
}

func AppEnv(p string) (app, env string) {
	parts := strings.Split(strings.Trim(p, "/"), "/")
	for i := len(parts) - 1; i > 0; i-- {
		if parts[i] == "production" || parts[i] == "testing" {
			return parts[i-1], parts[i]
		}
	}
	return "", ""
}

func isKustomization(p string) bool {
	b := path.Base(p)
	return b == "kustomization.yaml" || b == "kustomization.yml" || b == "Kustomization"
}

func ShortSHA(s string) string {
	if len(s) > 7 {
		return s[:7]
	}
	return s
}

func secondsPtr(d time.Duration) *int64 {
	v := int64(d / time.Second)
	if v < 0 {
		v = 0
	}
	return &v
}

func (s *Promotions) repoPath() string { return "/repos/" + s.Owner + "/" + s.Repo }

func (s *Promotions) branch() string {
	if s.Branch == "" {
		return "main"
	}
	return s.Branch
}

func (s *Promotions) rowFor(p pull, meta *Meta, labels map[string]bool) Row {
	r := Row{PR: p.Number, URL: p.HTMLURL, Title: p.Title, Kind: KindPromotion}
	if labels[LabelRollback] || (meta != nil && meta.Rollback != 0) {
		r.Kind = KindRollback
	}
	if meta != nil {
		if meta.Mode == "folder" {
			r.App, r.Env = meta.App, "production"
			r.To = ShortSHA(meta.SourceCommit)
		} else {
			r.App, r.Env = AppEnv(meta.Path)
			r.From, r.To = meta.OldTag, meta.NewTag
		}
		if r.App == "" {
			r.App = meta.Slug
		}
	}
	if r.App == "" {
		r.App = p.Title
	}
	if r.Env == "" {
		r.Env = "production"
	}
	return r
}

func attachArgo(r *Row, argoByName map[string]kube.ArgoApplication) *kube.ArgoApplication {
	name := r.App
	if r.Env != "production" {
		name = r.App + "-" + r.Env
	}
	a, ok := argoByName[name]
	if !ok {
		return nil
	}
	r.Argo = &Argo{Application: a.Name, Sync: a.Sync, Health: a.Health, Revision: a.Revision}
	return &a
}

func (s *Promotions) openRows(ctx context.Context, now time.Time, argoByName map[string]kube.ArgoApplication, n *notices) []Row {
	q := url.Values{"state": {"open"}, "base": {s.branch()}, "per_page": {"100"}}
	var pulls []pull
	if err := s.GitHub.Get(ctx, s.repoPath()+"/pulls?"+q.Encode(), &pulls); err != nil {
		n.add("open pull requests could not be read: " + err.Error())
		return nil
	}
	var rows []Row
	for _, p := range pulls {
		labels := p.labels()
		if !labels[LabelPromotion] && !labels[LabelRollback] && !labels[LabelFolderPromotion] {
			continue
		}
		meta := ParseMeta(p.Body)
		r := s.rowFor(p, meta, labels)
		r.Since = p.CreatedAt
		attachArgo(&r, argoByName)

		r.Health, r.HealthDetail, r.CI, r.CIDetail = "unknown", "", "unknown", ""
		if p.Head.SHA != "" {
			statuses, err := s.statuses(ctx, p.Head.SHA)
			if err != nil {
				r.Notes = append(r.Notes, s.permissionNote(err, MissingStatuses, "commit statuses", n))
			} else {
				r.Health, r.HealthDetail = healthOf(statuses)
			}
			jobs, jerr := s.jobs(ctx, p.Head.SHA)
			if jerr != nil {
				r.Notes = append(r.Notes, s.permissionNote(jerr, MissingActions, "Actions runs", n))
			}
			if err == nil && jerr == nil {
				r.CI, r.CIDetail = CIState(statuses, jobs)
			}
		}

		if r.Kind == KindPromotion && meta != nil {
			if at, err := s.bumpTime(ctx, meta); err != nil {
				r.Notes = append(r.Notes, "soak unknown: "+err.Error())
			} else if at != nil {
				r.SoakRemainingS = secondsPtr(s.Soak - now.Sub(*at))
			} else {
				r.Notes = append(r.Notes, "soak unknown: the bump was not found in the testing file's recent history")
			}
		}
		r.WaitingOn = waitingOn(r, labels)
		rows = append(rows, r)
	}
	return rows
}

func (s *Promotions) permissionNote(err error, missing, what string, n *notices) string {
	if gitops.IsForbidden(err) {
		n.add(missing + ": grant it to the GitHub App and accept the new permissions on the installation.")
		return missing
	}
	msg := what + " could not be read: " + err.Error()
	n.add(msg)
	return msg
}

func waitingOn(r Row, labels map[string]bool) string {
	switch {
	case r.SoakRemainingS != nil && *r.SoakRemainingS > 0:
		return WaitSoak
	case r.Health != "success":
		return WaitHealth
	case r.CI != "success":
		return WaitCI
	case labels[LabelNeedsHuman]:
		return WaitHuman
	}
	return WaitMerge
}

func (s *Promotions) mergedRows(ctx context.Context, now time.Time, argoByName map[string]kube.ArgoApplication, n *notices) []Row {
	q := url.Values{"state": {"closed"}, "base": {s.branch()}, "sort": {"updated"}, "direction": {"desc"}, "per_page": {"50"}}
	var pulls []pull
	if err := s.GitHub.Get(ctx, s.repoPath()+"/pulls?"+q.Encode(), &pulls); err != nil {
		n.add("merged pull requests could not be read: " + err.Error())
		return nil
	}
	var rows []Row
	for _, p := range pulls {
		if p.MergedAt == nil {
			continue
		}
		age := now.Sub(*p.MergedAt)
		if age > s.Watch+WatchGrace {
			continue
		}
		labels := p.labels()
		meta := ParseMeta(p.Body)
		if !labels[LabelPromotion] && !labels[LabelRollback] && !labels[LabelFolderPromotion] {
			continue
		}
		r := s.rowFor(p, meta, labels)
		r.Since = p.MergedAt
		r.Health, r.CI = "merged", "merged"
		app := attachArgo(&r, argoByName)
		if r.Kind == KindRollback {
			if app == nil || (app.Sync == "Synced" && app.Health == "Healthy") {
				continue
			}
			r.WaitingOn = WaitSync
			rows = append(rows, r)
			continue
		}
		if labels[LabelWatchOK] || labels[LabelRolledBack] {
			continue
		}
		if meta == nil || meta.OldTag == "" {
			continue
		}
		r.WatchRemainingS = secondsPtr(s.Watch - age)
		r.WaitingOn = WaitWatch
		rows = append(rows, r)
	}
	return rows
}

type status struct {
	Context     string `json:"context"`
	State       string `json:"state"`
	Description string `json:"description"`
}

type Job struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
}

func (s *Promotions) statuses(ctx context.Context, sha string) ([]status, error) {
	var combined struct {
		Statuses []status `json:"statuses"`
	}
	if err := s.GitHub.Get(ctx, s.repoPath()+"/commits/"+url.PathEscape(sha)+"/status?per_page=100", &combined); err != nil {
		return nil, err
	}
	return combined.Statuses, nil
}

func (s *Promotions) jobs(ctx context.Context, sha string) ([]Job, error) {
	var runs struct {
		WorkflowRuns []struct {
			ID         int64 `json:"id"`
			WorkflowID int64 `json:"workflow_id"`
		} `json:"workflow_runs"`
	}
	q := url.Values{"head_sha": {sha}, "per_page": {"100"}}
	if err := s.GitHub.Get(ctx, s.repoPath()+"/actions/runs?"+q.Encode(), &runs); err != nil {
		return nil, err
	}
	latest := map[int64]int64{}
	for _, run := range runs.WorkflowRuns {
		if run.ID > latest[run.WorkflowID] {
			latest[run.WorkflowID] = run.ID
		}
	}
	ids := make([]int64, 0, len(latest))
	for _, id := range latest {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	var out []Job
	for _, id := range ids {
		var jobs struct {
			Jobs []Job `json:"jobs"`
		}
		if err := s.GitHub.Get(ctx, fmt.Sprintf("%s/actions/runs/%d/jobs?per_page=100", s.repoPath(), id), &jobs); err != nil {
			return nil, err
		}
		out = append(out, jobs.Jobs...)
	}
	return out, nil
}

func healthOf(statuses []status) (string, string) {
	for _, st := range statuses {
		if st.Context == HealthContext {
			switch st.State {
			case "success":
				return "success", st.Description
			case "pending":
				return "pending", st.Description
			default:
				return "failure", st.Description
			}
		}
	}
	return "pending", "no " + HealthContext + " status yet"
}

func CIState(statuses []status, jobs []Job) (string, string) {
	rank := map[string]int{"ok": 0, "pending": 1, "fail": 2}
	results := map[string]string{}
	succeeded := map[string]bool{}
	record := func(name, res string, success bool) {
		if prev, ok := results[name]; !ok || rank[res] > rank[prev] {
			results[name] = res
		}
		if prev, ok := succeeded[name]; ok {
			succeeded[name] = prev && success
		} else {
			succeeded[name] = success
		}
	}
	for _, st := range statuses {
		if st.Context == HealthContext {
			continue
		}
		switch st.State {
		case "success":
			record(st.Context, "ok", true)
		case "pending":
			record(st.Context, "pending", false)
		default:
			record(st.Context, "fail", false)
		}
	}
	for _, j := range jobs {
		if j.Status != "completed" {
			record(j.Name, "pending", false)
			continue
		}
		switch j.Conclusion {
		case "success":
			record(j.Name, "ok", true)
		case "neutral", "skipped":
			record(j.Name, "ok", false)
		case "cancelled":
			continue
		default:
			record(j.Name, "fail", false)
		}
	}
	if results[CICheck] == "fail" && succeeded[CIFallbackCheck] {
		results[CICheck] = "ok"
	}
	var failed, waiting []string
	for name, res := range results {
		switch res {
		case "fail":
			failed = append(failed, name)
		case "pending":
			waiting = append(waiting, name)
		}
	}
	sort.Strings(failed)
	sort.Strings(waiting)
	if len(failed) > 0 {
		return "failure", "failed: " + strings.Join(failed, ", ")
	}
	if len(waiting) > 0 {
		return "pending", "waiting on: " + strings.Join(waiting, ", ")
	}
	if !succeeded[CICheck] && !succeeded[CIFallbackCheck] {
		return "pending", CICheck + " has not reported"
	}
	return "success", "all checks green"
}

type commitInfo struct {
	SHA    string `json:"sha"`
	Commit struct {
		Committer struct {
			Date time.Time `json:"date"`
		} `json:"committer"`
	} `json:"commit"`
	Files []struct {
		Filename string `json:"filename"`
		Patch    string `json:"patch"`
	} `json:"files"`
}

func (s *Promotions) bumpTime(ctx context.Context, meta *Meta) (*time.Time, error) {
	if meta.Mode == "folder" {
		if meta.SourceCommit == "" {
			return nil, errors.New("the footer has no source_commit")
		}
		var c commitInfo
		if err := s.GitHub.Get(ctx, s.repoPath()+"/commits/"+url.PathEscape(meta.SourceCommit), &c); err != nil {
			return nil, err
		}
		t := c.Commit.Committer.Date
		return &t, nil
	}
	src := meta.Source
	if src == "" {
		src = meta.Path
	}
	if src == "" || meta.NewTag == "" {
		return nil, errors.New("the footer has no path or new_tag")
	}
	pattern := meta.NewTag
	if !isKustomization(src) {
		pattern = meta.Repo + ":" + meta.NewTag
	}
	q := url.Values{"sha": {s.branch()}, "path": {src}, "per_page": {fmt.Sprint(maxBumpCommits)}}
	var commits []commitInfo
	if err := s.GitHub.Get(ctx, s.repoPath()+"/commits?"+q.Encode(), &commits); err != nil {
		return nil, err
	}
	if len(commits) == 0 {
		return nil, nil
	}
	key := commits[0].SHA + "|" + src + "|" + pattern
	if at, ok := s.bumps[key]; ok {
		return at, nil
	}
	var found *time.Time
	for _, c := range commits {
		var full commitInfo
		if err := s.GitHub.Get(ctx, s.repoPath()+"/commits/"+url.PathEscape(c.SHA), &full); err != nil {
			return nil, err
		}
		if touches(full, src, pattern) {
			t := full.Commit.Committer.Date
			found = &t
			break
		}
	}
	if s.bumps == nil || len(s.bumps) >= maxBumpCacheSize {
		s.bumps = map[string]*time.Time{}
	}
	s.bumps[key] = found
	return found, nil
}

func touches(c commitInfo, file, pattern string) bool {
	for _, f := range c.Files {
		if f.Filename != file {
			continue
		}
		for _, line := range strings.Split(f.Patch, "\n") {
			if (strings.HasPrefix(line, "+") || strings.HasPrefix(line, "-")) &&
				!strings.HasPrefix(line, "+++") && !strings.HasPrefix(line, "---") &&
				strings.Contains(line, pattern) {
				return true
			}
		}
	}
	return false
}
