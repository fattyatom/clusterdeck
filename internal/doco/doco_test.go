package doco

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fattyatom/clusterdeck/internal/doco/fake"
	"github.com/fattyatom/clusterdeck/internal/platform"
)

const (
	sha1 = "a77dd99b2c7541959e1a74af2503999d0dc1cd35"
	sha2 = "812bc27156f489cb3d363c4218b31dd13f9a489b"
	sha3 = "3e52624860c465247251b7801b8fd4b886c99a0f"
)

var t0 = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

func newFake(t *testing.T) (*fake.Server, *Client) {
	t.Helper()
	f := fake.New(map[string][]string{
		"reader":   {fake.RunsRead, fake.JobsRead, fake.ProjectsInspect},
		"runsonly": {fake.RunsRead},
	})
	t.Cleanup(f.Close)
	return f, &Client{URL: f.URL + "/", Key: "reader"}
}

func recording(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile("testdata/v0.143.0/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func serve(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &Client{URL: srv.URL, Key: "reader"}
}

func labels(sha string, at time.Time, extra ...string) map[string]string {
	l := map[string]string{
		"cd.doco.metadata.manager":         "doco-cd",
		"cd.doco.deployment.target.sha":    sha,
		"cd.doco.deployment.target.ref":    "refs/heads/main",
		"cd.doco.deployment.config.target": "testing",
		"cd.doco.deployment.timestamp":     at.Format(time.RFC3339Nano),
		"cd.doco.source.name":              "acme/apps",
	}
	for i := 0; i < len(extra); i += 2 {
		l[extra[i]] = extra[i+1]
	}
	return l
}

func TestAppReadsARecordedPartialUpdate(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) { w.Write(recording(t, "project-partial-update")) })
	a, err := c.App(context.Background(), "testing-web")
	if err != nil {
		t.Fatal(err)
	}
	if a.Revision != sha2 {
		t.Errorf("revision = %q, want the newest deployment's %q (cache still carries %q)", a.Revision, sha2, sha1)
	}
	if a.Stack != "testing-web" || a.Env != "testing" || a.App != "web" || a.Ref != "refs/heads/main" || a.Repository != "main" {
		t.Errorf("app = %+v", a)
	}
	if a.DeployedAt == nil || a.DeployedAt.IsZero() {
		t.Errorf("deployedAt = %v", a.DeployedAt)
	}
	if a.Health != Healthy || a.Status.Text != "healthy" {
		t.Errorf("health = %q, want healthy: the one-shot exited 0 and the job container only waits", a.Health)
	}
	want := []Service{
		{Name: "app", Container: "testing-web-app-1", Image: "fixture:1", Role: RoleService, State: "running", Health: "healthy", Status: platform.Status{Text: "healthy", Tone: "good"}},
		{Name: "cache", Container: "testing-web-cache-1", Image: "fixture:1", Role: RoleService, State: "running", Status: platform.Status{Text: "running", Tone: "good"}},
		{Name: "job", Container: "testing-web-job-1", Image: "fixture:1", Role: RoleJob, State: "created", Status: platform.Status{Text: "created · job", Tone: "good"}},
		{Name: "migrate", Container: "testing-web-migrate-1", Image: "fixture:1", Role: RoleOneShot, State: "exited", Status: platform.Status{Text: "exited 0 · one-shot", Tone: "good"}},
	}
	if !reflect.DeepEqual(a.Services, want) {
		t.Errorf("services = %+v\nwant %+v", a.Services, want)
	}
}

func TestAppReadsARecordedFailedOneShotAsDegraded(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) { w.Write(recording(t, "project-failed-one-shot")) })
	a, err := c.App(context.Background(), "testing-web")
	if err != nil {
		t.Fatal(err)
	}
	if a.Health != Degraded || a.Revision != sha3 {
		t.Fatalf("health, revision = %q, %q, want degraded at the attempted %q", a.Health, a.Revision, sha3)
	}
}

