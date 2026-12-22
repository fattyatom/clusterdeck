package verify

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/url"
	"regexp"
)

var commitRE = regexp.MustCompile(`^[0-9a-f]{40}$`)

type GitHub interface {
	Get(ctx context.Context, path string, out any) error
}

type Repo struct {
	GitHub GitHub
	Owner  string
	Name   string
	Branch string
	// PolicyPath is where the repository keeps its policy.json.
	PolicyPath string
}

func (r *Repo) path(p string) string { return "/repos/" + r.Owner + "/" + r.Name + p }

func (r *Repo) Policy(ctx context.Context) (Policy, error) {
	branch := r.Branch
	if branch == "" {
		branch = "main"
	}
	var file struct {
		Encoding string `json:"encoding"`
		Content  string `json:"content"`
	}
	if err := r.GitHub.Get(ctx, r.path("/contents/"+r.PolicyPath+"?ref="+url.QueryEscape(branch)), &file); err != nil {
		return Policy{}, fmt.Errorf("policy.json: %w", err)
	}
	if file.Encoding != "base64" {
		return Policy{}, fmt.Errorf("policy.json: unexpected encoding %q", file.Encoding)
	}
	raw, err := base64.StdEncoding.DecodeString(file.Content)
	if err != nil {
		return Policy{}, fmt.Errorf("policy.json: %w", err)
	}
	return ParsePolicy(raw)
}

func (r *Repo) Contains(ctx context.Context, commit, revision string) (bool, error) {
	if !commitRE.MatchString(commit) || !commitRE.MatchString(revision) {
		return false, fmt.Errorf("compare %q with %q: not commit ids", commit, revision)
	}
	if commit == revision {
		return true, nil
	}
	var cmp struct {
		Status string `json:"status"`
	}
	// Page 2 keeps the status but leaves out the diff, which can be megabytes.
	if err := r.GitHub.Get(ctx, r.path("/compare/"+commit+"..."+revision+"?per_page=1&page=2"), &cmp); err != nil {
		return false, fmt.Errorf("compare %s with %s: %w", short(commit), short(revision), err)
	}
	switch cmp.Status {
	case "ahead", "identical":
		return true, nil
	case "behind", "diverged":
		return false, nil
	}
	return false, fmt.Errorf("compare %s with %s: unexpected status %q", short(commit), short(revision), cmp.Status)
}

func short(sha string) string { return sha[:min(len(sha), 7)] }
