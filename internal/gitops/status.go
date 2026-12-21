package gitops

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
)

const (
	StatusContextPrefix  = "clusterdeck/release-"
	maxStatusDescription = 140
)

var (
	commitSHA    = regexp.MustCompile(`^[0-9a-f]{40}$`)
	statusStates = map[string]bool{"pending": true, "success": true, "failure": true, "error": true}
)

type ReleaseStatus struct {
	Env         string
	State       string
	Description string
	TargetURL   string
}

func validEnv(env string) bool { return env == "testing" || env == "production" }

func (g *GitHub) PublishReleaseStatus(ctx context.Context, src Source, sha string, st ReleaseStatus) error {
	owner, name, ok := ParseRepo(src.RepoURL)
	if !ok {
		return fmt.Errorf("%w: %s is not a github.com repository", ErrUnsupported, src.RepoURL)
	}
	if !validEnv(st.Env) || !statusStates[st.State] || !commitSHA.MatchString(sha) {
		return fmt.Errorf("%w: status %q for %q on commit %q", ErrInvalid, st.State, st.Env, sha)
	}
	description := []rune(st.Description)
	if len(description) > maxStatusDescription {
		description = append(description[:maxStatusDescription-1], '…')
	}
	body := map[string]string{"context": StatusContextPrefix + st.Env, "state": st.State, "description": string(description)}
	if st.TargetURL != "" {
		body["target_url"] = st.TargetURL
	}
	err := g.do(ctx, http.MethodPost, "/repos/"+owner+"/"+name+"/statuses/"+sha, body, nil)
	if IsForbidden(err) {
		return fmt.Errorf("publishing a release status needs the GitHub permission Commit statuses: write: %w", err)
	}
	return err
}