func TestAppHealth(t *testing.T) {
	svc := func(state, health string, exit int) fake.Container {
		return fake.Container{Service: "app", State: state, Health: health, ExitCode: exit, Labels: labels(sha1, t0)}
	}
	oneShot := func(state string, exit int) fake.Container {
		return fake.Container{Service: "init", State: state, ExitCode: exit, Labels: labels(sha1, t0, "cd.doco.deployment.one_shot", "true")}
	}
	manual := func(state string, exit int) fake.Container {
		return fake.Container{Service: "app", State: state, ExitCode: exit, Labels: labels(sha1, t0, "cd.doco.deployment.autostart", "false")}
	}
	awaited := svc("running", "", 0)
	awaited.Labels["com.docker.compose.depends_on"] = "db:service_healthy:false,init:service_completed_successfully:false"
	unlabelled := fake.Container{Service: "init", State: "exited", Labels: labels(sha1, t0)}
	job := fake.Container{Service: "job", State: "exited", ExitCode: 3, Labels: labels(sha1, t0, "cd.doco.job.enabled", "false")}

	for _, tc := range []struct {
		name string
		in   []fake.Container
		want string
	}{
		{"running without a healthcheck", []fake.Container{svc("running", "", 0)}, Healthy},
		{"running and healthy", []fake.Container{svc("running", "healthy", 0)}, Healthy},
		{"no healthcheck, spelled out", []fake.Container{svc("running", "none", 0)}, Healthy},
		{"healthcheck still starting", []fake.Container{svc("running", "starting", 0)}, Progressing},
		{"unhealthy", []fake.Container{svc("running", "unhealthy", 0)}, Degraded},
		{"not started yet", []fake.Container{svc("created", "", 0)}, Progressing},
		{"stopped cleanly is still down", []fake.Container{svc("exited", "", 0)}, Degraded},
		{"crashed", []fake.Container{svc("exited", "", 1)}, Degraded},
		{"crash loop", []fake.Container{svc("restarting", "", 0)}, Degraded},
		{"paused", []fake.Container{svc("paused", "", 0)}, Degraded},
		{"dead", []fake.Container{svc("dead", "", 0)}, Degraded},
		{"a state this reader does not know is never healthy", []fake.Container{svc("hibernating", "", 0)}, Progressing},
		{"a health this reader does not know is never healthy", []fake.Container{svc("running", "maybe", 0)}, Progressing},
		{"one-shot done", []fake.Container{svc("running", "", 0), oneShot("exited", 0)}, Healthy},
		{"one-shot running", []fake.Container{svc("created", "", 0), oneShot("running", 0)}, Progressing},
		{"one-shot failed", []fake.Container{svc("running", "", 0), oneShot("exited", 1)}, Degraded},
		{"one-shot dead", []fake.Container{svc("running", "", 0), oneShot("dead", 0)}, Degraded},
		{"unlabelled one-shot recognised by who waits for it", []fake.Container{awaited, unlabelled}, Healthy},
		{"autostart off, never started", []fake.Container{manual("created", 0)}, Healthy},
		{"autostart off, stopped", []fake.Container{manual("exited", 143)}, Healthy},
		{"autostart off, killed after the grace period", []fake.Container{manual("exited", 137)}, Healthy},
		{"autostart off, finished", []fake.Container{manual("exited", 0)}, Healthy},
		{"autostart off, crashed", []fake.Container{manual("exited", 1)}, Degraded},
		{"autostart off, crash loop", []fake.Container{manual("restarting", 1)}, Degraded},
		{"degraded wins over progressing", []fake.Container{svc("exited", "", 1), oneShot("running", 0)}, Degraded},
		{"a job's own exit code is not the app's health", []fake.Container{svc("running", "", 0), job}, Healthy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, c := newFake(t)
			f.SetProject("testing-x", tc.in...)
			a, err := c.App(context.Background(), "testing-x")
			if err != nil || a.Health != tc.want {
				t.Fatalf("health = %+v, %v, want %q", a, err, tc.want)
			}
		})
	}
}

func TestAppIgnoresRunsOfAJobInContainersOfTheirOwn(t *testing.T) {
	f, c := newFake(t)
	f.SetProject("testing-x",
		fake.Container{Service: "app", State: "running", Labels: labels(sha1, t0)},
		fake.Container{Service: "job", State: "exited", ExitCode: 1, Labels: labels(sha2, t0.Add(time.Hour), "cd.doco.job.ephemeral", "true")},
		fake.Container{Service: "app", State: "exited", ExitCode: 1, Labels: labels(sha2, t0.Add(time.Hour), "com.docker.compose.oneoff", "True")},
	)
	a, err := c.App(context.Background(), "testing-x")
	if err != nil || len(a.Services) != 1 || a.Revision != sha1 || a.Health != Healthy {
		t.Fatalf("app = %+v, %v, want only the app container", a, err)
	}
}

