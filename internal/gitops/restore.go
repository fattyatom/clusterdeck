package gitops

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"sigs.k8s.io/yaml"
)

var ErrInvalid = errors.New("invalid request")

const (
	HookDir     = "clusterdeck"
	RequestFile = "restore-request.yaml"

	requestName    = "clusterdeck-restore-request"
	requestWave    = "-20"
	snapshotRoot   = "/backups"
	dataOnlySuffix = "data"
	restoreSuffix  = "-" + dataOnlySuffix
)

var (
	releaseID    = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*$`)
	snapshotPath = regexp.MustCompile(`^/[A-Za-z0-9._/-]+$`)
)

type RestoreRequest struct {
	Request
	ReleaseID string
	Snapshot  string
	DataOnly  bool
}

func (r RestoreRequest) requestedBy() string {
	if r.Auto {
		return "clusterdeck"
	}
	return r.User
}

func (r RestoreRequest) branch() string {
	if r.DataOnly {
		return BranchFor(r.App, r.FromRevision) + dataOnlySuffix
	}
	return BranchFor(r.App, r.FromRevision) + short(r.ToRevision) + restoreSuffix
}

// DataOnlyBranch tells a pull request that only restores data from a rollback.
func DataOnlyBranch(branch string) bool {
	return strings.HasPrefix(branch, BranchPrefix) && strings.HasSuffix(branch, "-to-"+dataOnlySuffix)
}

// BackTo is the short revision a rollback branch goes back to, or "".
func BackTo(branch string) string {
	i := strings.LastIndex(branch, "-to-")
	if !strings.HasPrefix(branch, BranchPrefix) || i < 0 || DataOnlyBranch(branch) {
		return ""
	}
	return strings.TrimSuffix(branch[i+len("-to-"):], restoreSuffix)
}

func (r RestoreRequest) title() string {
	if r.DataOnly {
		return "Restore data of " + r.App
	}
	return TitleFor(r.App, r.ToRevision) + " and restore its data"
}

func (r RestoreRequest) validate() error {
	if err := Supported(r.Source); err != nil {
		return err
	}
	if r.FromRevision == "" || !r.DataOnly && (r.ToRevision == "" || r.FromRevision == r.ToRevision) {
		return fmt.Errorf("%w: pick an earlier synced revision", ErrNoChange)
	}
	dir := strings.Trim(r.Source.Path, "/")
	app, env := path.Base(path.Dir(dir)), path.Base(dir)
	if !validEnv(env) || app == "." {
		return fmt.Errorf("%w: %s is not an <app>/testing or <app>/production folder", ErrUnsupported, dir)
	}
	if !releaseID.MatchString(r.ReleaseID) {
		return fmt.Errorf("%w: release id %q", ErrInvalid, r.ReleaseID)
	}
	own := path.Join(snapshotRoot, env, app) + "/"
	if !snapshotPath.MatchString(r.Snapshot) || path.Clean(r.Snapshot) != r.Snapshot || !strings.HasPrefix(r.Snapshot, own) {
		return fmt.Errorf("%w: snapshot %q is not a file under %s", ErrInvalid, r.Snapshot, own)
	}
	return nil
}

type configMapMeta struct {
	Name        string            `json:"name"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

type configMap struct {
	APIVersion string            `json:"apiVersion"`
	Kind       string            `json:"kind"`
	Metadata   configMapMeta     `json:"metadata"`
	Data       map[string]string `json:"data"`
}

func (r RestoreRequest) manifest() (string, error) {
	raw, err := yaml.Marshal(configMap{
		APIVersion: "v1",
		Kind:       "ConfigMap",
		Metadata:   configMapMeta{Name: requestName, Annotations: map[string]string{"argocd.argoproj.io/sync-wave": requestWave}},
		Data:       map[string]string{"releaseId": r.ReleaseID, "snapshot": r.Snapshot, "requestedBy": r.requestedBy()},
	})
	return string(raw), err
}

func requestedRelease(manifest string) string {
	var c configMap
	if yaml.Unmarshal([]byte(manifest), &c) != nil || c.Metadata.Name != requestName {
		return ""
	}
	return c.Data["releaseId"]
}

func (g *GitHub) blob(ctx context.Context, repo, sha string) (string, error) {
	var b struct {
		Content string `json:"content"`
	}
	if err := g.do(ctx, http.MethodGet, repo+"/git/blobs/"+sha, nil, &b); err != nil {
		return "", err
	}
	raw, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(b.Content, "\n", ""))
	return string(raw), err
}

