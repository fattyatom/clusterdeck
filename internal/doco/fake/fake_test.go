package fake

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

const recorded = "../testdata/v0.143.0/"

func start(t *testing.T) *Server {
	t.Helper()
	s := New(map[string][]string{
		"reader":   {RunsRead, JobsRead, ProjectsInspect},
		"runsonly": {RunsRead},
	})
	t.Cleanup(s.Close)
	return s
}

func call(t *testing.T, s *Server, method, key, path string) (int, string, string) {
	t.Helper()
	req, _ := http.NewRequest(method, s.URL+"/v1/api"+path, nil)
	if key != "" {
		req.Header.Set("x-api-key", key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header.Get("Content-Type"), string(raw)
}

// load decodes a recording strictly, so a field the fake does not know fails.
func load[T any](t *testing.T, name string) []T {
	t.Helper()
	raw, err := os.ReadFile(recorded + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		Content []T    `json:"content"`
		JobID   string `json:"job_id"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&env); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return env.Content
}

func content(t *testing.T, raw []byte) any {
	t.Helper()
	var env map[string]any
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("%v in %s", err, raw)
	}
	return env["content"]
}

func TestFakeAnswersLikeTheRecordedDocoCD(t *testing.T) {
	s := start(t)
	s.SetProject("testing-web", load[Container](t, "project-failed-one-shot")...)
	s.SetProject("testing-worker", Container{State: "running", Labels: map[string]string{
		"com.docker.compose.project.config_files": "/tmp/work/data/fixtures/main/artifacts/a77dd99b2c7541959e1a74af2503999d0dc1cd35/worker/docker-compose.yml",
	}})
	s.SetJobs(load[Job](t, "jobs")...)
	for _, r := range load[Run](t, "runs") {
		s.AddRun(r)
	}
	for path, file := range map[string]string{
		"/project/testing-web": "project-failed-one-shot",
		"/projects?all=true":   "projects",
		"/jobs":                "jobs",
		"/runs?limit=200":      "runs",
	} {
		status, _, body := call(t, s, "GET", "reader", path)
		want, err := os.ReadFile(recorded + file + ".json")
		if err != nil {
			t.Fatal(err)
		}
		if got, want := content(t, []byte(body)), content(t, want); status != 200 || !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %d\n got %v\nwant %v", path, status, got, want)
		}
	}
}

func TestFakeRefusesLikeTheRecordedDocoCD(t *testing.T) {
	s := start(t)
	const jsonType, id = "application/json; charset=utf-8", `,"job_id":"` + requestID + `"}`
	for _, tc := range []struct {
		method, key, path string
		status            int
		contentType, body string
	}{
		{"GET", "", "/runs", 401, jsonType, `{"error":"invalid api key","content":""` + id},
		{"GET", "bad", "/projects", 401, jsonType, `{"error":"invalid api key","content":""` + id},
		{"GET", "runsonly", "/projects", 403, jsonType, `{"error":"insufficient API key permissions","content":""` + id},
		{"GET", "runsonly", "/project/x", 403, jsonType, `{"error":"insufficient API key permissions","content":""` + id},
		{"GET", "runsonly", "/jobs", 403, jsonType, `{"error":"insufficient API key permissions","content":""` + id},
		{"GET", "reader", "/project/nope", 404, jsonType, `{"error":"project not found: nope","content":""` + id},
		{"GET", "reader", "/projects", 404, jsonType, `{"error":"no projects found","content":""` + id},
		{"GET", "reader", "/runs?limit=0", 400, jsonType, `{"error":"invalid parameter: limit","content":"'limit' parameter must be a positive integer"` + id},
		{"GET", "reader", "/runs?status=x", 400, jsonType, `{"error":"invalid deployment run status","content":"valid status values: accepted, running, succeeded, failed, skipped"` + id},
		{"GET", "reader", "/runs?trigger=x", 400, jsonType, `{"error":"invalid deployment run trigger","content":"valid trigger values: webhook, poll, scheduled_job, mirror_compaction"` + id},
		{"GET", "reader", "/runs", 200, jsonType, `{"content":[]` + id},
		{"GET", "reader", "/jobs?stack=none", 200, jsonType, `{"content":null` + id},
		{"POST", "reader", "/projects", 405, jsonType, `{"error":"invalid http method","content":"requires GET method"}`},
		{"GET", "", "/nope", 404, "text/plain; charset=utf-8", "404 page not found"},
	} {
		t.Run(tc.method+" "+tc.path+" as "+tc.key, func(t *testing.T) {
			status, contentType, body := call(t, s, tc.method, tc.key, tc.path)
			same := strings.TrimSpace(body) == tc.body
			if strings.HasPrefix(tc.body, "{") {
				var got, want any
				json.Unmarshal([]byte(body), &got)
				json.Unmarshal([]byte(tc.body), &want)
				same = reflect.DeepEqual(got, want)
			}
			if status != tc.status || contentType != tc.contentType || !same {
				t.Fatalf("got %d %s %s\nwant %d %s %s", status, contentType, body, tc.status, tc.contentType, tc.body)
			}
		})
	}
}

func TestFakeListsOnlyRunningProjectsUnlessAskedForAll(t *testing.T) {
	s := start(t)
	s.SetProject("down", Container{State: "exited"})
	if status, _, _ := call(t, s, "GET", "reader", "/projects"); status != 404 {
		t.Fatalf("a stopped project was listed without all=true: %d", status)
	}
	if status, _, _ := call(t, s, "GET", "reader", "/projects?all=true"); status != 200 {
		t.Fatalf("all=true did not list a stopped project: %d", status)
	}
	s.RemoveProject("down")
	if status, _, _ := call(t, s, "GET", "reader", "/projects?all=true"); status != 404 {
		t.Fatalf("a removed project is still listed: %d", status)
	}
}

func TestFakeKeepsFiftyRunsPerTriggerAndLosesThemOnRestart(t *testing.T) {
	s := start(t)
	at := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	s.AddRun(Run{JobID: "busy", Trigger: "poll", Status: "running", CreatedAt: at})
	s.AddRun(Run{JobID: "job", Trigger: "scheduled_job", Status: "failed", CreatedAt: at})
	for i := range 60 {
		s.AddRun(Run{JobID: fmt.Sprint(i), Trigger: "poll", Status: "succeeded", CreatedAt: at.Add(time.Duration(i+1) * time.Minute)})
	}
	ids := func(path string) []string {
		_, _, body := call(t, s, "GET", "reader", path)
		var env struct{ Content []Run }
		json.Unmarshal([]byte(body), &env)
		out := []string{}
		for _, r := range env.Content {
			out = append(out, r.JobID)
		}
		return out
	}
	polls := ids("/runs?trigger=poll&limit=200")
	if len(polls) != 50 || polls[0] != "59" || polls[48] != "11" || polls[49] != "busy" {
		t.Fatalf("poll runs = %v, want 59 down to 11 and the unfinished one", polls)
	}
	if got := ids("/runs?status=failed"); !reflect.DeepEqual(got, []string{"job"}) {
		t.Fatalf("failed runs = %v", got)
	}
	if got := ids("/runs"); len(got) != 50 {
		t.Fatalf("the default limit returned %d runs, want 50", len(got))
	}
	s.SetJobs(Job{Name: "j", LastRun: &Run{JobID: "job"}})
	s.Restart()
	if got := ids("/runs?limit=200"); len(got) != 0 {
		t.Fatalf("runs survived a restart: %v", got)
	}
	if _, _, body := call(t, s, "GET", "reader", "/jobs"); !strings.Contains(body, `"last_run":null`) {
		t.Fatalf("a job's last run survived a restart: %s", body)
	}
	if got := s.Requests(); got[0] != "GET /v1/api/runs?trigger=poll&limit=200" {
		t.Fatalf("requests = %v", got)
	}
}