func TestAppNames(t *testing.T) {
	for _, tc := range []struct{ stack, target, env, app string }{
		{"testing-login", "testing", "testing", "login"},
		{"production-web", "production", "production", "web"},
		{"traefik", "production", "production", "traefik"},
		{"testing-web", "", "", "testing-web"},
		{"testing-", "testing", "testing", "testing-"},
	} {
		f, c := newFake(t)
		f.SetProject(tc.stack, fake.Container{State: "running", Labels: labels(sha1, t0, "cd.doco.deployment.config.target", tc.target)})
		a, err := c.App(context.Background(), tc.stack)
		if err != nil || a.Env != tc.env || a.App != tc.app {
			t.Errorf("%s with target %q = %+v, %v, want env %q app %q", tc.stack, tc.target, a, err, tc.env, tc.app)
		}
	}
}

func TestRevisionIsTheNewestDeploymentsByTimeNotText(t *testing.T) {
	f, c := newFake(t)
	f.SetProject("testing-x",
		fake.Container{Service: "a", State: "running", Labels: labels(sha1, t0, "cd.doco.deployment.timestamp", "2026-12-21T12:30:00+02:00")},
		fake.Container{Service: "b", State: "running", Labels: labels(sha2, t0, "cd.doco.deployment.timestamp", "2026-12-21T11:00:00Z")},
		fake.Container{Service: "c", State: "running", Labels: labels("", t0.Add(time.Hour))},
		fake.Container{Service: "d", State: "running", Labels: labels(sha3, t0, "cd.doco.deployment.timestamp", "yesterday")},
	)
	a, err := c.App(context.Background(), "testing-x")
	if err != nil || a.Revision != sha2 || a.DeployedAt == nil || !a.DeployedAt.Equal(time.Date(2026, 12, 21, 11, 0, 0, 0, time.UTC)) {
		t.Fatalf("app = %+v, %v, want %s", a, err, sha2)
	}
}

func TestAppsListsWhatDocoCDDeploysAndNothingElse(t *testing.T) {
	f, c := newFake(t)
	f.SetProject("testing-b", fake.Container{State: "running", Labels: labels(sha1, t0)})
	f.SetProject("production-a", fake.Container{State: "exited", Labels: labels(sha2, t0, "cd.doco.deployment.config.target", "production")})
	f.SetProject("unmanaged-app", fake.Container{State: "running", Labels: map[string]string{"com.docker.compose.project": "unmanaged-app"}})
	apps, err := c.Apps(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, a := range apps {
		got = append(got, a.Stack+" "+a.Revision+" "+a.Health)
	}
	want := []string{"production-a " + sha2 + " degraded", "testing-b " + sha1 + " healthy"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("apps = %v, want %v (stopped included, unmanaged left out)", got, want)
	}
	if _, err := c.App(context.Background(), "unmanaged-app"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("App on a project doco-cd does not manage = %v, want ErrNotFound", err)
	}
	for _, r := range f.Requests() {
		if !strings.HasPrefix(r, "GET ") {
			t.Fatalf("the reader sent %q", r)
		}
	}
}

func TestAppsIsEmptyWhenNothingIsDeployed(t *testing.T) {
	_, c := newFake(t)
	apps, err := c.Apps(context.Background())
	if err != nil || apps == nil || len(apps) != 0 {
		t.Fatalf("apps = %#v, %v, want an empty list: doco-cd answers 404 here", apps, err)
	}
}

func TestAppsSurvivesAProjectRemovedWhileListing(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/api/projects":
			w.Write([]byte(`{"content":[{"Name":"gone"},{"Name":"testing-web"}]}`))
		case "/v1/api/project/testing-web":
			w.Write(recording(t, "project-partial-update"))
		default:
			w.WriteHeader(404)
			w.Write([]byte(`{"error":"project not found: gone","content":""}`))
		}
	})
	apps, err := c.Apps(context.Background())
	if err != nil || len(apps) != 1 || apps[0].Stack != "testing-web" {
		t.Fatalf("apps = %+v, %v", apps, err)
	}
}

func TestAppsFailsRatherThanReturnAPartialList(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/api/projects" {
			w.Write([]byte(`{"content":[{"Name":"testing-web"}]}`))
			return
		}
		w.WriteHeader(500)
		w.Write([]byte(`{"error":"failed to get project: testing-web","content":"dial unix /run/docker.sock"}`))
	})
	apps, err := c.Apps(context.Background())
	if err == nil || apps != nil {
		t.Fatalf("apps = %+v, %v, want an error", apps, err)
	}
	if strings.Contains(err.Error(), "docker.sock") {
		t.Fatalf("doco-cd's internal detail reached the error: %v", err)
	}
}

