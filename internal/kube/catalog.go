package kube

import (
	"cmp"
	"slices"

	"github.com/fattyatom/clusterdeck/internal/platform"
)

// Environment holds the applications that run in one, with what they add up to.
type Environment struct {
	ID             string  `json:"id"`
	Unhealthy      int     `json:"unhealthy"`
	BackupProblems int     `json:"backupProblems"`
	Pods           int     `json:"pods"`
	Groups         []Group `json:"groups"`
}

// Group is one application in one environment. Unhealthy counts its apps.
type Group struct {
	Key        string          `json:"key"`
	Namespaces []string        `json:"namespaces"`
	Status     platform.Status `json:"status"`
	// Tone is that of the whole group, where restarts count too.
	Tone      platform.Tone `json:"tone"`
	Unhealthy int           `json:"unhealthy"`
	Restarts  int32         `json:"restarts"`
	Ready     int32         `json:"ready"`
	Desired   int32         `json:"desired"`
	Pods      int           `json:"pods"`
	Argo      []ArgoStatus  `json:"argo"`
	Apps      []App         `json:"apps"`
	// CanAct says that the user asking may act on one of its apps or more.
	CanAct bool `json:"canAct"`
	// Backup is the worst state of its jobs, or nil without any.
	Backup        *platform.Status `json:"backup"`
	BackupProblem bool             `json:"backupProblem"`
	// Jobs and Templates are null when they could not be read.
	Jobs      []ScheduledJob    `json:"jobs"`
	Templates []RestoreTemplate `json:"templates"`
}

var envOrder = []string{platform.Testing, "staging", "dev", "qa", "uat", "preview", "canary", "sandbox", platform.Production}

func envRank(id string) int {
	if i := slices.Index(envOrder, id); i >= 0 {
		return i
	}
	if id == platform.Shared {
		return len(envOrder) + 1
	}
	return len(envOrder)
}

// backupOrder goes from the best state to the worst.
var backupOrder = []string{HealthOK, HealthRunning, HealthPending, HealthSuspended, HealthUnknown, HealthStale, HealthNever, HealthFailed}

// Catalog arranges apps by environment and application, testing first and what
// has no environment last. Nil jobs or templates are ones that could not be read.
func Catalog(apps []App, jobs []ScheduledJob, templates []RestoreTemplate) []Environment {
	type place struct{ env, group string }
	byPlace := map[place][]App{}
	for _, a := range apps {
		p := place{a.Env, a.Group}
		byPlace[p] = append(byPlace[p], a)
	}
	byEnv := map[string]*Environment{}
	for p, members := range byPlace {
		env, ok := byEnv[p.env]
		if !ok {
			env = &Environment{ID: p.env}
			byEnv[p.env] = env
		}
		g := group(p.group, members, jobs, templates)
		env.Groups = append(env.Groups, g)
		env.Pods += g.Pods
		if g.Unhealthy > 0 {
			env.Unhealthy++
		}
		if g.BackupProblem {
			env.BackupProblems++
		}
	}
	out := []Environment{}
	for _, env := range byEnv {
		slices.SortFunc(env.Groups, func(a, b Group) int { return cmp.Compare(a.Key, b.Key) })
		out = append(out, *env)
	}
	slices.SortFunc(out, func(a, b Environment) int {
		return cmp.Or(cmp.Compare(envRank(a.ID), envRank(b.ID)), cmp.Compare(a.ID, b.ID))
	})
	return out
}

func group(key string, apps []App, jobs []ScheduledJob, templates []RestoreTemplate) Group {
	g := Group{Key: key, Apps: apps, Argo: []ArgoStatus{}, Status: platform.Status{Text: "healthy", Tone: platform.Good}}
	for _, a := range apps {
		if !slices.Contains(g.Namespaces, a.Namespace) {
			g.Namespaces = append(g.Namespaces, a.Namespace)
		}
		if !a.Healthy {
			g.Unhealthy++
		}
		g.CanAct = g.CanAct || a.CanAct
		g.Restarts += a.Restarts
		for _, w := range a.Workloads {
			g.Ready, g.Desired, g.Pods = g.Ready+w.Ready, g.Desired+w.Desired, g.Pods+len(w.Pods)
		}
		for _, s := range a.Argo {
			if !slices.ContainsFunc(g.Argo, func(o ArgoStatus) bool { return o.Namespace == s.Namespace && o.Application == s.Application }) {
				g.Argo = append(g.Argo, s)
			}
		}
	}
	slices.Sort(g.Namespaces)
	slices.SortFunc(g.Argo, func(a, b ArgoStatus) int { return cmp.Compare(a.Application, b.Application) })
	if g.Desired == 0 && g.Ready == 0 && !slices.ContainsFunc(apps, func(a App) bool { return a.Stack != nil }) {
		g.Status = platform.Status{Text: "stopped", Tone: platform.Muted}
	}
	if g.Unhealthy > 0 {
		g.Status = platform.Status{Text: "unhealthy", Tone: platform.Bad}
	}
	g.Tone = g.Status.Tone
	if g.Unhealthy == 0 && g.Restarts > 0 {
		g.Tone = platform.Warn
	}

	if templates != nil {
		g.Templates = []RestoreTemplate{}
		for _, t := range templates {
			if slices.Contains(g.Namespaces, t.Namespace) {
				g.Templates = append(g.Templates, t)
			}
		}
	}
	if jobs == nil {
		unread := toned(HealthUnknown)
		g.Backup = &unread
		return g
	}
	g.Jobs = []ScheduledJob{}
	worst := -1
	for _, j := range jobs {
		if slices.Contains(g.Namespaces, j.Namespace) {
			g.Jobs = append(g.Jobs, j)
			worst = max(worst, slices.Index(backupOrder, j.Health))
		}
	}
	if worst >= 0 {
		s := toned(backupOrder[worst])
		g.Backup = &s
		g.BackupProblem = s.Text != HealthOK && s.Text != HealthRunning
	}
	return g
}
