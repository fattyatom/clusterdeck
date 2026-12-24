package server

import (
	"net/http"

	"github.com/fattyatom/clusterdeck/internal/doco"
	"github.com/fattyatom/clusterdeck/internal/kube"
)

// taskList still answers when doco-cd does not, and Notices says why.
type taskList struct {
	Tasks   []kube.ScheduledJob `json:"tasks"`
	Notices []string            `json:"notices"`
}

func (s *Server) handleTasks(w http.ResponseWriter, r *http.Request) error {
	tasks, err := s.jobs(r)
	if err != nil {
		return err
	}
	out := taskList{Tasks: tasks, Notices: []string{}}
	if s.opts.Docker != nil {
		jobs, err := s.opts.Docker.Jobs(r.Context())
		if err != nil {
			s.opts.Logger.Error("docker tasks unavailable", "path", r.URL.Path, "error", err.Error())
			out.Notices = append(out.Notices, dockerPlatform+": "+err.Error())
		}
		for _, j := range jobs {
			out.Tasks = append(out.Tasks, dockerTask(j))
		}
	}
	writeJSON(w, http.StatusOK, out)
	return nil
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
