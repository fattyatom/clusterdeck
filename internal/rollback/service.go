package rollback

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/fattyatom/clusterdeck/internal/gitops"
	"github.com/fattyatom/clusterdeck/internal/kube"
)

type Apps interface {
	ArgoApplication(ctx context.Context, namespace, name string) (kube.ArgoApplication, error)
}

type Git interface {
	BeforeWriting(allow func(app string) error)
	OpenRollback(ctx context.Context, req gitops.Request) (*gitops.PullRequest, error)
	RollBack(ctx context.Context, req gitops.RestoreRequest) (*gitops.PullRequest, error)
	RollBackStack(ctx context.Context, req gitops.StackRequest) (*gitops.PullRequest, error)
}

type Rules struct {
	// Repo (owner/name) and Branch are the only ones written to.
	Repo, Branch string
	// ArgoNamespace is where Applications are trusted from.
	ArgoNamespace string
	// Namespaces are the destinations of the applications that may be rolled back.
	Namespaces []string
	// StackConfig is the deployment file of doco-cd whose stacks may be rolled
	// back. Without one no stack is.
	StackConfig string
	// Stacks are the only ones of that file that may be rolled back; none means all.
	Stacks []string
	// AutoApps are what may be rolled back without a person: applications by
	// name, stacks as gitops.StackApp names them. Without any, nothing is.
	AutoApps []string
	// AppInterval is the least time between two rollbacks of an application.
	AppInterval time.Duration
	// HourlyLimit is how many rollbacks an hour may have in total, at least 1.
	HourlyLimit int
}

const (
	maxUser   = 200
	maxReason = 300
	// workTime bounds one rollback, which goes on when the request is given up:
	// stopping halfway can leave a pull request open that was to be merged.
	workTime = 2 * time.Minute
	// An app that fails again within a day, or many that fail at once, point to
	// something a rollback does not repair.
	autoInterval    = 24 * time.Hour
	autoHourlyLimit = 2
)

var (
	applicationName = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]{0,251}[a-z0-9])?$`)
	stackName       = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,251}$`)
	// The version to leave only names the branch and the pull request. It is not
	// looked up: Argo CD lists no version whose sync failed.
	commitID = regexp.MustCompile(`^[0-9a-f]{7,64}$`)
	// A user is written to a commit message and to Markdown.
	userName = regexp.MustCompile(`^[\p{L}\p{M}\p{N}][\p{L}\p{M}\p{N} ._%+@'|:-]*$`)
)

// Service rolls applications back in git for a clusterdeck it does not trust:
// it takes from it which application, which earlier version and which snapshot,
// and looks the rest up itself.
type Service struct {
	apps   Apps
	git    Git
	rules  Rules
	logger *slog.Logger
	now    func() time.Time

	acting sync.Mutex // guards what follows, for the whole of a rollback
	opened []opening
	alone  bool // the rollback under way is merged without a person
}

type opening struct {
	app   string
	at    time.Time
	alone bool
}

func NewService(apps Apps, git Git, rules Rules, logger *slog.Logger) *Service {
	s := &Service{apps: apps, git: git, rules: rules, logger: logger, now: time.Now}
	git.BeforeWriting(s.withinLimits)
	return s
}

func refuse(format string, args ...any) error {
	return fmt.Errorf("%w: %s", gitops.ErrInvalid, fmt.Sprintf(format, args...))
}

// RollBack does what a request asks for, or says why not, and logs either.
func (s *Service) RollBack(ctx context.Context, req Request) (*gitops.PullRequest, error) {
	attrs := []any{"user", req.User, "auto", req.Auto, "application", req.Application, "stack", req.Stack, "from", req.From, "to", req.To, "snapshot", req.Snapshot}
	pr, err := s.rollBack(ctx, req)
	if err != nil {
		s.logger.Warn("rollback refused or failed", append(attrs, "error", err.Error())...)
		return nil, err
	}
	s.logger.Info("rollback", append(attrs, "pull_request", pr.URL, "existing", pr.Existing, "merged", req.Merge && !pr.Existing && pr.Unmerged == "", "unmerged", pr.Unmerged)...)
	return pr, nil
}