func TestAppNeverCarriesCommandsOrUnknownLabels(t *testing.T) {
	f, c := newFake(t)
	f.SetProject("testing-x", fake.Container{
		Service: "app", State: "running", Command: "serve --password hunter2",
		Labels: labels(sha1, t0, "traefik.basicauth", "admin:hunter2"),
	})
	apps, err := c.Apps(context.Background())
	raw, _ := json.Marshal(apps)
	if err != nil || len(apps) != 1 || strings.Contains(string(raw), "hunter2") {
		t.Fatalf("apps = %s, %v", raw, err)
	}
}

func TestAStackNameThatIsNotOneIsNeverSent(t *testing.T) {
	f, c := newFake(t)
	for _, stack := range []string{"", ".", "..", "../runs?x=1", "a/b", "a b", "a%2Fb", "a.b", "a\n"} {
		if _, err := c.App(context.Background(), stack); !errors.Is(err, ErrNotFound) {
			t.Errorf("App(%q) = %v, want ErrNotFound", stack, err)
		}
	}
	if got := f.Requests(); len(got) != 0 {
		t.Fatalf("requests = %v", got)
	}
}

func TestRunsReadsTheRecordedHistory(t *testing.T) {
	var asked string
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.RequestURI()
		w.Write(recording(t, "runs"))
	})
	runs, err := c.Runs(context.Background())
	if err != nil || len(runs) != 4 {
		t.Fatalf("runs = %+v, %v", runs, err)
	}
	if asked != "/v1/api/runs?limit=200" {
		t.Errorf("asked %q; 200 is every run doco-cd can hold (50 for each of 4 triggers)", asked)
	}
	failed := runs[0]
	if failed.Reason != "service migrate did not complete: exit 1" || runs[1].Reason != "container testing-web/job exited with status 3" || runs[2].Reason != "" {
		t.Errorf("reasons = %q, %q, %q", failed.Reason, runs[1].Reason, runs[2].Reason)
	}
	if failed.Status != "failed" || failed.State.Tone != "bad" || failed.Trigger != "poll" || failed.Ref != "refs/heads/main" || failed.Repository != "fixtures/main" || failed.FinishedAt == nil || failed.CreatedAt.IsZero() {
		t.Errorf("run = %+v", failed)
	}
	if !reflect.DeepEqual(failed.Stacks, []string{"testing-web", "testing-worker"}) || !reflect.DeepEqual(failed.FailedStacks, []string{"testing-web"}) {
		t.Errorf("stacks = %v, failed = %v: only testing-web failed in that poll", failed.Stacks, failed.FailedStacks)
	}
	if runs[2].Status != "succeeded" || runs[2].FailedStacks == nil || len(runs[2].FailedStacks) != 0 {
		t.Errorf("succeeded run = %+v", runs[2])
	}
}

func TestFailedStacks(t *testing.T) {
	for _, tc := range []struct {
		name, status, message string
		want                  []string
	}{
		{"two stacks", "failed", "deployment failed: failed to deploy stack testing-b: failed to deploy stack: x\nfailed to deploy stack testing-a: failed to deploy stack: y", []string{"testing-a", "testing-b"}},
		{"named twice", "failed", "failed to deploy stack a: x\nfailed to deploy stack a: x", []string{"a"}},
		{"before any stack was tried", "failed", "failed to clone repository", []string{}},
		{"a name the run did not list", "failed", "failed to deploy stack other: x", []string{}},
		{"only failed runs have any", "skipped", "failed to deploy stack testing-a: retry suppressed", []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, c := newFake(t)
			f.AddRun(fake.Run{JobID: "1", Trigger: "poll", Status: tc.status, Message: tc.message, CreatedAt: t0,
				Deployments: []fake.Target{{Stack: "testing-a"}, {Stack: "testing-b"}, {Stack: "a"}, {Stack: ""}}})
			runs, err := c.Runs(context.Background())
			if err != nil || len(runs) != 1 || !reflect.DeepEqual(runs[0].FailedStacks, tc.want) {
				t.Fatalf("runs = %+v, %v, want failed %v", runs, err, tc.want)
			}
			if !reflect.DeepEqual(runs[0].Stacks, []string{"testing-a", "testing-b", "a"}) {
				t.Fatalf("stacks = %v", runs[0].Stacks)
			}
		})
	}
}

