package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/fattyatom/clusterdeck/internal/doco"
	"github.com/fattyatom/clusterdeck/internal/gitops"
	"github.com/fattyatom/clusterdeck/internal/kube"
	"github.com/fattyatom/clusterdeck/internal/metrics"
	"github.com/fattyatom/clusterdeck/internal/netfail"
	"github.com/fattyatom/clusterdeck/internal/release"
	"github.com/fattyatom/clusterdeck/internal/stack"
)

type Docker interface {
	Report(ctx context.Context) (*doco.Report, error)
}

// Stacks rolls Docker apps back in git.
type Stacks interface {
	Names(ctx context.Context) ([]string, error)
	Versions(ctx context.Context, name string) ([]gitops.StackVersion, error)
	Backups(ctx context.Context, name string) ([]stack.Backup, error)
	RollBack(ctx context.Context, name string, req stack.Request, user string) (string, error)
}

type Releases interface {
	Releases(applications []string) release.List
	Activity(ctx context.Context) release.Activity
	Plan(id string) (release.Plan, error)
	Rollback(ctx context.Context, id string, req release.RollbackRequest, user string) (string, error)
}

type Login interface {
	User(r *http.Request) string
	LoginURL(next string) string
	Routes(mux *http.ServeMux)
}

type Options struct {
	ClusterName      string
	AuthHeader       string
	Login            Login
	AllowedUsers     []string
	ViewOnlyUsers    []string
	ActionsEnabled   bool
	ActionNamespaces []string
	AutoRollback     bool
	// AutoRollbackApps are rolled back in git without a person.
	AutoRollbackApps []string
	GitRollback      bool
	Releases         Releases
	Docker           Docker
	Stacks           Stacks
	// AutoStacks names the stacks that are rolled back without a person, with
	// what was last done about each.
	AutoStacks func() map[string]*stack.Note
	Static     fs.FS
	Logger     *slog.Logger
	Now        func() time.Time
}

type Server struct {
	cluster  Provider
	metrics  metrics.Provider
	opts     Options
	allowed  map[string]bool
	viewOnly map[string]bool
	mux      *http.ServeMux
}

const (
	anonymous     = "anonymous"
	actionHeader  = "X-Requested-With"
	actionValue   = "clusterdeck"
	maxBodyBytes  = 64 << 10
	defaultWindow = time.Hour

	rollbackTimeout = 2 * time.Minute
)

var windows = map[string]time.Duration{
	"1h": time.Hour, "6h": 6 * time.Hour, "24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour,
}

func New(cluster Provider, provider metrics.Provider, opts Options) *Server {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if provider == nil {
		provider = metrics.None{}
	}
	s := &Server{cluster: cluster, metrics: provider, opts: opts, allowed: lowerSet(opts.AllowedUsers), viewOnly: lowerSet(opts.ViewOnlyUsers), mux: http.NewServeMux()}

	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	if opts.Login != nil {
		opts.Login.Routes(s.mux)
	}
	s.mux.Handle("GET /api/config", s.read(s.handleConfig))
	s.mux.Handle("GET /api/overview", s.read(s.handleOverview))
	s.mux.Handle("GET /api/apps", s.read(s.handleApps))
	s.mux.Handle("GET /api/backups", s.read(s.handleBackups))
	s.mux.Handle("GET /api/restores", s.read(s.handleRestores))
	s.mux.Handle("GET /api/metrics/{panel}", s.read(s.handleMetrics))
	s.mux.Handle("GET /api/pods/{ns}/{pod}/logs", s.read(s.handleLogs))
	s.mux.Handle("GET /api/rollouts/{ns}/{app}", s.read(s.handleRollouts))
	s.mux.Handle("GET /api/docker", s.read(s.handleDocker))
	s.mux.Handle("GET /api/docker/{stack}/versions", s.read(s.handleStackVersions))
	s.mux.Handle("GET /api/docker/{stack}/backups", s.read(s.handleStackBackups))
	s.mux.Handle("POST /api/docker/{stack}/rollback", s.action(s.handleStackRollback))
	s.mux.Handle("GET /api/releases", s.read(s.handleReleases))
	s.mux.Handle("GET /api/releases/{id}/rollback", s.read(s.handleRollbackPlan))
	s.mux.Handle("POST /api/releases/{id}/rollback", s.action(s.handleReleaseRollback))
	s.mux.Handle("GET /api/activity", s.read(s.handleActivity))
	s.mux.Handle("POST /api/deployments/{ns}/{name}/rollback", s.action(s.handleRollback))
	s.mux.Handle("POST /api/argo/{ns}/{app}/rollback-pr", s.action(s.handleRollbackPR))
	s.mux.Handle("POST /api/cronjobs/{ns}/{name}/run", s.action(s.handleRunCronJob))
	s.mux.Handle("POST /api/restores/{ns}/{name}/run", s.action(s.handleRunRestore))
	s.mux.Handle("POST /api/workloads/{ns}/{kind}/{name}/restart", s.action(s.handleRestart))
	s.mux.Handle("POST /api/pods/{ns}/{pod}/restart", s.action(s.handleRestartPod))
	s.mux.Handle("POST /api/argo/{ns}/{app}/sync", s.action(s.handleSync))
	if opts.Static != nil {
		s.mux.Handle("GET /", s.authenticated(http.FileServerFS(opts.Static)))
	}
	return s
}

