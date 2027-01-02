package doco

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/fattyatom/clusterdeck/internal/platform"
)

const (
	RoleService = "service"
	RoleOneShot = "one-shot"
	RoleJob     = "job"

	Healthy     = "healthy"
	Progressing = "progressing"
	Degraded    = "degraded"

	manager        = "doco-cd"
	labelManager   = "cd.doco.metadata.manager"
	labelSource    = "cd.doco.source.name"
	labelTarget    = "cd.doco.deployment.config.target"
	labelRef       = "cd.doco.deployment.target.ref"
	labelSHA       = "cd.doco.deployment.target.sha"
	labelTimestamp = "cd.doco.deployment.timestamp"
	labelAutostart = "cd.doco.deployment.autostart"
	labelOneShot   = "cd.doco.deployment.one_shot"
	labelJob       = "cd.doco.job.enabled"
	labelJobMode   = "cd.doco.job.execution_mode"
	labelEphemeral = "cd.doco.job.ephemeral"
	labelOneOff    = "com.docker.compose.oneoff"
	labelDependsOn = "com.docker.compose.depends_on"
)

var awaitedToComplete = regexp.MustCompile(`(?:^|,)([^:,]+):service_completed_successfully(?::|,|$)`)

// App is one Compose project deployed by doco-cd. Revision is the commit of the
// newest deployment, also when that deployment failed: read it with Health. A
// failed deployment that doco-cd retries moves DeployedAt and keeps Revision. One
// that fails before it touches a container changes neither: see Run.FailedStacks.

type App struct {
	Stack      string          `json:"stack"`
	Env        string          `json:"env,omitempty"`
	App        string          `json:"app"`
	Repository string          `json:"repository,omitempty"`
	Ref        string          `json:"ref,omitempty"`
	Revision   string          `json:"revision,omitempty"`
	DeployedAt *time.Time      `json:"deployedAt,omitempty"`
	Status     platform.Status `json:"status"`
	Health     string          `json:"-"`
	Services   []Service       `json:"services"`
}

// Service is one container of an App. Manual means doco-cd deploys it but leaves
// starting it to someone else.
type Service struct {
	Name      string          `json:"name"`
	Container string          `json:"container"`
	Image     string          `json:"image"`
	Status    platform.Status `json:"status"`
	Role      string          `json:"-"`
	Manual    bool            `json:"-"`
	State     string          `json:"-"`
	Health    string          `json:"-"`
	ExitCode  int             `json:"-"`
}

type container struct {
	Name     string
	Image    string
	Service  string
	State    string
	Health   string
	ExitCode int
	Labels   map[string]string
}

// Apps lists every project doco-cd deployed, stopped ones included.
func (c *Client) Apps(ctx context.Context) ([]App, error) {
	var projects []struct{ Name string }
	if err := c.get(ctx, "/projects?all=true", &projects); err != nil && !errors.Is(err, ErrNotFound) {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	out := []App{}
	for _, p := range projects {
		app, err := c.App(ctx, p.Name)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, *app)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Stack < out[j].Stack })
	return out, nil
}

// App reads one project. A project doco-cd does not manage is ErrNotFound.
func (c *Client) App(ctx context.Context, stack string) (*App, error) {
	own, err := c.containers(ctx, stack)
	if err != nil {
		return nil, err
	}
	return describe(stack, own), nil
}

func (c *Client) containers(ctx context.Context, stack string) ([]container, error) {
	if !stackPattern.MatchString(stack) {
		return nil, fmt.Errorf("%w: that is not a project name", ErrNotFound)
	}
	var all []container
	if err := c.get(ctx, "/project/"+stack, &all); err != nil {
		return nil, fmt.Errorf("read project %s: %w", stack, err)
	}
	var own []container
	for _, ctr := range all {
		if ctr.Labels[labelManager] == manager && !isTrue(ctr.Labels[labelEphemeral]) && !isTrue(ctr.Labels[labelOneOff]) {
			own = append(own, ctr)
		}
	}
	if len(own) == 0 {
		return nil, fmt.Errorf("%w: doco-cd does not manage project %s", ErrNotFound, stack)
	}
	return own, nil
}

