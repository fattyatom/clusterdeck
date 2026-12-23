package doco

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/fattyatom/clusterdeck/internal/doco/fake"
)

func TestReasonRebuildsOnlyKnownMessages(t *testing.T) {
	const unknown = "see doco-cd's log for the error"
	for _, tc := range []struct{ status, message, want string }{
		{"failed", `failed to deploy stack web: failed to deploy stack: service "migrate" didn't complete successfully: exit 1`, "service migrate did not complete: exit 1"},
		{"failed", "container testing-web/job exited with status 3", "container testing-web/job exited with status 3"},
		{"failed", "container testing-web-app-1 is unhealthy", "container testing-web-app-1 is unhealthy"},
		{"failed", "failed to pull images: denied for https://u:hunter2@r.example.com", "an image could not be pulled"},
		{"failed", "exceeded timeout of 2h0m0s", "timed out"},
		{"skipped", "deployment paused: `testing-web`", "deployment paused"},
		{"skipped", "deployment of web deferred by sync window night until 2026-12-22T06:00:00Z", "waiting for a sync window"},
		{"skipped", "deployment retry suppressed for web (default): delay", "waiting to retry a failed deployment"},
		{"skipped", "self-update handover in progress", "doco-cd was updating itself"},
		{"failed", "failed to clone repository: hunter2", unknown},
		{"skipped", "hunter2", unknown},
		{"failed", `service "hunter2 x" didn't complete successfully: exit 1`, unknown},
		{"failed", "", unknown},
		{"succeeded", "hunter2", ""},
		{"running", "hunter2", ""},
	} {
		if got := reason(tc.status, tc.message); got != tc.want {
			t.Errorf("reason(%q, %q) = %q, want %q", tc.status, tc.message, got, tc.want)
		}
	}
}

func TestNameRefusesAnythingButANameOrPath(t *testing.T) {
	for in, want := range map[string]string{
		"acme/apps": "acme/apps", "github.com/acme/apps": "github.com/acme/apps",
		"refs/heads/claude/fix-1.2": "refs/heads/claude/fix-1.2", "scheduled:web-job-1": "scheduled:web-job-1",
		"https://bot:hunter2@git.example.com/a": "", "bot:hunter2@git.example.com": "", "a?token=hunter2": "", "PASSWORD=hunter2": "", "a b": "", "a\nb": "",
	} {
		if got := name(in); got != want {
			t.Errorf("name(%q) = %q, want %q", in, got, want)
		}
	}
}

// Every free-text field doco-cd controls holds a secret that no format or
// neighbouring word gives away.
func TestNoTextFromDocoCDGetsThrough(t *testing.T) {
	const leak = "the value was hunter2"
	const inURL = "https://bot:hunter2@git.example.com/a"
	f, c := newFake(t)
	f.AddRun(fake.Run{JobID: "1", Trigger: "poll", Status: "failed", Repository: inURL, Revision: leak, CreatedAt: t0,
		Deployments: []fake.Target{{Stack: "testing-x"}}, Message: "failed to deploy stack testing-x: " + leak})
	f.SetJobs(fake.Job{Name: "j", Schedule: leak, ScheduleError: leak, Status: leak, LastRun: &fake.Run{Status: "failed", Message: leak}})
	f.SetProject("testing-x", fake.Container{
		Service: "app", State: "running", Status: leak, Command: leak, Mounts: []string{leak}, Networks: []string{leak},
		Labels: labels(leak, t0, "cd.doco.source.name", inURL, "cd.doco.deployment.target.ref", leak, "cd.doco.deployment.config.target", leak, "other", leak),
	})
	runs, err := c.Runs(context.Background())
	if err != nil || len(runs) != 1 || len(runs[0].FailedStacks) != 1 || runs[0].FailedStacks[0] != "testing-x" {
		t.Fatalf("runs = %+v, %v, want the failed stack still named", runs, err)
	}
	jobs, err := c.Jobs(context.Background())
	if err != nil || len(jobs) != 1 || jobs[0].ScheduleError == "" {
		t.Fatalf("jobs = %+v, %v, want the schedule still flagged", jobs, err)
	}
	apps, err := c.Apps(context.Background())
	if err != nil || len(apps) != 1 {
		t.Fatalf("apps = %+v, %v", apps, err)
	}
	raw, _ := json.Marshal([]any{runs, jobs, apps})
	if strings.Contains(string(raw), "hunter2") {
		t.Fatalf("a secret got through: %s", raw)
	}
	for _, status := range []int{400, 404, 500} {
		c := serve(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			json.NewEncoder(w).Encode(map[string]string{"error": leak, "content": leak})
		})
		if _, err := c.Runs(context.Background()); err == nil || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("HTTP %d: err = %v", status, err)
		}
	}
}

func TestANetworkErrorNeverCarriesItsText(t *testing.T) {
	err := unreachable(&url.Error{Op: "Get", URL: "http://10.1.2.3", Err: &net.OpError{Op: "dial", Err: &net.AddrError{Err: "bad", Addr: "10.1.2.3"}}})
	if strings.Contains(err.Error(), "10.1.2.3") {
		t.Fatalf("err = %v", err)
	}
}

func TestAHostThatDoesNotResolveIsSaidWithoutItsName(t *testing.T) {
	err := unreachable(&url.Error{Op: "Get", URL: "http://doco.internal", Err: &net.OpError{Op: "dial", Err: &net.DNSError{Err: "no such host", Name: "doco.internal"}}})
	if want := ErrUnavailable.Error() + ": its host name does not resolve"; err.Error() != want {
		t.Fatalf("err = %q, want %q", err, want)
	}
}

func TestLoggingTheClientHidesItsKey(t *testing.T) {
	c := Client{URL: "http://bot:hunter2@doco", Key: "hunter2"}
	var log strings.Builder
	slog.New(slog.NewJSONHandler(&log, nil)).Info("x", "client", c, "pointer", &c)
	slog.New(slog.NewTextHandler(&log, nil)).Info("x", "client", c, "pointer", &c)
	raw, _ := json.Marshal(c)
	for _, out := range []string{fmt.Sprintf("%v %+v %#v %v", c, c, c, &c), log.String(), string(raw)} {
		if strings.Contains(out, "hunter2") {
			t.Errorf("the key was printed: %s", out)
		}
	}
}
