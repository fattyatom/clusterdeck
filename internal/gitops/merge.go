package gitops

import (
	"context"
	"fmt"
	"net/http"
	"path"
	"strings"
	"time"
)

const (
	mergeTries       = 3
	defaultMergeWait = 2 * time.Second
)

// MergeRollback merges a rollback pull request this process just opened. It
// pins the commit it wrote, so nothing pushed since can be merged with it.
func (g *GitHub) MergeRollback(ctx context.Context, src Source, pr *PullRequest) error {
	owner, name, ok := ParseRepo(src.RepoURL)
	if !ok {
		return fmt.Errorf("%w: %s is not a github.com repository", ErrUnsupported, src.RepoURL)
	}
	switch {
	case pr.Existing || pr.head == "" || !strings.HasPrefix(pr.Branch, BranchPrefix):
		return fmt.Errorf("%w: only a rollback pull request that was just opened is merged", ErrInvalid)
	case pr.Review != "":
		return fmt.Errorf("%w: it needs a look first: %s", ErrInvalid, pr.Review)
	}
	body := map[string]string{
		"sha": pr.head, "merge_method": "squash",
		"commit_title":   fmt.Sprintf("%s (#%d)", pr.title, pr.Number),
		"commit_message": strings.TrimSpace(strings.TrimPrefix(pr.message, pr.title)),
	}
	wait := g.MergeWait
	if wait <= 0 {
		wait = defaultMergeWait
	}
	for try := 1; ; try++ {
		err := g.do(ctx, http.MethodPut, fmt.Sprintf("/repos/%s/%s/pulls/%d/merge", owner, name, pr.Number), body, nil)
		// 405 is also what GitHub says while it still works out whether a new pull request can be merged.
		if err == nil || try == mergeTries || !isStatus(err, http.StatusMethodNotAllowed) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}

// RollBack opens the pull request of a rollback a person confirmed, or of an
// automatic one in testing, and merges it when nothing speaks against that. Without a release and a snapshot it
// leaves the data alone.
func (g *GitHub) RollBack(ctx context.Context, req RestoreRequest) (*PullRequest, error) {
	if req.Auto {
		if err := aloneIn(req.Source.Path); err != nil {
			return nil, err
		}
	}
	open := g.OpenRestoreRollback
	if req.ReleaseID == "" && req.Snapshot == "" && !req.DataOnly {
		open = func(ctx context.Context, req RestoreRequest) (*PullRequest, error) {
			return g.OpenRollback(ctx, req.Request)
		}
	}
	pr, err := open(ctx, req)
	return g.merged(ctx, req.Source, pr, err)
}

// merged merges what open just returned, or says on it why that did not happen.
func (g *GitHub) merged(ctx context.Context, src Source, pr *PullRequest, err error) (*PullRequest, error) {
	if err != nil || pr.Existing {
		return pr, err
	}
	if err := g.MergeRollback(ctx, src, pr); err != nil {
		pr.Unmerged = err.Error()
	}
	return pr, nil
}

// aloneIn refuses to merge a rollback nobody asked for, except in a folder of
// the testing environment. No setting lifts this.
func aloneIn(dir string) error {
	if path.Base(strings.Trim(dir, "/")) != "testing" {
		return fmt.Errorf("%w: only a testing folder is rolled back without a person, and %s is none", ErrInvalid, dir)
	}
	return nil
}
