package gitops

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"sigs.k8s.io/yaml"
)

// maxVersions is how many versions of a stack are listed.
const maxVersions = 10

// Stacks says where doco-cd reads which stacks to deploy: a deployment file in
// a repository, with one YAML document per stack.
type Stacks struct {
	RepoURL string
	Branch  string
	Config  string
}

// StackRequest is a rollback of a stack. From is the newest commit of its folder.
// Without To only its data goes back, to Backup: one, or BeforeUpdate.
type StackRequest struct {
	Stacks
	Name   string
	From   string
	To     string
	Backup string
	User   string
	// Auto and Reason are of a rollback nobody asked for.
	Auto   bool
	Reason string
}

// StackVersion is a commit that changed the folder of a stack.
type StackVersion struct {
	Revision string    `json:"revision"`
	Title    string    `json:"title"`
	At       time.Time `json:"at"`
	Images   []string  `json:"images,omitempty"`
	// Running marks the version of the last deployment.
	Running bool `json:"running,omitempty"`
	// Blocked says why it cannot be gone back to.
	Blocked string `json:"blocked,omitempty"`
	// Review says why a rollback to it is left for a person to merge.
	Review string `json:"review,omitempty"`
	// Restores says that its data can go back too.
	Restores bool `json:"restores,omitempty"`
	// CopiedAt is when the next version replaced it, if its data was copied then
	// and BeforeUpdate can bring that back.
	CopiedAt *time.Time `json:"copiedAt,omitempty"`
}

// StackApp is what a stack is called where applications of Argo CD are too, so
// that one of the same name is not taken for it.
func StackApp(name string) string { return "docker/" + name }

type stack struct {
	Name          string   `json:"name"`
	WorkingDir    string   `json:"working_dir"`
	ComposeFiles  []string `json:"compose_files"`
	EnvFiles      []string `json:"env_files"`
	RepositoryURL string   `json:"repository_url"`
	Reference     string   `json:"reference"`

	entry any
}

func (s stack) dir() string { return path.Clean(strings.Trim(s.WorkingDir, "/")) }

var (
	documentMark = regexp.MustCompile(`(?m)^---(?:[ \t].*)?$`)
	stackName    = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
)