func lowerSet(users []string) map[string]bool {
	set := map[string]bool{}
	for _, u := range users {
		set[strings.ToLower(u)] = true
	}
	return set
}

// isViewOnly wins over the allowlist, so a user on both lists cannot act.
func (s *Server) isViewOnly(user string) bool { return s.viewOnly[strings.ToLower(user)] }

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'")
	s.mux.ServeHTTP(w, r)
}

type userKey struct{}

func userFrom(r *http.Request) string {
	if u, ok := r.Context().Value(userKey{}).(string); ok {
		return u
	}
	return anonymous
}

func (s *Server) identify(r *http.Request) (string, int) {
	var user string
	switch {
	case s.opts.Login != nil:
		user = s.opts.Login.User(r)
	case s.opts.AuthHeader != "":
		user = strings.TrimSpace(r.Header.Get(s.opts.AuthHeader))
	default:
		return anonymous, 0
	}
	if user == "" {
		return "", http.StatusUnauthorized
	}
	if len(s.allowed) > 0 && !s.allowed[strings.ToLower(user)] && !s.isViewOnly(user) {
		return "", http.StatusForbidden
	}
	return user, 0
}

func (s *Server) authenticated(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, status := s.identify(r)
		if status == http.StatusUnauthorized && s.opts.Login != nil {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				writeJSON(w, status, map[string]string{"error": "sign in required", "login": s.opts.Login.LoginURL("/")})
			} else {
				http.Redirect(w, r, s.opts.Login.LoginURL(r.URL.RequestURI()), http.StatusFound)
			}
			return
		}
		if status != 0 {
			http.Error(w, http.StatusText(status), status)
			return
		}
		if renewer, ok := s.opts.Login.(interface {
			Renew(http.ResponseWriter, *http.Request)
		}); ok {
			renewer.Renew(w, r)
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey{}, user)))
	})
}

func (s *Server) read(h func(http.ResponseWriter, *http.Request) error) http.Handler {
	return s.authenticated(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := h(w, r); err != nil {
			s.fail(w, r, err)
		}
	}))
}

func (s *Server) action(h func(http.ResponseWriter, *http.Request) (string, error)) http.Handler {
	return s.authenticated(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user := userFrom(r)
		if !s.opts.ActionsEnabled || user == anonymous {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "actions are disabled"})
			return
		}
		if s.isViewOnly(user) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "your account is view-only"})
			return
		}
		if r.Header.Get(actionHeader) != actionValue {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "missing " + actionHeader + " header"})
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		result, err := h(w, r)
		attrs := []any{"user", user, "action", r.Pattern, "path", r.URL.Path}
		if err != nil {
			s.opts.Logger.Warn("action refused or failed", append(attrs, "error", err.Error())...)
			s.fail(w, r, err)
			return
		}
		s.opts.Logger.Info("action", append(attrs, "result", result)...)
		writeJSON(w, http.StatusOK, map[string]string{"result": result})
	}))
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, kube.ErrInvalid), errors.Is(err, metrics.ErrUnknownPanel):
		status = http.StatusBadRequest
	case errors.Is(err, kube.ErrForbidden):
		status = http.StatusForbidden
	case errors.Is(err, metrics.ErrNotConfigured), errors.Is(err, release.ErrNotConfigured), errors.Is(err, doco.ErrNotConfigured), errors.Is(err, stack.ErrNotConfigured), errors.Is(err, ErrNotSupported):
		status = http.StatusNotImplemented
	case apierrors.IsNotFound(err):
		status = http.StatusNotFound
	case apierrors.IsForbidden(err):
		status = http.StatusForbidden
	}
	if status == http.StatusInternalServerError {
		s.opts.Logger.Error("request failed", "path", r.URL.Path, "error", err.Error())
	}
	writeJSON(w, status, map[string]string{"error": netfail.Text(err)})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// mayAct says where the user asking may act, so that the pages offer nothing