func TestRunsAreEmptyAfterADocoCDRestart(t *testing.T) {
	f, c := newFake(t)
	f.AddRun(fake.Run{JobID: "1", Trigger: "poll", Status: "succeeded", CreatedAt: t0})
	f.Restart()
	runs, err := c.Runs(context.Background())
	if err != nil || runs == nil || len(runs) != 0 {
		t.Fatalf("runs = %#v, %v", runs, err)
	}
}

func TestJobsReadsTheRecordedJob(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) { w.Write(recording(t, "jobs")) })
	jobs, err := c.Jobs(context.Background())
	if err != nil || len(jobs) != 1 {
		t.Fatalf("jobs = %+v, %v", jobs, err)
	}
	j := jobs[0]
	if j.Name != "testing-web-job-1" || j.Stack != "testing-web" || j.Schedule != "@every 24h" || j.Mode != "one_off" || !j.Enabled || j.LastRunAt == nil || j.NextRunAt == nil {
		t.Errorf("job = %+v", j)
	}
	if j.Result != JobFailed || j.Status.Text != "failed (exit 3)" || j.ExitCode == nil || *j.ExitCode != 3 || j.LastRun == nil || j.LastRun.Trigger != "scheduled_job" {
		t.Errorf("result = %q, exit = %v, run = %+v", j.Result, j.ExitCode, j.LastRun)
	}
}

func TestJobResult(t *testing.T) {
	run := func(status string) *fake.Run { return &fake.Run{JobID: "1", Trigger: "scheduled_job", Status: status} }
	for _, tc := range []struct {
		name string
		in   fake.Job
		want string
	}{
		{"restart mode reports success on start, so the exit code decides", fake.Job{ExecutionMode: "restart", Status: "exited (3)", LastRun: run("succeeded")}, JobFailed},
		{"exit 0", fake.Job{Status: "exited (0)", LastRun: run("succeeded")}, JobSucceeded},
		{"exit 0 after doco-cd forgot the run", fake.Job{Status: "exited (0)"}, JobSucceeded},
		{"the run failed before a container started", fake.Job{Status: "exited (0)", LastRun: run("failed")}, JobFailed},
		{"container running", fake.Job{Status: "running", LastRun: run("succeeded")}, JobRunning},
		{"run accepted", fake.Job{Status: "exited (0)", LastRun: run("accepted")}, JobRunning},
		{"run running", fake.Job{Status: "created", LastRun: run("running")}, JobRunning},
		{"never ran", fake.Job{Status: "created"}, JobUnknown},
		{"exited without a code", fake.Job{Status: "exited"}, JobUnknown},
		{"unreadable code", fake.Job{Status: "exited (?)"}, JobUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, c := newFake(t)
			f.SetJobs(tc.in)
			jobs, err := c.Jobs(context.Background())
			if err != nil || len(jobs) != 1 || jobs[0].Result != tc.want {
				t.Fatalf("jobs = %+v, %v, want %q", jobs, err, tc.want)
			}
		})
	}
}

func TestOnlyARealScheduleIsShown(t *testing.T) {
	for in, want := range map[string]string{
		"@daily": "@daily", "@every 1h30m": "@every 1h30m", "0 3 * * *": "0 3 * * *", "*/5 1-4 1,15 jan mon": "*/5 1-4 1,15 jan mon",
		"0 0 3 * * MON-FRI": "0 0 3 * * MON-FRI", "CRON_TZ=Europe/London 0 3 * * *": "CRON_TZ=Europe/London 0 3 * * *",
		"": "", "hunter2": "", "my password was hunter2 ok": "", "@hunter2": "", "TOKEN=hunter2 0 3 * * *": "",
	} {
		f, c := newFake(t)
		f.SetJobs(fake.Job{Name: "j", Schedule: in})
		jobs, err := c.Jobs(context.Background())
		if err != nil || len(jobs) != 1 || jobs[0].Schedule != want || jobs[0].ScheduleError != "" {
			t.Errorf("schedule %q = %+v, %v, want %q and no error", in, jobs, err, want)
		}
	}
}

func TestJobsAreSortedAndNeverNull(t *testing.T) {
	f, c := newFake(t)
	jobs, err := c.Jobs(context.Background())
	if err != nil || jobs == nil || len(jobs) != 0 {
		t.Fatalf("jobs = %#v, %v, want an empty list: doco-cd answers null here", jobs, err)
	}
	f.SetJobs(fake.Job{Stack: "b", Name: "b-1"}, fake.Job{Stack: "a", Name: "a-2", ScheduleError: "bad cron"}, fake.Job{Stack: "a", Name: "a-1"})
	jobs, err = c.Jobs(context.Background())
	if err != nil || len(jobs) != 3 || jobs[0].Name != "a-1" || jobs[1].Name != "a-2" || jobs[1].ScheduleError == "" || jobs[2].Name != "b-1" {
		t.Fatalf("jobs = %+v, %v", jobs, err)
	}
}

