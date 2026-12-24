package server

import (
	"context"
	"net/http"

	"github.com/fattyatom/clusterdeck/internal/doco"
	"github.com/fattyatom/clusterdeck/internal/kube"
	"github.com/fattyatom/clusterdeck/internal/netfail"
)

type taskList struct {
	Tasks   []kube.ScheduledJob `json:"tasks"`
	Notices []string            `json:"notices"`
}

func (s *Server) handleTasks(w http.ResponseWriter, r *http.Request) error {
	tasks, notices, err := s.tasks(r)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, taskList{Tasks: tasks, Notices: notices})
	return nil
}

// tasks lists those of both platforms. The error is about the cluster's; the
// notices are about doco-cd.
func (s *Server) tasks(r *http.Request) ([]kube.ScheduledJob, []string, error) {
	notices := []string{}
	tasks, err := s.jobs(r)
	if err != nil || s.opts.Docker == nil {
		return tasks, notices, err
	}
	ctx, cancel := context.WithTimeout(r.Context(), dockerWait)
	defer cancel()
	jobs, err := s.opts.Docker.Jobs(ctx)
	if err != nil {
		s.opts.Logger.Error("docker tasks unavailable", "path", r.URL.Path, "error", err.Error())
		notices = append(notices, dockerPlatform+": "+netfail.Text(err))
	}
	for _, j := range jobs {
		tasks = append(tasks, dockerTask(j))
	}
	return tasks, notices, nil
}

// dockerTask has no action: running one needs write access to doco-cd.
func dockerTask(j doco.Job) kube.ScheduledJob {
	t := kube.ScheduledJob{
		Platform: dockerPlatform, Namespace: j.Stack, Name: j.Name, Role: "job",
		Schedule: j.Schedule, ScheduleError: j.ScheduleError, Suspended: !j.Enabled,
		LastRun: j.LastRunAt, NextRun: j.NextRunAt, Status: j.Status, Recent: []kube.JobRun{},
	}
	if j.Result == doco.JobSucceeded {
		t.LastSuccess = j.LastRunAt
	}
	return t
}