// that would be refused. Each action still checks for itself.
func (s *Server) mayAct(r *http.Request) func(namespace string) bool {
	on := s.actionsOn(userFrom(r))
	return func(namespace string) bool {
		return on && (len(s.opts.ActionNamespaces) == 0 || slices.Contains(s.opts.ActionNamespaces, namespace))
	}
}

func (s *Server) actionsOn(user string) bool {
	return s.opts.ActionsEnabled && user != anonymous && !s.isViewOnly(user)
}

func (s *Server) jobs(r *http.Request) ([]kube.ScheduledJob, error) {
	jobs, err := s.cluster.ScheduledJobs(r.Context())
	may := s.mayAct(r)
	for i := range jobs {
		jobs[i].CanAct = may(jobs[i].Namespace)
	}
	return jobs, err
}

func (s *Server) templates(r *http.Request) ([]kube.RestoreTemplate, error) {
	templates, err := s.cluster.RestoreTemplates(r.Context())
	may := s.mayAct(r)
	for i := range templates {
		templates[i].CanAct = templates[i].Error == "" && may(templates[i].Namespace)
	}
	return templates, err
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) error {
	writeJSON(w, http.StatusOK, map[string]any{
		"clusterName":      s.opts.ClusterName,
		"user":             userFrom(r),
		"actionsEnabled":   s.actionsOn(userFrom(r)),
		"actionNamespaces": s.actionNamespaces(),
		"metricsProvider":  s.metrics.Name(),
		"autoRollback":     s.opts.AutoRollback,
		"autoRollbackApps": append([]string{}, s.opts.AutoRollbackApps...),
		"gitRollback":      s.opts.GitRollback,
		"releases":         s.opts.Releases != nil,
		"docker":           s.opts.Docker != nil,
		"panels":           metrics.Panels,
		"logout":           s.logoutPath(),
	})
	return nil
}

func (s *Server) actionNamespaces() []string {
	if s.opts.ActionNamespaces == nil {
		return []string{}
	}
	return s.opts.ActionNamespaces
}

func (s *Server) logoutPath() string {
	if s.opts.Login == nil {
		return ""
	}
	return "/auth/logout"
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) error {
	ov, err := s.cluster.Overview(r.Context())
	if err != nil {
		return err
	}
	if apps, err := s.cluster.Apps(r.Context()); err == nil {
		ov.SetOwners(apps)
	} else {
		s.opts.Logger.Error("overview without the apps of its pods", "path", r.URL.Path, "error", err.Error())
	}
	writeJSON(w, http.StatusOK, ov)
	return nil
}

// appList still answers when backups cannot be read, and says why they are missing.
type appList struct {
	Environments []kube.Environment `json:"environments"`
	BackupError  string             `json:"backupError,omitempty"`
}

func (s *Server) handleApps(w http.ResponseWriter, r *http.Request) error {
	apps, err := s.cluster.Apps(r.Context())
	if err != nil {
		return err
	}
	may := s.mayAct(r)
	for i := range apps {
		apps[i].CanAct = may(apps[i].Namespace)
	}
	jobs, jobsErr := s.jobs(r)
	templates, templatesErr := s.templates(r)
	out := appList{Environments: kube.Catalog(apps, jobs, templates)}
	if err := cmp.Or(jobsErr, templatesErr); err != nil {
		s.opts.Logger.Error("backups unavailable", "path", r.URL.Path, "error", err.Error())
		out.BackupError = netfail.Text(err)
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

func (s *Server) handleBackups(w http.ResponseWriter, r *http.Request) error {
	jobs, err := s.jobs(r)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, jobs)
	return nil
}

func (s *Server) handleRestores(w http.ResponseWriter, r *http.Request) error {
	templates, err := s.templates(r)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, templates)
	return nil
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) error {
	window := defaultWindow
	if q := r.URL.Query().Get("range"); q != "" {
		d, ok := windows[q]
		if !ok {
			return errors.Join(kube.ErrInvalid, errors.New("range must be one of 1h, 6h, 24h, 7d"))
		}
		window = d
	}
	end := s.opts.Now()
	series, err := s.metrics.Query(r.Context(), r.PathValue("panel"), end.Add(-window), end, metrics.StepFor(window))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, series)
	return nil
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) error {
	q, err := logQuery(r)
	if err != nil {
		return errors.Join(kube.ErrInvalid, err)
	}
	extras, err := s.extras()
	if err != nil {
		return err
	}
	logs, err := extras.PodLogs(r.Context(), r.PathValue("ns"), r.PathValue("pod"), q)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, logs)
	return nil
}

