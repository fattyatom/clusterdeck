// Package fake is a doco-cd REST API for tests and the demo. It answers the
// read endpoints the way v0.143.0 does; ../testdata holds the recorded answers
// that fake_test.go pins it to.
package fake

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	RunsRead        = "runs:read"
	JobsRead        = "jobs:read"
	ProjectsInspect = "projects:inspect"

	maxRunsPerTrigger = 50
	defaultRunLimit   = 50
	maxRunLimit       = 200
	requestID         = "01a29a9f-0000-7000-8000-000000000000"
)

var (
	runStatuses = []string{"accepted", "running", "succeeded", "failed", "skipped"}
	runTriggers = []string{"webhook", "poll", "scheduled_job", "mirror_compaction"}
)

type Target struct {
	Stack   string `json:"stack,omitempty"`
	Context string `json:"context"`
}

type Run struct {
	JobID       string     `json:"job_id"`
	Trigger     string     `json:"trigger"`
	Status      string     `json:"status"`
	Repository  string     `json:"repository,omitempty"`
	Target      string     `json:"target,omitempty"`
	Revision    string     `json:"revision,omitempty"`
	Deployments []Target   `json:"deployments,omitempty"`
	Message     string     `json:"message,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	StartedAt   *time.Time `json:"started_at,omitempty"`
	FinishedAt  *time.Time `json:"finished_at,omitempty"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

type Job struct {
	LastRunAt      *time.Time `json:"last_run_at,omitempty"`
	NextRunAt      *time.Time `json:"next_run_at,omitempty"`
	LabelNextRunAt *time.Time `json:"label_next_run_at,omitempty"`
	Name           string     `json:"name"`
	Context        string     `json:"context"`
	Stack          string     `json:"stack,omitempty"`
	Mode           string     `json:"mode"`
	Schedule       string     `json:"schedule,omitempty"`
	Timeout        string     `json:"timeout,omitempty"`
	ExecutionMode  string     `json:"execution_mode,omitempty"`
	NotifyOn       string     `json:"notify_on,omitempty"`
	Status         string     `json:"status,omitempty"`
	Repository     string     `json:"repository,omitempty"`
	ScheduleError  string     `json:"schedule_error,omitempty"`
	StopServices   []string   `json:"stop_services,omitempty"`
	Replicas       uint64     `json:"replicas,omitempty"`
	Enabled        bool       `json:"enabled"`
	SkipRunning    bool       `json:"skip_running"`
	Valid          bool       `json:"valid"`
	LastRun        *Run       `json:"last_run"`
}

type Port struct {
	URL           string
	TargetPort    int
	PublishedPort int
	Protocol      string
}

type Container struct {
	ID           string
	Name         string
	Names        []string
	Image        string
	Command      string
	Project      string
	Service      string
	Created      int64
	State        string
	Status       string
	Health       string
	ExitCode     int
	Publishers   []Port
	Labels       map[string]string
	Mounts       []string
	Networks     []string
	LocalVolumes int
}

type project struct {
	ID          string
	Name        string
	Status      string
	ConfigFiles string
	Reason      string
}

type Server struct {
	URL string

	http     *httptest.Server
	mu       sync.Mutex
	keys     map[string][]string
	runs     []Run
	jobs     []Job
	projects map[string][]Container
	requests []string
}

// New starts a doco-cd whose API keys carry the given explicit permissions.
func New(keys map[string][]string) *Server {
	s := &Server{keys: keys, projects: map[string][]Container{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/api/runs", s.guard(RunsRead, s.listRuns))
	mux.HandleFunc("/v1/api/jobs", s.guard(JobsRead, s.listJobs))
	mux.HandleFunc("/v1/api/projects", s.guard(ProjectsInspect, s.listProjects))
	mux.HandleFunc("/v1/api/project/{name}", s.guard(ProjectsInspect, s.getProject))
	s.http = httptest.NewServer(mux)
	s.URL = s.http.URL
	return s
}

func (s *Server) Close() { s.http.Close() }

func (s *Server) SetProject(name string, containers ...Container) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.projects[name] = containers
}

func (s *Server) RemoveProject(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.projects, name)
}

func (s *Server) SetJobs(jobs ...Job) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.jobs = jobs
}

