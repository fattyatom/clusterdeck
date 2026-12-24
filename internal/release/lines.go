package release

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/fattyatom/clusterdeck/internal/platform"
	"github.com/fattyatom/clusterdeck/internal/verify"
)

// Line is one row of the Activity page, whether a release, a pull request, an
// application Argo CD has not settled or a deployment run of another platform.
type Line struct {
	Key         string `json:"key"`
	Status      Mark   `json:"status"`
	App         string `json:"app"`
	Env         string `json:"env"`
	Application string `json:"application,omitempty"`
	// Group is the app to link to when there is no Application.
	Group    string     `json:"group,omitempty"`
	Revision string     `json:"revision,omitempty"`
	Change   string     `json:"change,omitempty"`
	PR       int        `json:"pr,omitempty"`
	URL      string     `json:"url,omitempty"`
	By       string     `json:"by,omitempty"`
	Detail   string     `json:"detail,omitempty"`
	Gates    []Gate     `json:"gates,omitempty"`
	Notes    []string   `json:"notes,omitempty"`
	At       *time.Time `json:"at,omitempty"`
	part     part
}

// part is where on the page a line goes.
type part int

const (
	partMoving part = iota
	partMerged
	partQueued
	partSettled
)

// Gate is a check an open pull request must pass.
type Gate struct {
	platform.Status
	Title string `json:"title"`
}

var gateMarks = map[string]platform.Status{
	"success": {Text: "✓", Tone: platform.Good},
	"failure": {Text: "✗", Tone: platform.Bad},
	"pending": {Text: "pending", Tone: platform.Info},
	"unknown": {Text: "?", Tone: platform.Muted},
}

var (
	markMerged    = mark("·", "merged", platform.Info)
	markQueued    = mark("·", "queued", platform.Muted)
	markFailing   = mark("✕", "queued", platform.Bad)
	markUnhealthy = mark("✕", "not healthy", platform.Warn)
	markDegraded  = mark("✕", "not healthy", platform.Bad)
	markSyncing   = mark("●", "syncing", platform.Info)
	markDrifted   = mark("!", "out of sync", platform.Warn)
)

// lines puts what the Activity page shows in order: releases under way or in
// trouble and applications Argo CD has not settled, then pull requests that have
// not reached the cluster, then the rest. Each part has the newest first.
func (a Activity) lines() []Line {
	released, watching := map[int]bool{}, map[int]string{}
	for _, m := range a.Merged {
		if m.WatchRemainingS != nil {
			watching[m.PR] = left("watch", m.WatchRemainingS)
		}
	}
	out := []Line{}
	add := func(p part, l Line) {
		l.part = p
		out = append(out, l)
	}
	replaced := map[string]bool{}
	for _, r := range a.Releases {
		l := releaseLine(r)
		if r.Merged != nil {
			released[r.Merged.PR] = true
			if l.Detail == "" {
				l.Detail = watching[r.Merged.PR]
			}
		}
		if replaced[r.Application] || r.settled() {
			add(partSettled, l)
		} else {
			add(partMoving, l)
		}
		if r.State == StateApplied || r.State == StateFailed {
			replaced[r.Application] = true
		}
	}
	for _, u := range a.Unsettled {
		add(partMoving, unsettledLine(u))
	}
	for _, m := range a.Merged {
		if released[m.PR] {
			continue
		}
		detail := watching[m.PR]
		if m.Argo != nil && !a.reached(m) {
			detail = "waiting for Argo CD"
		}
		add(partMerged, pullLine(m, markMerged, detail))
	}
	for _, q := range a.Queued {
		status := markQueued
		if q.Health == "failure" || q.CI == "failure" {
			status = markFailing
		}
		add(partQueued, pullLine(q, status, q.waitsOn()))
	}
	inOrder(out)
	return out
}

func inOrder(lines []Line) {
	slices.SortStableFunc(lines, func(a, b Line) int { return cmp.Or(cmp.Compare(a.part, b.part), since(b).Compare(since(a))) })
}

// Add puts a deployment run of another platform where it belongs. One that is
// still in trouble goes with what is moving; of the others only the last day shows.
func (a *Activity) Add(l Line, trouble bool, now time.Time) {
	l.part = partSettled
	if trouble {
		l.part = partMoving
	} else if since(l).Before(now.Add(-recentWindow)) {
		return
	}
	a.Lines = append(a.Lines, l)
	inOrder(a.Lines)
}

func since(l Line) time.Time {
	if l.At == nil {
		return time.Time{}
	}
	return *l.At
}

// reached says whether Argo CD started a release of the merge's application after it.
func (a Activity) reached(m Row) bool {
	return m.Since != nil && slices.ContainsFunc(a.Releases, func(r Shown) bool {
		return r.Application == m.Argo.Application && r.StartedAt.After(*m.Since)
	})
}

// settled says whether nothing about the release is under way or in trouble.
func (r Shown) settled() bool {
	switch r.State {
	case StateApplied, StateReverted, StateSuperseded:
		return r.Status.Tone != platform.Info && r.Status.Tone != platform.Bad
	}
	return false
}