func logQuery(r *http.Request) (kube.LogQuery, error) {
	v := r.URL.Query()
	q := kube.LogQuery{Container: v.Get("container"), Tail: 500, Contains: strings.TrimSpace(v.Get("q")), Previous: v.Get("previous") == "true"}
	if t := v.Get("tail"); t != "" {
		n, err := strconv.ParseInt(t, 10, 64)
		if err != nil || n < 1 || n > 5000 {
			return q, errors.New("tail must be 1-5000")
		}
		q.Tail = n
	}
	for name, dst := range map[string]*time.Time{"since": &q.Since, "until": &q.Until} {
		if t := v.Get(name); t != "" {
			parsed, err := time.Parse(time.RFC3339, t)
			if err != nil {
				return q, fmt.Errorf("%s must be an RFC 3339 time", name)
			}
			*dst = parsed
		}
	}
	for _, l := range strings.Split(v.Get("level"), ",") {
		if l = strings.TrimSpace(strings.ToLower(l)); l != "" {
			if !kube.ValidLevel(l) {
				return q, fmt.Errorf("level must be one of %s or unknown", strings.Join(kube.Levels, ", "))
			}
			q.Levels = append(q.Levels, l)
		}
	}
	if len(q.Contains) > 200 {
		return q, errors.New("q must be at most 200 characters")
	}
	return q, nil
}

