package doco

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/fattyatom/clusterdeck/internal/doco/fake"
)

func TestMaskHidesSecrets(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"password in a URL", "clone https://bot:hunter2@git.example.com/a.git failed", "clone https://***@git.example.com/a.git failed"},
		{"password with an @ in a URL", "postgres://app:hun@ter2@db/app", "postgres://***@db/app"},
		{"token as the URL user", "https://hunter2@git.example.com", "https://***@git.example.com"},
		{"variable", "DB_PASSWORD=hunter2 is invalid", "DB_PASSWORD=*** is invalid"},
		{"quoted value with spaces", `API_KEY="hunter2 hunter3" rejected`, `API_KEY=*** rejected`},
		{"escaped quotes", `{\"client_secret\":\"hunter2\"}`, `{\"client_secret\":***}`},
		{"JSON", `{"token":"hunter2","port":80}`, `{"token":***,"port":80}`},
		{"YAML", "adminPassword: hunter2\nport: 80", "adminPassword: ***\nport: 80"},
		{"flag", "exec: serve --db-password hunter2 --port 80", "exec: serve --db-password *** --port 80"},
		{"query parameter", "GET /x?access_token=hunter2&page=2", "GET /x?access_token=***"},
		{"authorization header", "Authorization: Bearer hunter2", "Authorization: ***"},
		{"authorization header with another scheme", "Authorization: Token hunter2, retrying\nnext", "Authorization: ***\nnext"},
		{"value with separators in it", `DB_PASSWORD=hun,ter;2&"x} is invalid`, "DB_PASSWORD=*** is invalid"},
		{"bare bearer token", "sent Bearer hunter2hunter2 to it", "sent Bearer *** to it"},
		{"GitHub token", "using ghp_abcdefghijklmnopqrstuvwxyz0123456789 now", "using *** now"},
		{"fine-grained GitHub token", "github_pat_11ABCDEFG0abcdefghijkl_mnop", "***"},
		{"GitLab token", "glpat-abcdefghijklmnopqrst", "***"},
		{"AWS key", "AKIAIOSFODNN7EXAMPLE denied", "*** denied"},
		{"JWT", "got eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.c2lnbmF0dXJl back", "got *** back"},
		{"private key", "bad key -----BEGIN RSA PRIVATE KEY-----\nhunter2\n-----END RSA PRIVATE KEY----- here", "bad key *** here"},
		{"cut-off private key", "-----BEGIN PRIVATE KEY-----\nhunter2", "***"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := mask(tc.in); got != tc.want {
				t.Fatalf("mask(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestMaskKeepsWhatExplainsAFailure(t *testing.T) {
	for _, text := range []string{
		`deployment failed: failed to deploy stack testing-web: failed to deploy stack: service "migrate" didn't complete successfully: exit 1`,
		"pull access denied for ghcr.io/acme/web:1.2@sha256:8e1fb7ecf57f7ccb945f10bc08c582b02ca807139f049f30f6ee66e32284130e",
		"commit a77dd99b2c7541959e1a74af2503999d0dc1cd35 at https://github.com/acme/homelab.git",
		"poll completed successfully",
		"container testing-web/job exited with status 3",
	} {
		if got := mask(text); got != text {
			t.Errorf("mask(%q) = %q, want it unchanged", text, got)
		}
	}
}

func TestNoTextFromDocoCDCarriesASecret(t *testing.T) {
	const leak = "DB_PASSWORD=hunter2"
	f, c := newFake(t)
	run := fake.Run{JobID: "1", Trigger: "poll", Status: "failed", Repository: "https://bot:hunter2@git.example.com/a", CreatedAt: t0,
		Deployments: []fake.Target{{Stack: "testing-secret"}},
		Message:     "failed to deploy stack testing-secret: hunter2 " + leak}
	f.AddRun(run)
	f.SetJobs(fake.Job{Name: "j", ScheduleError: leak, LastRun: &fake.Run{Status: "failed", Message: leak}})
	f.SetProject("testing-x", fake.Container{Service: "app", State: "running",
		Labels: labels(sha1, t0, "cd.doco.source.name", "https://bot:hunter2@git.example.com/a")})

	runs, err := c.Runs(context.Background())
	if err != nil || len(runs) != 1 || len(runs[0].FailedStacks) != 1 || runs[0].FailedStacks[0] != "testing-secret" {
		t.Fatalf("runs = %+v, %v, want the failed stack still named", runs, err)
	}
	jobs, err := c.Jobs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	apps, err := c.Apps(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal([]any{runs, jobs, apps})
	if strings.Contains(string(raw), "hunter2") {
		t.Fatalf("a secret got through: %s", raw)
	}

	for _, status := range []int{404, 500} {
		c := serve(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			json.NewEncoder(w).Encode(map[string]string{"error": leak})
		})
		if _, err := c.Runs(context.Background()); err == nil || strings.Contains(err.Error(), "hunter2") {
			t.Fatalf("HTTP %d: err = %v", status, err)
		}
	}
}
