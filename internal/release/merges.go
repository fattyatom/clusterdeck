package release

import (
	"context"
	"fmt"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/fattyatom/clusterdeck/internal/gitops"
	"github.com/fattyatom/clusterdeck/internal/platform"
)

type branchCommit struct {
	SHA    string `json:"sha"`
	Commit struct {
		Message string `json:"message"`
		Author  struct {
			Name string `json:"name"`
		} `json:"author"`
		Committer struct {
			Date time.Time `json:"date"`
		} `json:"committer"`
	} `json:"commit"`
	Author struct {
		Login string `json:"login"`
	} `json:"author"`
}

// Owns says whether a source is the repository these promotions read.
func (s *Promotions) Owns(src *gitops.Source) bool {
	if !s.Configured() || src == nil {
		return false
	}
	owner, repo, ok := gitops.ParseRepo(src.RepoURL)
	return ok && strings.EqualFold(owner, s.Owner) && strings.EqualFold(repo, s.Repo)
}

// MergeFor finds the merge that last changed an app as of a synced revision.
// The revision itself is only the branch's head at that time, and often
// belongs to another app. It returns nil when no commit touched the app.
func (s *Promotions) MergeFor(ctx context.Context, src gitops.Source, revision string) (*Merge, error) {
	dir := strings.Trim(src.Path, "/")
	dirs := []string{dir}
	if _, env := platform.FromFolder(dir); env != "" && path.Base(dir) == env {
		dirs = append(dirs, path.Join(path.Dir(dir), "base"))
	}
	var last *branchCommit
	for _, d := range dirs {
		q := url.Values{"sha": {revision}, "path": {d}, "per_page": {"1"}}
		var commits []branchCommit
		if err := s.GitHub.Get(ctx, s.repoPath()+"/commits?"+q.Encode(), &commits); err != nil {
			return nil, err
		}
		if len(commits) > 0 && (last == nil || commits[0].Commit.Committer.Date.After(last.Commit.Committer.Date)) {
			last = &commits[0]
		}
	}
	if last == nil {
		return nil, nil
	}

	title, _, _ := strings.Cut(last.Commit.Message, "\n")
	m := &Merge{SHA: last.SHA, Title: title, By: last.Author.Login, At: last.Commit.Committer.Date}
	if m.By == "" {
		m.By = last.Commit.Author.Name
	}
	var pulls []pull
	if err := s.GitHub.Get(ctx, s.repoPath()+"/commits/"+url.PathEscape(last.SHA)+"/pulls", &pulls); err != nil {
		return nil, err
	}
	for _, p := range pulls {
		if p.MergedAt == nil || p.MergeCommitSHA != last.SHA {
			continue
		}
		// Only the single pull request says who merged it.
		if err := s.GitHub.Get(ctx, fmt.Sprintf("%s/pulls/%d", s.repoPath(), p.Number), &p); err != nil {
			return nil, err
		}
		m.PR, m.URL, m.Title, m.At = p.Number, p.HTMLURL, p.Title, *p.MergedAt
		if p.MergedBy.Login != "" {
			m.By = p.MergedBy.Login
		}
		m.classify(p)
		break
	}
	m.By = strings.TrimSuffix(m.By, "[bot]")
	return m, nil
}

// OpenRollback finds an open pull request that already takes the app back. It
// asks GitHub each time: a cached answer could miss one that was just opened.
func (s *Promotions) OpenRollback(ctx context.Context, application, app, env string) (*Row, error) {
	q := url.Values{"state": {"open"}, "base": {s.branch()}, "per_page": {"100"}}
	var pulls []pull
	if err := s.GitHub.Get(ctx, s.repoPath()+"/pulls?"+q.Encode(), &pulls); err != nil {
		return nil, err
	}
	for _, p := range pulls {
		if row := s.rowFor(p, ParseMeta(p.Body), p.labels()); row.Kind == KindRollback && row.App == app && row.Env == env || gitops.RollbackBranchOf(p.Head.Ref, application) {
			return &row, nil
		}
	}
	return nil, nil
}

func (m *Merge) classify(p pull) {
	labels, meta := p.labels(), ParseMeta(p.Body)
	if meta != nil {
		m.From, m.To, m.RollbackOf = meta.OldTag, meta.NewTag, meta.Rollback
	}
	switch {
	case gitops.DataOnlyBranch(p.Head.Ref):
		m.Kind = KindRestore
	case labels[LabelRollback] || m.RollbackOf != 0 || strings.HasPrefix(p.Head.Ref, gitops.BranchPrefix):
		m.Kind, m.BackTo = KindRollback, gitops.BackTo(p.Head.Ref)
	case labels[LabelPromotion] || labels[LabelFolderPromotion]:
		m.Kind = KindPromotion
	}
}