func describe(stack string, containers []container) *App {
	app := &App{Stack: stack, App: stack, Services: []Service{}}
	oneShots := map[string]bool{}
	for _, ctr := range containers {
		for _, m := range awaitedToComplete.FindAllStringSubmatch(ctr.Labels[labelDependsOn], -1) {
			oneShots[m[1]] = true
		}
	}
	for _, ctr := range containers {
		role := RoleService
		if _, job := ctr.Labels[labelJob]; job {
			role = RoleJob
		} else if oneShots[ctr.Service] || isTrue(ctr.Labels[labelOneShot]) {
			role = RoleOneShot
		}
		s := Service{
			Name: ctr.Service, Container: ctr.Name, Image: ctr.Image,
			Role: role, Manual: isFalse(ctr.Labels[labelAutostart]), State: ctr.State, Health: ctr.Health, ExitCode: ctr.ExitCode,
		}
		s.Status = serviceStatus(s)
		app.Services = append(app.Services, s)
	}
	sort.Slice(app.Services, func(i, j int) bool {
		a, b := app.Services[i], app.Services[j]
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.Container < b.Container
	})
	app.Health = appHealth(app.Services)
	app.Status = toned(app.Health)

	newest, at := newestDeployment(containers)
	app.Repository, app.Ref, app.DeployedAt = name(newest[labelSource]), name(newest[labelRef]), at
	app.Revision = keep(revisionPattern, newest[labelSHA])
	app.Env = name(newest[labelTarget])
	if short, ok := strings.CutPrefix(stack, app.Env+"-"); ok && app.Env != "" && short != "" {
		app.App = short
	}
	return app
}

// newestDeployment returns the labels of the most recently deployed container.
// Compose leaves an unchanged service alone, so it keeps the labels, and the
// commit, of an older deployment.
func newestDeployment(containers []container) (map[string]string, *time.Time) {
	newest := containers[0].Labels
	var at *time.Time
	for _, ctr := range containers {
		t, err := time.Parse(time.RFC3339, ctr.Labels[labelTimestamp])
		if err != nil || ctr.Labels[labelSHA] == "" {
			continue
		}
		if at == nil || t.After(*at) {
			newest, at = ctr.Labels, &t
		}
	}
	return newest, at
}

func appHealth(services []Service) string {
	health := Healthy
	for _, s := range services {
		switch serviceHealth(s) {
		case Degraded:
			return Degraded
		case Progressing:
			health = Progressing
		}
	}
	return health
}

// Condition is Healthy, Progressing or Degraded.
func (s Service) Condition() string { return serviceHealth(s) }

func serviceHealth(s Service) string {
	if s.Role == RoleJob {
		return Healthy
	}
	if s.Manual && stoppedOnPurpose(s) {
		return Healthy
	}
	switch s.State {
	case "exited":
		if s.Role == RoleOneShot && s.ExitCode == 0 {
			return Healthy
		}
		return Degraded
	case "dead", "paused", "restarting":
		return Degraded
	case "running":
		if s.Role == RoleOneShot {
			return Progressing
		}
		switch s.Health {
		case "", "none", "healthy":
			return Healthy
		case "unhealthy":
			return Degraded
		}
	}
	return Progressing
}

// stoppedOnPurpose accepts the exit codes of a stop: 143 for SIGTERM, 137 for the
// SIGKILL that follows the grace period.
func stoppedOnPurpose(s Service) bool {
	return s.State == "created" || s.State == "exited" && (s.ExitCode == 0 || s.ExitCode == 137 || s.ExitCode == 143)
}

func isFalse(label string) bool {
	v, err := strconv.ParseBool(strings.TrimSpace(label))
	return err == nil && !v
}

func isTrue(label string) bool {
	v, err := strconv.ParseBool(strings.TrimSpace(label))
	return err == nil && v
}