func parseStacks(raw []byte) ([]stack, error) {
	var out []stack
	for _, doc := range documentMark.Split(string(raw), -1) {
		var s stack
		if err := yaml.Unmarshal([]byte(doc), &s.entry); err != nil {
			return nil, err
		}
		if s.entry == nil {
			continue
		}
		if err := yaml.Unmarshal([]byte(doc), &s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

func (s Stacks) repo() (string, error) {
	owner, name, ok := ParseRepo(s.RepoURL)
	if !ok {
		return "", fmt.Errorf("%w: %s is not a github.com repository", ErrUnsupported, s.RepoURL)
	}
	return "/repos/" + owner + "/" + name, nil
}

func (g *GitHub) stacksAt(ctx context.Context, repo, config, ref string) ([]stack, error) {
	raw, err := g.file(ctx, repo, config, ref)
	if isStatus(err, http.StatusNotFound) {
		return nil, fmt.Errorf("%w: there is no %s at %s", ErrInvalid, config, short(ref))
	}
	if err != nil {
		return nil, err
	}
	list, err := parseStacks(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %s at %s is not valid YAML", ErrUnsupported, config, short(ref))
	}
	return list, nil
}

// supported refuses what a rollback of its folder on branch would not reach.
// Another stack of the file must not be in that folder either.
func (s stack) supported(branch string, all []stack) error {
	switch {
	case !stackName.MatchString(s.Name):
		return fmt.Errorf("%w: %q is not the name of a stack", ErrUnsupported, s.Name)
	case s.RepositoryURL != "":
		return fmt.Errorf("%w: %s comes from another repository", ErrUnsupported, s.Name)
	case s.Reference != "" && strings.TrimPrefix(s.Reference, "refs/heads/") != branch:
		return fmt.Errorf("%w: %s follows another branch", ErrUnsupported, s.Name)
	case s.dir() == "." || strings.Contains(s.WorkingDir, "..") || path.IsAbs(s.WorkingDir):
		return fmt.Errorf("%w: %s has no folder of its own", ErrUnsupported, s.Name)
	}
	for _, o := range all {
		if o.Name != s.Name && o.RepositoryURL == "" && (strings.HasPrefix(o.dir()+"/", s.dir()+"/") || strings.HasPrefix(s.dir()+"/", o.dir()+"/")) {
			return fmt.Errorf("%w: %s shares its folder with %s, which would go back too", ErrUnsupported, s.Name, o.Name)
		}
	}
	return nil
}

func (g *GitHub) stackAt(ctx context.Context, repo, name, ref string, from Stacks) (stack, error) {
	list, err := g.stacksAt(ctx, repo, from.Config, ref)
	if err != nil {
		return stack{}, err
	}
	var found []stack
	for _, s := range list {
		if s.Name == name {
			found = append(found, s)
		}
	}
	switch len(found) {
	case 0:
		return stack{}, fmt.Errorf("%w: %s does not deploy %s at %s", ErrInvalid, from.Config, name, short(ref))
	case 1:
		return found[0], found[0].supported(from.Branch, list)
	}
	return stack{}, fmt.Errorf("%w: %s names %s twice at %s", ErrUnsupported, from.Config, name, short(ref))
}

// changedSince compares two entries of a stack. The folder has to be the same
// one: only that is put back.
func (s stack) changedSince(target stack, config string) (review string, err error) {
	if s.dir() != target.dir() {
		return "", fmt.Errorf("%w: %s was in another folder then, %s", ErrUnsupported, s.Name, target.dir())
	}
	if !reflect.DeepEqual(s.entry, target.entry) {
		return "its entry in " + config + " also changed since then, and stays as it is", nil
	}
	return "", nil
}

// StackNames lists the stacks that can be rolled back.
func (g *GitHub) StackNames(ctx context.Context, from Stacks) ([]string, error) {
	repo, err := from.repo()
	if err != nil {
		return nil, err
	}
	list, err := g.stacksAt(ctx, repo, from.Config, from.Branch)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, s := range list {
		if s.supported(from.Branch, list) == nil {
			out = append(out, s.Name)
		}
	}
	return out, nil
}

// StackFolders returns the folder of every stack in the deployment file that
// comes from this repository.
func (g *GitHub) StackFolders(ctx context.Context, from Stacks) (map[string]string, error) {
	repo, err := from.repo()
	if err != nil {
		return nil, err
	}
	list, err := g.stacksAt(ctx, repo, from.Config, from.Branch)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, s := range list {
		if s.RepositoryURL == "" {
			out[s.Name] = s.dir()
		}
	}
	return out, nil
}

func (g *GitHub) commitsOf(ctx context.Context, repo, ref, dir string, count int) ([]commit, error) {
	var list []commit
	q := url.Values{"sha": {ref}, "path": {dir}, "per_page": {fmt.Sprint(count)}}
	err := g.do(ctx, http.MethodGet, repo+"/commits?"+q.Encode(), nil, &list)
	return list, err
}

// StackVersions lists the last versions of a stack's folder, newest first.
// deployed is the commit of the last deployment, or "" when it is not known.
func (g *GitHub) StackVersions(ctx context.Context, from Stacks, name, deployed string) ([]StackVersion, error) {
	repo, err := from.repo()
	if err != nil {
		return nil, err
	}
	head, err := g.stackAt(ctx, repo, name, from.Branch, from)
	if err != nil {
		return nil, err
	}
	commits, err := g.commitsOf(ctx, repo, from.Branch, head.dir(), maxVersions)
	if err != nil {
		return nil, err
	}
	running := ""
	if deployed != "" {
		// Only the mark is lost without an answer.
		if at, err := g.commitsOf(ctx, repo, deployed, head.dir(), 1); err == nil && len(at) == 1 {
			running = at[0].SHA
		}
	}
	out, errs := make([]StackVersion, len(commits)), make([]error, len(commits))
	var wg sync.WaitGroup
	for i, c := range commits {
		wg.Go(func() {
			title, _, _ := strings.Cut(c.Commit.Message, "\n")
			out[i] = StackVersion{Revision: c.SHA, Title: title, At: c.Commit.Committer.Date, Running: c.SHA == running}
			errs[i] = g.look(ctx, repo, from, head, &out[i])
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	for i := 1; i < len(out); i++ {
		if next := out[i-1]; copied(out[i].Restores, next.Restores, next.At, time.Now()) {
			out[i].CopiedAt = &next.At
		}
	}
	return out, nil
}

func (g *GitHub) look(ctx context.Context, repo string, from Stacks, head stack, v *StackVersion) error {
	then, err := g.stackAt(ctx, repo, head.Name, v.Revision, from)
	if err == nil {
		v.Review, err = head.changedSince(then, from.Config)
	}
	if Refused(err) {
		_, v.Blocked, _ = strings.Cut(err.Error(), ": ")
		return nil
	}
	if err != nil {
		return err
	}
	if v.Restores, err = g.hasRestoreStep(ctx, repo, then.dir(), v.Revision); err != nil {
		return err
	}
	// The images only help to choose, so a version without them stays.
	v.Images, _ = g.composed(ctx, repo, v.Revision, then, newRenderSet())
	return nil
}

// RollBackStack puts the folder of a stack back to an earlier commit, and merges
// that when nothing speaks against it. The data is left alone without a backup.
func (g *GitHub) RollBackStack(ctx context.Context, r StackRequest) (*PullRequest, error) {
	repo, err := r.repo()
	if err != nil {
		return nil, err
	}
	head, err := g.stackAt(ctx, repo, r.Name, r.Branch, r.Stacks)
	if err != nil {
		return nil, err
	}
	if r.Auto {
		if err := aloneIn(head.dir()); err != nil {
			return nil, err
		}
	}
	src := Source{RepoURL: r.RepoURL, Path: head.dir(), TargetRevision: r.Branch}
	req := Request{App: StackApp(r.Name), Source: src, FromRevision: r.From, ToRevision: r.To, User: r.User, Auto: r.Auto, Reason: r.Reason}
	pr, err := g.openRollback(ctx, req, r.Backup != "", func(ctx context.Context, repo string, base baseRef) (origin, error) {
		return g.checkStack(ctx, repo, r, src.Path, base)
	})
	return g.merged(ctx, src, pr, err)
}

func (g *GitHub) checkStack(ctx context.Context, repo string, r StackRequest, dir string, base baseRef) (origin, error) {
	versions, err := g.commitsOf(ctx, repo, base.head, dir, maxVersions)
	if err != nil {
		return origin{}, err
	}
	if len(versions) == 0 || versions[0].SHA != r.From {
		return origin{}, fmt.Errorf("%w: git has a newer change to %s; look again", ErrInvalid, r.Name)
	}
	if r.To != "" && !slices.ContainsFunc(versions, func(c commit) bool { return c.SHA == r.To }) {
		return origin{}, fmt.Errorf("%w: %s is not among the last %d versions of %s; roll back further with a pull request of your own", ErrInvalid, short(r.To), maxVersions, r.Name)
	}
	head, err := g.stackAt(ctx, repo, r.Name, base.head, r.Stacks)
	if err != nil {
		return origin{}, err
	}
	now := time.Now()
	var next commit
	if r.Backup == BeforeUpdate {
		if next, err = g.replacedBy(ctx, repo, dir, r, versions, now); err != nil {
			return origin{}, err
		}
	}
	request := ""
	if r.Backup != "" {
		if request, err = r.request(next, now); err != nil {
			return origin{}, err
		}
	}
	then := head
	if r.To != "" {
		if then, err = g.stackAt(ctx, repo, r.Name, r.To, r.Stacks); err != nil {
			return origin{}, err
		}
	}
	review, err := head.changedSince(then, r.Config)
	if err != nil {
		return origin{}, err
	}
	if head.dir() != dir {
		return origin{}, fmt.Errorf("%w: %s just moved to another folder; look again", ErrInvalid, r.Name)
	}
	return origin{
		intro: func(dir string, req Request) string {
			intro := fmt.Sprintf("doco-cd deploys **%s** from this repository, so a rollback has to go through git.\n\n", r.Name) + r.describeData(dir, next)
			if req.ToRevision == "" {
				return intro + "Its version and settings stay as they are. "
			}
			intro += fmt.Sprintf("This restores `%s` to how it was at `%s`. Its newest change so far is `%s`. ", dir, short(req.ToRevision), short(req.FromRevision))
			if r.Backup == "" {
				intro += "**The data in its volumes stays as it is.** "
			}
			return intro
		},
		files:   "Compose files",
		keys:    "`extends`, `include`, `env_file`, mounts and the like",
		review:  review,
		request: request,
		keep:    r.keepRequest,
		rendered: func(ctx context.Context, repo, _ string, _ ...string) (*renderSet, error) {
			set := newRenderSet()
			for ref, st := range map[string]stack{base.head: head, r.To: then} {
				if _, err := g.composed(ctx, repo, ref, st, set); err != nil {
					return nil, err
				}
			}
			return set, nil
		},
	}, nil
}