// AddRun records a run. Like doco-cd it keeps 50 per trigger and never drops an
// unfinished one.
func (s *Server) AddRun(r Run) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.runs = append(s.runs, r)
	kept := 0
	for _, x := range s.runs {
		if x.Trigger == r.Trigger {
			kept++
		}
	}
	if kept <= maxRunsPerTrigger {
		return
	}
	oldest := slices.IndexFunc(s.runs, func(x Run) bool {
		return x.Trigger == r.Trigger && x.Status != "accepted" && x.Status != "running"
	})
	if oldest >= 0 {
		s.runs = slices.Delete(s.runs, oldest, oldest+1)
	}
}

// Restart forgets what doco-cd only keeps in memory.
func (s *Server) Restart() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.runs = nil
	for i := range s.jobs {
		s.jobs[i].LastRun = nil
	}
}

// Requests lists every request received, as "METHOD /path?query".
func (s *Server) Requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.requests)
}

func (s *Server) guard(permission string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.requests = append(s.requests, r.Method+" "+r.URL.RequestURI())
		if r.Method != http.MethodGet {
			fail(w, http.StatusMethodNotAllowed, "invalid http method", "requires GET method")
			return
		}
		granted, ok := s.keys[r.Header.Get("x-api-key")]
		if !ok || r.Header.Get("x-api-key") == "" {
			fail(w, http.StatusUnauthorized, "invalid api key", "")
			return
		}
		if !slices.Contains(granted, permission) {
			fail(w, http.StatusForbidden, "insufficient API key permissions", "")
			return
		}
		next(w, r)
	}
}

func (s *Server) listRuns(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := defaultRunLimit
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			fail(w, http.StatusBadRequest, "invalid parameter: limit", "'limit' parameter must be a positive integer")
			return
		}
		limit = min(n, maxRunLimit)
	}
	status, trigger := q.Get("status"), q.Get("trigger")
	if status != "" && !slices.Contains(runStatuses, status) {
		fail(w, http.StatusBadRequest, "invalid deployment run status", "valid status values: "+strings.Join(runStatuses, ", "))
		return
	}
	if trigger != "" && !slices.Contains(runTriggers, trigger) {
		fail(w, http.StatusBadRequest, "invalid deployment run trigger", "valid trigger values: "+strings.Join(runTriggers, ", "))
		return
	}
	out := []Run{}
	for _, run := range s.runs {
		if (status == "" || run.Status == status) && (trigger == "" || run.Trigger == trigger) {
			out = append(out, run)
		}
	}
	slices.SortStableFunc(out, func(a, b Run) int { return b.CreatedAt.Compare(a.CreatedAt) })
	reply(w, out[:min(limit, len(out))])
}

func (s *Server) listJobs(w http.ResponseWriter, r *http.Request) {
	stack := r.URL.Query().Get("stack")
	var out []Job
	for _, j := range s.jobs {
		if stack == "" || j.Stack == stack {
			out = append(out, j)
		}
	}
	reply(w, out)
}

func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) {
	all := r.URL.Query().Get("all") == "true"
	var out []project
	for name, containers := range s.projects {
		states := map[string]int{}
		var files []string
		for _, c := range containers {
			if all || c.State == "running" {
				states[c.State]++
				if f := c.Labels["com.docker.compose.project.config_files"]; !slices.Contains(files, f) {
					files = append(files, f)
				}
			}
		}
		if len(states) == 0 {
			continue
		}
		var status []string
		for state, n := range states {
			status = append(status, fmt.Sprintf("%s(%d)", state, n))
		}
		slices.Sort(status)
		out = append(out, project{ID: name, Name: name, Status: strings.Join(status, ", "), ConfigFiles: strings.Join(files, ",")})
	}
	if len(out) == 0 {
		fail(w, http.StatusNotFound, "no projects found", "")
		return
	}
	slices.SortFunc(out, func(a, b project) int { return strings.Compare(a.Name, b.Name) })
	reply(w, out)
}

func (s *Server) getProject(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	containers := s.projects[name]
	if len(containers) == 0 {
		fail(w, http.StatusNotFound, "project not found: "+name, "")
		return
	}
	reply(w, containers)
}

func reply(w http.ResponseWriter, content any) {
	write(w, http.StatusOK, map[string]any{"content": content, "job_id": requestID})
}

func fail(w http.ResponseWriter, status int, message, detail string) {
	body := map[string]any{"error": message, "content": detail}
	if status != http.StatusMethodNotAllowed {
		body["job_id"] = requestID
	}
	write(w, status, body)
}

func write(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}