func (s *Service) rollBack(ctx context.Context, req Request) (*gitops.PullRequest, error) {
	if !s.acting.TryLock() {
		return nil, refuse("another rollback is being opened; try again in a moment")
	}
	defer s.acting.Unlock()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), workTime)
	defer cancel()

	if err := req.check(); err != nil {
		return nil, err
	}
	app := req.Application
	if req.Stack != "" {
		app = gitops.StackApp(req.Stack)
	}
	s.alone = req.Auto && req.Merge
	if s.alone && !slices.Contains(s.rules.AutoApps, app) {
		return nil, refuse("automatic rollback is not allowed for %s", app)
	}
	if req.Auto {
		req.User, req.Reason = "clusterdeck", oneLine(req.Reason)
	}
	if req.Stack != "" {
		return s.rollBackStack(ctx, req)
	}
	src, err := s.source(ctx, req)
	if err != nil {
		return nil, err
	}
	git := gitops.Request{App: req.Application, Source: src, FromRevision: req.From, ToRevision: req.To, User: req.User, Auto: req.Auto, Reason: req.Reason}
	var pr *gitops.PullRequest
	if req.Merge {
		pr, err = s.git.RollBack(ctx, gitops.RestoreRequest{Request: git, ReleaseID: req.Release, Snapshot: req.Snapshot, DataOnly: req.DataOnly})
	} else {
		pr, err = s.git.OpenRollback(ctx, git)
	}
	return s.counted(req.Application, pr, err)
}

func (s *Service) rollBackStack(ctx context.Context, req Request) (*gitops.PullRequest, error) {
	if s.rules.StackConfig == "" {
		return nil, refuse("the rollback service is not set up for stacks of doco-cd")
	}
	if len(s.rules.Stacks) > 0 && !slices.Contains(s.rules.Stacks, req.Stack) {
		return nil, refuse("the rollback service may not roll back the stack %q", req.Stack)
	}
	pr, err := s.git.RollBackStack(ctx, gitops.StackRequest{
		Stacks: gitops.Stacks{RepoURL: "https://github.com/" + s.rules.Repo, Branch: s.rules.Branch, Config: s.rules.StackConfig},
		Name:   req.Stack, From: req.From, To: req.To, Backup: req.Snapshot, User: req.User, Auto: req.Auto, Reason: req.Reason,
	})
	return s.counted(gitops.StackApp(req.Stack), pr, err)
}

func (s *Service) counted(app string, pr *gitops.PullRequest, err error) (*gitops.PullRequest, error) {
	if err != nil {
		return nil, err
	}
	if !pr.Existing {
		s.opened = append(s.opened, opening{app: app, at: s.now(), alone: s.alone})
	}
	return pr, nil
}

// check refuses what no application could make right.
func (r Request) check() error {
	data := r.Release != "" || r.Snapshot != "" || r.DataOnly
	switch {
	case r.Auto && r.Stack != "" && data:
		return refuse("the data of a stack is never restored automatically")
	case r.Auto && r.DataOnly:
		return refuse("an automatic rollback goes back to a version, never only to older data")
	case r.Stack != "" && (r.Application != "" || r.Release != "" || !r.Merge):
		return refuse("a stack is only rolled back alone, without a release, and to be merged")
	case r.Stack != "" && !stackName.MatchString(r.Stack):
		return refuse("%q is not the name of a stack", r.Stack)
	case r.Stack != "" && !r.DataOnly && !commitID.MatchString(r.To):
		return refuse("%q is not a commit to go back to", r.To)
	case r.Stack == "" && !applicationName.MatchString(r.Application):
		return refuse("%q is not the name of an application", r.Application)
	case !r.Auto && (len(r.User) > maxUser || !userName.MatchString(r.User)):
		return refuse("the user must be a name or an address of at most %d bytes", maxUser)
	case !commitID.MatchString(r.From):
		return refuse("%q is not a commit to go back from", r.From)
	case data && !r.Merge:
		return refuse("data is only restored by a rollback that is merged")
	case r.Stack != "" && r.DataOnly && r.Snapshot == "":
		return refuse("restoring data needs a backup")
	case r.Stack == "" && data && (r.Release == "" || r.Snapshot == ""):
		return refuse("restoring data needs a release and a snapshot")
	case r.DataOnly && r.To != "":
		return refuse("a request for only data names no version to go back to")
	}
	return nil
}