func (s *Server) handleRollouts(w http.ResponseWriter, r *http.Request) error {
	extras, err := s.extras()
	if err != nil {
		return err
	}
	rollouts, err := extras.Rollouts(r.Context(), r.PathValue("ns"), r.PathValue("app"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, rollouts)
	return nil
}

func (s *Server) handleRollback(_ http.ResponseWriter, r *http.Request) (string, error) {
	var body struct {
		Revision int64 `json:"revision"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		return "", errors.Join(kube.ErrInvalid, err)
	}
	if body.Revision < 0 {
		return "", errors.Join(kube.ErrInvalid, errors.New("revision must be 0 (previous) or a revision number"))
	}
	extras, err := s.extras()
	if err != nil {
		return "", err
	}
	return extras.Rollback(r.Context(), r.PathValue("ns"), r.PathValue("name"), body.Revision, userFrom(r))
}

func (s *Server) handleRollbackPR(_ http.ResponseWriter, r *http.Request) (string, error) {
	var body struct {
		Revision string `json:"revision"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		return "", errors.Join(kube.ErrInvalid, err)
	}
	extras, err := s.extras()
	if err != nil {
		return "", err
	}
	return extras.RollbackPR(r.Context(), r.PathValue("ns"), r.PathValue("app"), body.Revision, userFrom(r))
}

func (s *Server) handleRunCronJob(_ http.ResponseWriter, r *http.Request) (string, error) {
	return s.cluster.RunCronJob(r.Context(), r.PathValue("ns"), r.PathValue("name"), userFrom(r))
}

func (s *Server) handleRunRestore(_ http.ResponseWriter, r *http.Request) (string, error) {
	var body struct {
		Confirm string            `json:"confirm"`
		Params  map[string]string `json:"params"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		return "", errors.Join(kube.ErrInvalid, err)
	}
	return s.cluster.RunRestore(r.Context(), r.PathValue("ns"), r.PathValue("name"), body.Params, body.Confirm, userFrom(r))
}

func (s *Server) handleRestart(_ http.ResponseWriter, r *http.Request) (string, error) {
	ns, kind, name := r.PathValue("ns"), r.PathValue("kind"), r.PathValue("name")
	if err := s.cluster.RestartWorkload(r.Context(), ns, kind, name); err != nil {
		return "", err
	}
	return "restarted " + kind + "/" + name, nil
}

func (s *Server) handleRestartPod(_ http.ResponseWriter, r *http.Request) (string, error) {
	extras, err := s.extras()
	if err != nil {
		return "", err
	}
	ns, pod := r.PathValue("ns"), r.PathValue("pod")
	if err := extras.RestartPod(r.Context(), ns, pod); err != nil {
		return "", err
	}
	return "deleted pod " + ns + "/" + pod + "; its controller starts a new one", nil
}

func (s *Server) handleSync(_ http.ResponseWriter, r *http.Request) (string, error) {
	return s.cluster.SyncArgo(r.Context(), r.PathValue("ns"), r.PathValue("app"), userFrom(r))
}

func (s *Server) handleDocker(w http.ResponseWriter, r *http.Request) error {
	if s.opts.Docker == nil {
		return doco.ErrNotConfigured
	}
	rep, err := s.opts.Docker.Report(r.Context())
	if err != nil {
		return err
	}
	out := struct {
		*doco.Report
		Rollbacks []string               `json:"rollbacks"`
		Auto      map[string]*stack.Note `json:"auto"`
	}{rep, []string{}, map[string]*stack.Note{}}
	if s.opts.AutoStacks != nil {
		out.Auto = s.opts.AutoStacks()
	}
	if s.opts.Stacks != nil {
		if names, err := s.opts.Stacks.Names(r.Context()); err != nil {
			s.opts.Logger.Error("stacks not read from git", "error", err.Error())
			rep.Notices = append(rep.Notices, "Rollbacks: which apps can be rolled back could not be read from git")
		} else {
			out.Rollbacks = names
		}
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

func (s *Server) handleStackVersions(w http.ResponseWriter, r *http.Request) error {
	if s.opts.Stacks == nil {
		return stack.ErrNotConfigured
	}
	versions, err := s.opts.Stacks.Versions(r.Context(), r.PathValue("stack"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, versions)
	return nil
}

func (s *Server) handleStackBackups(w http.ResponseWriter, r *http.Request) error {
	if s.opts.Stacks == nil {
		return stack.ErrNotConfigured
	}
	backups, err := s.opts.Stacks.Backups(r.Context(), r.PathValue("stack"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, backups)
	return nil
}

func (s *Server) handleStackRollback(_ http.ResponseWriter, r *http.Request) (string, error) {
	if s.opts.Stacks == nil {
		return "", stack.ErrNotConfigured
	}
	var body stack.Request
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		return "", errors.Join(kube.ErrInvalid, err)
	}
	// A closed page must not leave a rollback between its pull request and its merge.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), rollbackTimeout)
	defer cancel()
	return s.opts.Stacks.RollBack(ctx, r.PathValue("stack"), body, userFrom(r))
}

func (s *Server) handleReleases(w http.ResponseWriter, r *http.Request) error {
	if s.opts.Releases == nil {
		return release.ErrNotConfigured
	}
	applications := r.URL.Query()["application"]
	if len(applications) == 0 {
		return errors.Join(kube.ErrInvalid, errors.New("name at least one application"))
	}
	list := s.opts.Releases.Releases(applications)
	may := s.mayAct(r)
	for id, offer := range list.Offers {
		offer.CanAct = may(offer.Namespace)
		list.Offers[id] = offer
	}
	writeJSON(w, http.StatusOK, list)
	return nil
}

func (s *Server) handleRollbackPlan(w http.ResponseWriter, r *http.Request) error {
	if s.opts.Releases == nil {
		return release.ErrNotConfigured
	}
	plan, err := s.opts.Releases.Plan(r.PathValue("id"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, plan)
	return nil
}

func (s *Server) handleReleaseRollback(_ http.ResponseWriter, r *http.Request) (string, error) {
	if s.opts.Releases == nil {
		return "", release.ErrNotConfigured
	}
	var body release.RollbackRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		return "", errors.Join(kube.ErrInvalid, err)
	}
	// A closed page must not leave a rollback between its pull request and its merge.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), rollbackTimeout)
	defer cancel()
	return s.opts.Releases.Rollback(ctx, r.PathValue("id"), body, userFrom(r))
}

func (s *Server) handleActivity(w http.ResponseWriter, r *http.Request) error {
	if s.opts.Releases == nil {
		return release.ErrNotConfigured
	}
	writeJSON(w, http.StatusOK, s.opts.Releases.Activity(r.Context()))
	return nil
}
