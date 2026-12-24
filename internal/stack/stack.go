// Package stack rolls back the apps that doco-cd deploys. It only changes git:
// doco-cd applies what is merged there.
package stack

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/fattyatom/clusterdeck/internal/doco"
	"github.com/fattyatom/clusterdeck/internal/gitops"
	"github.com/fattyatom/clusterdeck/internal/kube"
	"github.com/fattyatom/clusterdeck/internal/platform"
)

var ErrNotConfigured = errors.New("rollback of Docker apps is not configured")

const (
	// namesFor keeps a page that refreshes itself from asking GitHub every time.
	namesFor = time.Minute
	// namesWait keeps a slow GitHub from holding up what doco-cd says.
	namesWait = 5 * time.Second
)

type Reader interface {
	StackNames(ctx context.Context, from gitops.Stacks) ([]string, error)
	StackVersions(ctx context.Context, from gitops.Stacks, name, deployed string) ([]gitops.StackVersion, error)
}

type Writer interface {
	RollBackStack(ctx context.Context, req gitops.StackRequest) (*gitops.PullRequest, error)
}

type Docker interface {
	App(ctx context.Context, stack string) (*doco.App, error)
	Runs(ctx context.Context) ([]doco.Run, error)
	Backups(ctx context.Context, stack string) ([]doco.Backup, error)
}

type Rollbacks struct {
	From gitops.Stacks
	// Only are the stacks of From that may be rolled back; none means all.
	Only   []string
	Reader Reader
	Writer Writer
	Docker Docker
	Now    func() time.Time

	acting sync.Mutex // held for the whole of a rollback

	mu    sync.Mutex // guards what follows
	names []string
	err   error
	read  time.Time
}

func refuse(format string, args ...any) error {
	return fmt.Errorf("%w: %s", kube.ErrInvalid, fmt.Sprintf(format, args...))
}

func asked(err error) error {
	if gitops.Refused(err) {
		return refuse("%v", err)
	}
	return err
}

func (r *Rollbacks) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// Names lists the stacks that can be rolled back. When git cannot be read it
// repeats the last list, because a rollback is checked again before it is written.
func (r *Rollbacks) Names(ctx context.Context) ([]string, error) {
	r.mu.Lock()
	names, err, fresh := r.names, r.err, !r.read.IsZero() && r.now().Sub(r.read) < namesFor
	r.mu.Unlock()
	if fresh {
		return names, err
	}
	// Someone who leaves the page must not leave an error for the next.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), namesWait)
	defer cancel()
	names, err = r.Reader.StackNames(ctx, r.From)
	if len(r.Only) > 0 {
		names = slices.DeleteFunc(names, func(name string) bool { return !slices.Contains(r.Only, name) })
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.read = r.now()
	if err == nil {
		r.names, r.err = names, nil
	} else if r.names == nil {
		r.err = err
	}
	return r.names, r.err
}

func (r *Rollbacks) offered(ctx context.Context, name string) error {
	names, err := r.Names(ctx)
	if err != nil {
		return asked(err)
	}
	if !slices.Contains(names, name) {
		return refuse("%q is not a Docker app this clusterdeck can roll back", name)
	}
	return nil
}

// RollBack opens the pull request a person confirmed, and has it merged. The data
// asked for is a backup, gitops.BeforeUpdate, or "" to leave it alone.
func (r *Rollbacks) RollBack(ctx context.Context, name string, req platform.RollbackRequest, user string) (string, error) {
	if user == "" {
		return "", fmt.Errorf("%w: a rollback needs a person to ask for it", kube.ErrForbidden)
	}
	if !r.acting.TryLock() {
		return "", refuse("another rollback is being opened; try again in a moment")
	}
	defer r.acting.Unlock()
	if err := r.offered(ctx, name); err != nil {
		return "", err
	}
	if req.Confirm != name {
		return "", refuse("type %s to confirm", name)
	}
	if req.Data == "" && req.To == "" {
		return "", refuse("pick a version or a backup to go back to")
	}
	if req.Data != "" && req.Data != gitops.BeforeUpdate {
		backups, err := r.Docker.Backups(ctx, name)
		if err != nil {
			return "", err
		}
		if !slices.ContainsFunc(backups, func(b doco.Backup) bool { return gitops.Backup(b.Start, b.End) == req.Data }) {
			return "", refuse("that backup is not among the last ones of %s any more; look again", name)
		}
	}
	pr, err := r.Writer.RollBackStack(ctx, gitops.StackRequest{Stacks: r.From, Name: name, From: req.From, To: req.To, Backup: req.Data, User: user})
	if err != nil {
		return "", asked(err)
	}
	said := outcome(pr)
	if req.Data != "" && pr.Unmerged != "" && !pr.Existing {
		said += " Merge it within a day: after that the data stays as it is."
	}
	return said, nil
}

func outcome(pr *gitops.PullRequest) string {
	switch {
	case pr.Existing:
		return fmt.Sprintf("Pull request #%d already takes this app back, so nothing was merged. Check it and merge it there: %s", pr.Number, pr.URL)
	case pr.Unmerged != "":
		return fmt.Sprintf("Opened pull request #%d, but it is not merged: %s. Nothing changes until you merge it: %s", pr.Number, pr.Unmerged, pr.URL)
	}
	return fmt.Sprintf("Merged pull request #%d. doco-cd applies it the next time it looks at git, usually within a few minutes: %s", pr.Number, pr.URL)
}