func releaseLine(r Shown) Line {
	l := Line{Key: r.ID, Status: r.Status, App: r.App, Env: r.Env, Application: r.Application, Revision: revisionLabel(r.Revision), Detail: r.Message, At: &r.UpdatedAt}
	if l.Detail == "" && r.Check != nil && r.Check.State != CheckReplaced {
		l.Detail = r.CheckText
	}
	if m := r.Merged; m != nil {
		l.Change, l.PR, l.URL, l.By = change(m.From, m.To, m.Title), m.PR, m.URL, m.By
	}
	return l
}

func unsettledLine(u Row) Line {
	l := Line{
		Key: "argo-" + u.Argo.Namespace + "/" + u.Argo.Application, App: u.App, Env: u.Env, Application: u.Argo.Application,
		Revision: revisionLabel(u.Argo.Revision), At: u.Since,
	}
	switch {
	case u.WaitingOn == WaitHealth && u.Argo.Health == "Degraded":
		l.Status = markDegraded
	case u.WaitingOn == WaitHealth:
		l.Status = markUnhealthy
	case u.Argo.Sync == "Synced":
		l.Status = markSyncing
	default:
		l.Status = markDrifted
	}
	reports := slices.DeleteFunc([]string{u.Argo.Sync, u.Argo.Health}, func(s string) bool { return s == "" })
	l.Detail = "Argo CD reports " + strings.Join(reports, ", ")
	return l
}

func pullLine(r Row, status Mark, detail string) Line {
	if r.Kind == KindRollback {
		status.Text += " rollback"
	}
	return Line{
		Key: fmt.Sprintf("pr-%d", r.PR), Status: status, App: r.App, Env: r.Env, Change: change(r.From, r.To, r.Title),
		PR: r.PR, URL: r.URL, Detail: detail, Gates: r.gates(), Notes: r.Notes, At: r.Since,
	}
}

func (r Row) checks() [][3]string {
	return [][3]string{{WaitHealth, r.Health, r.HealthDetail}, {WaitCI, r.CI, r.CIDetail}}
}

func (r Row) gates() []Gate {
	var out []Gate
	for _, c := range r.checks() {
		m, ok := gateMarks[c[1]]
		if !ok {
			continue
		}
		g := Gate{Status: platform.Status{Text: c[0] + " " + m.Text, Tone: m.Tone}, Title: c[0] + ": " + c[1]}
		if c[2] != "" {
			g.Title += " · " + c[2]
		}
		out = append(out, g)
	}
	return out
}

// waitsOn says what an open pull request waits on and why, then any other check that failed.
func (r Row) waitsOn() string {
	wait := r.WaitingOn
	switch wait {
	case WaitSoak:
		wait = left(wait, r.SoakRemainingS)
	case WaitWatch:
		wait = left(wait, r.WatchRemainingS)
	case "":
		wait = "–"
	}
	text, failed := "waiting on "+wait, ""
	for _, c := range r.checks() {
		why := ""
		if c[2] != "" {
			why = " (" + c[2] + ")"
		}
		_, known := gateMarks[c[1]]
		switch {
		case c[0] != r.WaitingOn && c[1] == "failure":
			failed += "; " + c[0] + " failed" + why
		case c[0] == r.WaitingOn && known && c[1] != "success":
			text += why
		}
	}
	return text + failed
}

func left(what string, seconds *int64) string {
	if seconds == nil {
		return what + " · – left"
	}
	return what + " · " + duration(time.Duration(*seconds)*time.Second) + " left"
}

// duration rounds to the units a person reads.
func duration(d time.Duration) string {
	s := int64(math.Round(d.Seconds()))
	h, m := s/3600, s%3600/60
	switch {
	case s <= 0:
		return "done"
	case s < 60:
		return fmt.Sprintf("%ds", s)
	case h == 0:
		return fmt.Sprintf("%dm", m)
	case m == 0:
		return fmt.Sprintf("%dh", h)
	}
	return fmt.Sprintf("%dh %dm", h, m)
}

func change(from, to, title string) string {
	if from != "" && to != "" {
		return from + " → " + to
	}
	return title
}

func revisionLabel(rev string) string {
	switch {
	case rev == "":
		return "–"
	case gitSHA.MatchString(rev):
		return rev[:7]
	}
	return rev
}

// text says what a check still waits for, or why it did not pass.
func (c *Check) text(now time.Time) string {
	if c.State != verify.RollingOut && c.State != verify.Verifying {
		return strings.Join(c.Reasons, "; ")
	}
	if c.SoakEndsAt.After(now) {
		return "watching for another " + duration(c.SoakEndsAt.Sub(now))
	}
	var open []string
	for _, s := range c.Signals {
		if s.State != verify.SignalOK {
			open = append(open, s.Detail)
		}
	}
	if len(open) == 0 {
		return "finishing the checks"
	}
	return "waiting: " + strings.Join(open, "; ")
}