func TestAMissingPermissionOnlyClosesWhatItCovers(t *testing.T) {
	_, c := newFake(t)
	c.Key = "runsonly"
	if _, err := c.Runs(context.Background()); err != nil {
		t.Errorf("runs with runs:read = %v", err)
	}
	if _, err := c.Apps(context.Background()); !errors.Is(err, ErrForbidden) {
		t.Errorf("apps without projects:inspect = %v, want ErrForbidden", err)
	}
	if _, err := c.Jobs(context.Background()); !errors.Is(err, ErrForbidden) {
		t.Errorf("jobs without jobs:read = %v, want ErrForbidden", err)
	}
}

func TestAWrongKeyIsReportedWithoutTheKey(t *testing.T) {
	_, c := newFake(t)
	c.Key = "s3cret"
	_, err := c.Runs(context.Background())
	if !errors.Is(err, ErrUnauthorized) || strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("err = %v, want ErrUnauthorized", err)
	}
}

func TestWithoutAURLOrAKeyNothingIsSent(t *testing.T) {
	f, _ := newFake(t)
	for _, c := range []*Client{{Key: "reader"}, {URL: f.URL}} {
		if _, err := c.Runs(context.Background()); !errors.Is(err, ErrNotConfigured) {
			t.Errorf("err = %v, want ErrNotConfigured", err)
		}
	}
	if got := f.Requests(); len(got) != 0 {
		t.Fatalf("requests = %v", got)
	}
}

func TestADisabledAPIIsNotAnEmptyOne(t *testing.T) {
	c := serve(t, http.NotFound)
	if apps, err := c.Apps(context.Background()); !errors.Is(err, ErrUnavailable) || errors.Is(err, ErrNotFound) {
		t.Fatalf("apps = %v, %v, want ErrUnavailable: without API keys doco-cd has no such route", apps, err)
	}
}

func TestAnAnswerThatIsNotDocoCDsIsAnError(t *testing.T) {
	for _, body := range []string{"<html>login</html>", `{"details":"healthy"}`, `{"content":{"a":1}}`, ""} {
		c := serve(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) })
		if runs, err := c.Runs(context.Background()); !errors.Is(err, ErrUnavailable) {
			t.Errorf("%q = %v, %v, want ErrUnavailable", body, runs, err)
		}
	}
}

func TestTheKeyIsNotSentWhereARedirectPoints(t *testing.T) {
	var leaked string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaked = r.Header.Get("x-api-key") }))
	defer other.Close()
	c := serve(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, other.URL, http.StatusFound) })
	for _, h := range []*http.Client{nil, {}} {
		c.HTTP = h
		if _, err := c.Runs(context.Background()); !errors.Is(err, ErrUnavailable) || leaked != "" {
			t.Fatalf("err = %v, leaked = %q", err, leaked)
		}
	}
}

func TestAnUnreachableDocoCDIsReportedWithoutItsAddress(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	addr := strings.TrimPrefix(srv.URL, "http://")
	srv.Close()
	_, err := (&Client{URL: "http://" + addr, Key: "k"}).Runs(context.Background())
	if !errors.Is(err, ErrUnavailable) || strings.Contains(err.Error(), addr) || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("err = %v, want ErrUnavailable with the reason and no address", err)
	}
	_, err = (&Client{URL: "http://doco.invalid", Key: "k"}).Runs(context.Background())
	if !errors.Is(err, ErrUnavailable) || strings.Contains(err.Error(), "doco.invalid") {
		t.Fatalf("err = %v", err)
	}
	if _, err = (&Client{URL: "http://bad url", Key: "k"}).Runs(context.Background()); err == nil || strings.Contains(err.Error(), "bad url") {
		t.Fatalf("err = %v", err)
	}
}

func TestACancelledReadSaysSo(t *testing.T) {
	_, c := newFake(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Runs(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestASlowDocoCDTimesOut(t *testing.T) {
	release := make(chan struct{})
	c := serve(t, func(w http.ResponseWriter, r *http.Request) { <-release })
	defer close(release)
	c.HTTP = &http.Client{Timeout: 20 * time.Millisecond}
	if _, err := c.Runs(context.Background()); !errors.Is(err, ErrUnavailable) || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("err = %v", err)
	}
}
