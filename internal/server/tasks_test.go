package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/fattyatom/clusterdeck/internal/kube"
)

func readTasks(t *testing.T, s http.Handler) taskList {
	t.Helper()
	rec := do(s, "GET", "/api/tasks", "", authed)
	var got taskList
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("tasks = %d %s (%v)", rec.Code, rec.Body, err)
	}
	return got
}

func TestTasksHoldsTheJobsOfBothPlatforms(t *testing.T) {
	s, _, _, _ := newServer(Options{Docker: fakeDocker{}, ActionsEnabled: true, AuthHeader: "X-Forwarded-Email"})
	got := readTasks(t, s)
	if len(got.Tasks) != 3 || got.Notices == nil || len(got.Notices) != 0 {
		t.Fatalf("tasks = %+v", got)
	}
	backup, cleanup, index := got.Tasks[0], got.Tasks[1], got.Tasks[2]
	if backup.Name != "db-backup" || !backup.CanAct {
		t.Errorf("backup = %+v, want one that can be run", backup)
	}
	if cleanup.Platform != "Docker" || cleanup.Namespace != "testing-web" || cleanup.Role != "job" || cleanup.Schedule != "@daily" || cleanup.Suspended || cleanup.CanAct {
		t.Errorf("cleanup = %+v", cleanup)
	}
	if cleanup.LastRun == nil || cleanup.LastSuccess == nil || index.LastRun == nil || index.LastSuccess != nil {
		t.Errorf("only a run that succeeded is a success: %+v, %+v", cleanup, index)
	}
	if !index.Suspended || index.ScheduleError != "bad" {
		t.Errorf("index = %+v, want one that is off, with what is wrong with its schedule", index)
	}
}

func TestTasksWithoutDocker(t *testing.T) {
	s, _, _, _ := newServer(Options{})
	if got := readTasks(t, s); len(got.Tasks) != 1 || len(got.Notices) != 0 {
		t.Errorf("tasks = %+v", got)
	}
}

func TestTasksSayWhatTheyCouldNotRead(t *testing.T) {
	s, fc, _, logs := newServer(Options{Docker: fakeDocker{err: errors.New("no answer")}})
	if got := readTasks(t, s); len(got.Notices) != 1 || got.Notices[0] != "Docker: no answer" || got.Tasks[0].Name != "db-backup" {
		t.Errorf("tasks = %+v, want the cluster's and a notice", got)
	}
	if !strings.Contains(logs.String(), "no answer") {
		t.Errorf("log = %q, want the reason", logs)
	}
	fc.jobsErr = kube.ErrForbidden
	if rec := do(s, "GET", "/api/tasks", "", nil); rec.Code != http.StatusForbidden {
		t.Errorf("without the cluster's jobs = %d, want 403", rec.Code)
	}
}