func (g *GitHub) writeBlob(ctx context.Context, repo, content string) (treeEntry, error) {
	var b struct {
		SHA string `json:"sha"`
	}
	err := g.do(ctx, http.MethodPost, repo+"/git/blobs", map[string]any{"content": content, "encoding": "utf-8"}, &b)
	return treeEntry{Mode: "100644", Type: "blob", SHA: &b.SHA}, err
}

func (g *GitHub) readKustomization(ctx context.Context, repo string, files map[string]treeEntry) (name, text string, err error) {
	for _, n := range kustomizationNames {
		if e, ok := files[n]; ok && e.SHA != nil {
			text, err = g.blob(ctx, repo, *e.SHA)
			return n, text, err
		}
	}
	return "", "", fmt.Errorf("%w: the application's folder has no kustomization", ErrUnsupported)
}

func listsItem(items []string, item string) bool {
	for _, i := range items {
		if path.Clean(i) == item {
			return true
		}
	}
	return false
}

func stringList(v any) ([]string, bool) {
	if v == nil {
		return nil, true
	}
	list, ok := v.([]any)
	if !ok {
		return nil, false
	}
	var out []string
	for _, i := range list {
		s, ok := i.(string)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

// Edits text, not a parsed document: a promotion guard may compare
// these files line by line, so comments and layout have to survive.
func addListItem(text, key, item string) (string, error) {
	var before map[string]any
	if err := yaml.Unmarshal([]byte(text), &before); err != nil {
		return "", fmt.Errorf("%w: the kustomization is not valid YAML: %v", ErrUnsupported, err)
	}
	items, ok := stringList(before[key])
	if !ok {
		return "", fmt.Errorf("%w: %s in the kustomization is not a list of paths", ErrUnsupported, key)
	}
	if listsItem(items, item) {
		return text, nil
	}

	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	at, indent := -1, "  "
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if at < 0 {
			if strings.HasPrefix(line, key+":") {
				at = i + 1
			}
			continue
		}
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if !strings.HasPrefix(trimmed, "- ") {
			break
		}
		at, indent = i+1, line[:strings.Index(line, "-")]
	}
	entry := indent + "- " + item
	var out []string
	if at < 0 {
		out = append(lines, key+":", entry)
	} else {
		out = append(out, lines[:at]...)
		out = append(out, entry)
		out = append(out, lines[at:]...)
	}
	edited := strings.Join(out, "\n") + "\n"

	var after map[string]any
	err := yaml.Unmarshal([]byte(edited), &after)
	got, _ := stringList(after[key])
	delete(before, key)
	delete(after, key)
	if err != nil || !reflect.DeepEqual(got, append(items, item)) || !reflect.DeepEqual(before, after) {
		return "", fmt.Errorf("%w: cannot add %s to %s in the kustomization without changing the rest of it", ErrUnsupported, item, key)
	}
	return edited, nil
}

func keepHooks(target, head map[string]treeEntry) map[string]treeEntry {
	out := map[string]treeEntry{}
	for p, e := range target {
		if !strings.HasPrefix(p, HookDir+"/") {
			out[p] = e
		}
	}
	for p, e := range head {
		if strings.HasPrefix(p, HookDir+"/") {
			out[p] = e
		}
	}
	return out
}

func (g *GitHub) checkHooks(ctx context.Context, repo string, head map[string]treeEntry) error {
	_, text, err := g.readKustomization(ctx, repo, head)
	if err != nil {
		return err
	}
	var k kustomization
	if err := yaml.Unmarshal([]byte(text), &k); err != nil {
		return fmt.Errorf("%w: the kustomization is not valid YAML: %v", ErrUnsupported, err)
	}
	hasFolder := slices.ContainsFunc(kustomizationNames, func(n string) bool {
		_, ok := head[path.Join(HookDir, n)]
		return ok
	})
	if !hasFolder || !listsItem(k.Components, HookDir) {
		return fmt.Errorf("%w: the application has no %s component, so nothing would restore its data", ErrUnsupported, HookDir)
	}
	return nil
}

func (g *GitHub) checkNotRequested(ctx context.Context, repo string, head map[string]treeEntry, release string) error {
	e, ok := head[RequestFile]
	if !ok {
		return nil
	}
	text, err := g.blob(ctx, repo, *e.SHA)
	if err != nil {
		return err
	}
	if requestedRelease(text) == release {
		return fmt.Errorf("%w: a restore for release %s was already requested, and the hook runs once per release", ErrNoChange, release)
	}
	return nil
}

func (g *GitHub) OpenRestoreRollback(ctx context.Context, req RestoreRequest) (*PullRequest, error) {
	if err := req.validate(); err != nil {
		return nil, err
	}
	owner, name, _ := ParseRepo(req.Source.RepoURL)
	repo := "/repos/" + owner + "/" + name
	dir := strings.Trim(req.Source.Path, "/")

	open, err := g.findOpen(ctx, repo, BranchFor(req.App, req.FromRevision))
	if err != nil {
		return nil, err
	}
	if open != nil {
		if open.Branch == req.branch() && strings.Contains(open.body, "`"+req.Snapshot+"`") && strings.Contains(open.body, "`"+req.ReleaseID+"`") {
			return open, nil
		}
		return nil, fmt.Errorf("%w: %s rolls %s back differently; merge or close it first", ErrExists, open.URL, req.App)
	}

	base, err := g.resolveBase(ctx, repo, req.Source)
	if err != nil {
		return nil, err
	}
	headDir, err := g.subtree(ctx, repo, base.tree, dir)
	if err != nil {
		return nil, err
	}
	target := headDir
	if !req.DataOnly {
		if target, err = g.targetDir(ctx, repo, req.Request, dir, base, headDir); err != nil {
			return nil, err
		}
	}
	head, err := g.blobs(ctx, repo, headDir)
	if err != nil {
		return nil, err
	}
	if err := g.checkHooks(ctx, repo, head); err != nil {
		return nil, err
	}
	if err := g.checkNotRequested(ctx, repo, head, req.ReleaseID); err != nil {
		return nil, err
	}
	targetFiles := head
	if !req.DataOnly {
		if targetFiles, err = g.blobs(ctx, repo, target); err != nil {
			return nil, err
		}
	}
	want := keepHooks(targetFiles, head)
	kname, text, err := g.readKustomization(ctx, repo, want)
	if err != nil {
		return nil, err
	}
	edited, err := addListItem(text, "components", HookDir)
	if err != nil {
		return nil, err
	}
	if edited, err = addListItem(edited, "resources", RequestFile); err != nil {
		return nil, err
	}
	if err := g.mayWrite(req.App); err != nil {
		return nil, err
	}
	if edited != text {
		if want[kname], err = g.writeBlob(ctx, repo, edited); err != nil {
			return nil, err
		}
	}
	manifest, err := req.manifest()
	if err != nil {
		return nil, err
	}
	if want[RequestFile], err = g.writeBlob(ctx, repo, manifest); err != nil {
		return nil, err
	}
	entries := diffEntries(dir, want, head)

	summary := fmt.Sprintf("Restores %s to its state at %s", dir, req.ToRevision)
	if req.DataOnly {
		summary = fmt.Sprintf("Leaves the configuration of %s as it is", dir)
	}
	return g.publish(ctx, repo, base, entries, change{
		branch:  req.branch(),
		title:   req.title(),
		message: fmt.Sprintf("%s\n\n%s and asks the restore hook for release\n%s to restore %s. %s.\n\n%s\n", req.title(), summary, req.ReleaseID, req.Snapshot, req.trigger(), TrailerFor(req.App)),
		body: func(review *string) string {
			return g.describeRestore(ctx, repo, req, dir, kname, base.branch, entries, review)
		},
	})
}

func (g *GitHub) describeRestore(ctx context.Context, repo string, req RestoreRequest, dir, kname, base string, entries []treeEntry, review *string) string {
	var b strings.Builder
	b.WriteString("### Data\n\n")
	fmt.Fprintf(&b, "**Merging this replaces the application's data** with the snapshot `%s`, taken before release `%s`. Everything written after that snapshot is lost.\n\n", req.Snapshot, req.ReleaseID)
	fmt.Fprintf(&b, "`%s` asks the restore hook to do it during the next Argo CD sync, before the application's own manifests are applied. The backup hook first saves the current data as `pre-release/restore-%s.*` in the same backup folder.\n\n", path.Join(dir, RequestFile), req.ReleaseID)
	if req.DataOnly {
		fmt.Fprintf(&b, "The configuration stays as it is. %s.\n\n---\n_Opened by clusterdeck._\n", req.trigger())
		return b.String()
	}
	b.WriteString("### Configuration\n\n")
	b.WriteString(g.describe(ctx, repo, req.Request, g.kustomized(), dir, base, entries, map[string]string{
		path.Join(dir, kname):       "restored, keeping the backup and restore hooks",
		path.Join(dir, RequestFile): "added to request the restore",
	}, review))
	return b.String()
}