// source says where the application lives in git, once it is one this service
// may change and Argo CD has deployed the version to go back to.
func (s *Service) source(ctx context.Context, req Request) (gitops.Source, error) {
	a, err := s.apps.ArgoApplication(ctx, s.rules.ArgoNamespace, req.Application)
	if apierrors.IsNotFound(err) {
		return gitops.Source{}, refuse("there is no application %s", req.Application)
	}
	if err != nil {
		s.logger.Error("application not read", "application", req.Application, "error", err.Error())
		return gitops.Source{}, fmt.Errorf("the application %s could not be read from Argo CD", req.Application)
	}
	if a.Destination == "" || !slices.Contains(s.rules.Namespaces, a.Destination) {
		return gitops.Source{}, refuse("%s deploys to namespace %q, which the rollback service may not change", a.Name, a.Destination)
	}
	if a.Source == nil {
		return gitops.Source{}, refuse("%s does not come from a folder of a repository", a.Name)
	}
	src := *a.Source
	if owner, name, ok := gitops.ParseRepo(src.RepoURL); !ok || !strings.EqualFold(owner+"/"+name, s.rules.Repo) {
		return gitops.Source{}, refuse("%s comes from another repository than the rollback service writes to", a.Name)
	}
	switch src.TargetRevision {
	case s.rules.Branch, "HEAD", "":
		src.TargetRevision = s.rules.Branch
	default:
		return gitops.Source{}, refuse("%s follows another branch than the rollback service writes to", a.Name)
	}
	deployed := func(rev string) bool {
		return rev != "" && slices.ContainsFunc(a.History, func(h kube.SyncRecord) bool { return h.Revision == rev })
	}
	if !req.DataOnly && !deployed(req.To) {
		return gitops.Source{}, refuse("%q is not among the last versions Argo CD deployed of %s; roll back further with a pull request of your own", req.To, a.Name)
	}
	return src, nil
}

// withinLimits is asked by git once a request holds, before it writes. Only
// what was opened counts, so a failure can be tried again at once.
func (s *Service) withinLimits(app string) error {
	now := s.now()
	s.opened = slices.DeleteFunc(s.opened, func(o opening) bool { return now.Sub(o.at) >= max(autoInterval, s.rules.AppInterval) })
	if s.alone {
		if err := s.withinAutoLimits(app, now); err != nil {
			return err
		}
	}
	var hour []opening
	for _, o := range s.opened {
		if wait := s.rules.AppInterval - now.Sub(o.at); o.app == app && wait > 0 {
			return refuse("%s had a rollback a moment ago; try again in %s, or use GitHub", app, wait.Round(time.Second))
		}
		if now.Sub(o.at) < time.Hour {
			hour = append(hour, o)
		}
	}
	if len(hour) >= s.rules.HourlyLimit {
		wait := time.Hour - now.Sub(hour[len(hour)-s.rules.HourlyLimit].at)
		return refuse("there were %d rollbacks within an hour, which is the limit; try again in %s, or use GitHub", len(hour), wait.Round(time.Second))
	}
	return nil
}

func (s *Service) withinAutoLimits(app string, now time.Time) error {
	recent := 0
	for _, o := range s.opened {
		if o.app == app && now.Sub(o.at) < autoInterval {
			return refuse("%s was already rolled back within 24 hours, so a person has to look at it", app)
		}
		if o.alone && now.Sub(o.at) < time.Hour {
			recent++
		}
	}
	if recent >= autoHourlyLimit {
		return refuse("there were %d automatic rollbacks within an hour, which points to a cause outside the apps", recent)
	}
	return nil
}

// oneLine keeps a reason from starting a line of its own in a commit message.
func oneLine(s string) string {
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) }), " ")
	if r := []rune(s); len(r) > maxReason {
		s = string(r[:maxReason])
	}
	return s
}
