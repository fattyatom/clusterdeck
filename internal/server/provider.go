package server

import (
	"context"
	"errors"

	"github.com/fattyatom/clusterdeck/internal/kube"
)

// Provider is what every backend that runs apps offers, whether Argo CD on
// Kubernetes or another controller. What only Kubernetes has is in KubeExtras.
type Provider interface {
	Inventory
	Backups
	Operations
}

type Inventory interface {
	Overview(ctx context.Context) (*kube.Overview, error)
	Apps(ctx context.Context) ([]kube.App, error)
	Pods(ctx context.Context) ([]kube.Pod, error)
}

type Backups interface {
	ScheduledJobs(ctx context.Context) ([]kube.ScheduledJob, error)
	RunCronJob(ctx context.Context, ns, name, user string) (string, error)
	RestoreTemplates(ctx context.Context) ([]kube.RestoreTemplate, error)
	RunRestore(ctx context.Context, ns, name string, params map[string]string, confirm, user string) (string, error)
}

type Operations interface {
	RestartWorkload(ctx context.Context, ns, kind, name string) error
	SyncArgo(ctx context.Context, ns, name, user string) (string, error)
}

// KubeExtras is optional: the server looks for it on the Provider and answers
// 501 on these routes when the backend has no pods or Deployment revisions.
type KubeExtras interface {
	PodLogs(ctx context.Context, ns, pod string, q kube.LogQuery) (*kube.Logs, error)
	RestartPod(ctx context.Context, ns, name string) error
	Rollouts(ctx context.Context, ns, app string) ([]kube.Rollout, error)
	Rollback(ctx context.Context, ns, name string, toRevision int64, user string) (string, error)
	RollbackPR(ctx context.Context, appNS, app, toRevision, user string) (string, error)
}

var ErrNotSupported = errors.New("this backend does not support that")

func (s *Server) extras() (KubeExtras, error) {
	if extras, ok := s.cluster.(KubeExtras); ok {
		return extras, nil
	}
	return nil, ErrNotSupported
}
