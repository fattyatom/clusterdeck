package gitops

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

const shopDir = "apps/shop/testing"

const (
	headKustomization = `apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
namespace: shop-testing
resources:
  - ../base
  - config.yaml
  - extra.yaml
components:
  - clusterdeck
  - ../../tls
images:
  - name: shop
    newTag: "2.0.0"
`
	oldKustomization = `apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
namespace: shop-testing
resources:
  - ../base
  # the config the shop reads
  - config.yaml
images:
  # pinned by the promoter
  - name: shop
    newTag: "1.0.0"
`
)

func hookedHead() map[string]string {
	return map[string]string{
		"kustomization.yaml":             headKustomization,
		"config.yaml":                    "v: 2\n",
		"extra.yaml":                     "added: later\n",
		"clusterdeck/kustomization.yaml": "kind: Component\n",
		"clusterdeck/writers.yaml":       "writers: head\n",
	}
}

func unhookedTarget() map[string]string {
	return map[string]string{"kustomization.yaml": oldKustomization, "config.yaml": "v: 1\n"}
}

func restoreFake(target, head map[string]string) *fakeGitHub {
	f := newFake()
	dirNode := func(name, sha string) []treeEntry {
		return []treeEntry{{Path: name, Type: "tree", Mode: "040000", SHA: sp(sha)}}
	}
	for side, files := range map[string]map[string]string{"Old": target, "Head": head} {
		f.trees["root"+side] = dirNode("apps", "apps"+side)
		f.trees["apps"+side] = dirNode("shop", "shop"+side)
		f.trees["shop"+side] = dirNode("testing", "testing"+side)
		var list []treeEntry
		for p, body := range files {
			sha := "sha:" + strings.ReplaceAll(p, "/", "_") + ":" + side
			if target[p] == head[p] {
				sha = "sha:" + strings.ReplaceAll(p, "/", "_") + ":same"
			}
			f.blobs[sha] = body
			list = append(list, treeEntry{Path: p, Type: "blob", Mode: "100644", SHA: sp(sha)})
		}
		f.recursive["testing"+side] = list
	}
	return f
}

func restoreRequest() RestoreRequest {
	r := request()
	r.App, r.Source.Path = "shop-testing", shopDir
	return RestoreRequest{Request: r, ReleaseID: "testing-shop-head222", Snapshot: "/backups/testing/shop/pre-release/release-abc-20261221T2100Z.tar.gz"}
}

func resultingFolder(t *testing.T, f *fakeGitHub, head map[string]string) map[string]string {
	t.Helper()
	if len(f.posted["/git/trees"]) != 1 {
		t.Fatalf("trees written = %d, want 1", len(f.posted["/git/trees"]))
	}
	out := map[string]string{}
	for p, body := range head {
		out[p] = body
	}
	for _, e := range f.posted["/git/trees"][0]["tree"].([]any) {
		m := e.(map[string]any)
		p, inside := strings.CutPrefix(m["path"].(string), shopDir+"/")
		if !inside {
			t.Fatalf("a rollback wrote outside the application's folder: %v", m)
		}
		if m["sha"] == nil {
			delete(out, p)
			continue
		}
		body, ok := f.blobs[m["sha"].(string)]
		if !ok {
			t.Fatalf("%s points at a blob that does not exist: %v", p, m["sha"])
		}
		out[p] = body
	}
	return out
}

func lists(t *testing.T, text string) kustomization {
	t.Helper()
	var k kustomization
	if err := yaml.Unmarshal([]byte(text), &k); err != nil {
		t.Fatalf("kustomization does not parse: %v\n%s", err, text)
	}
	return k
}

func requestDocs(t *testing.T, text string) map[string]configMap {
	t.Helper()
	out := map[string]configMap{}
	for _, doc := range strings.Split(text, "\n---\n") {
		var c configMap
		if err := yaml.Unmarshal([]byte(doc), &c); err != nil {
			t.Fatalf("%v\n%s", err, doc)
		}
		if c.APIVersion != "v1" || c.Kind != "ConfigMap" {
			t.Fatalf("not a ConfigMap: %+v", c)
		}
		out[c.Metadata.Name] = c
	}
	return out
}

func openRestore(t *testing.T, f *fakeGitHub, req RestoreRequest) *PullRequest {
	t.Helper()
	pr, err := client(t, f).OpenRestoreRollback(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	return pr
}

func TestRestoreRollbackKeepsHooksWhenTargetPredatesThem(t *testing.T) {
	f := restoreFake(unhookedTarget(), hookedHead())
	pr := openRestore(t, f, restoreRequest())
	if pr.Number != 7 || pr.Branch != "clusterdeck/rollback-shop-testing-head222-to-old1111-data" || pr.Existing {
		t.Fatalf("pr = %+v", pr)
	}
	got := resultingFolder(t, f, hookedHead())
	if got["clusterdeck/kustomization.yaml"] != "kind: Component\n" || got["clusterdeck/writers.yaml"] != "writers: head\n" {
		t.Errorf("the hook folder must stay as it is on main: %v", got)
	}
	if got["config.yaml"] != "v: 1\n" {
		t.Errorf("config.yaml = %q, want the target's", got["config.yaml"])
	}
	if _, ok := got["extra.yaml"]; ok {
		t.Error("extra.yaml was added after the target and must be deleted")
	}
	k := lists(t, got["kustomization.yaml"])
	if want := []string{"../base", "config.yaml", "restore-request.yaml"}; !reflect.DeepEqual(k.Resources, want) {
		t.Errorf("resources = %v, want %v", k.Resources, want)
	}
	if want := []string{"clusterdeck"}; !reflect.DeepEqual(k.Components, want) {
		t.Errorf("components = %v, want %v: only the hook survives from main", k.Components, want)
	}
	for _, s := range []string{`newTag: "1.0.0"`, "# the config the shop reads", "# pinned by the promoter"} {
		if !strings.Contains(got["kustomization.yaml"], s) {
			t.Errorf("kustomization lost %q from the target:\n%s", s, got["kustomization.yaml"])
		}
	}
	if len(got) != 5 {
		t.Errorf("files = %v", got)
	}
}

func TestRestoreRequestReachesTheHooksAndMakesArgoSync(t *testing.T) {
	f := restoreFake(unhookedTarget(), hookedHead())
	openRestore(t, f, restoreRequest())
	docs := requestDocs(t, resultingFolder(t, f, hookedHead())[RequestFile])
	want := map[string]string{
		"releaseId":   "testing-shop-head222",
		"snapshot":    "/backups/testing/shop/pre-release/release-abc-20261221T2100Z.tar.gz",
		"requestedBy": "me@example.com",
	}
	if got := docs[requestName]; len(docs) != 1 || !reflect.DeepEqual(got.Data, want) {
		t.Fatalf("docs = %+v", docs)
	}
	wantAnn := map[string]string{"argocd.argoproj.io/sync-wave": "-20"}
	if got := docs[requestName].Metadata.Annotations; !reflect.DeepEqual(got, wantAnn) {
		t.Errorf("annotations = %v, want %v: early enough for the hooks, and no hook itself, or Argo CD sees nothing to sync", got, wantAnn)
	}
}

func TestRestoreRequestQuotesValuesAndNamesAutomaticRequests(t *testing.T) {
	req := restoreRequest()
	req.ReleaseID, req.User = "1234567", "a: b\n---\nkind: Secret"
	f := restoreFake(unhookedTarget(), hookedHead())
	openRestore(t, f, req)
	docs := requestDocs(t, resultingFolder(t, f, hookedHead())[RequestFile])
	if d := docs[requestName].Data; len(docs) != 1 || d["releaseId"] != "1234567" || d["requestedBy"] != "a: b\n---\nkind: Secret" {
		t.Fatalf("docs = %+v", docs)
	}

	req = restoreRequest()
	req.User, req.Auto, req.Reason = "", true, "Kuma down 3 steps"
	f = restoreFake(unhookedTarget(), hookedHead())
	openRestore(t, f, req)
	docs = requestDocs(t, resultingFolder(t, f, hookedHead())[RequestFile])
	if got := docs[requestName].Data["requestedBy"]; got != "clusterdeck" {
		t.Errorf("requestedBy = %q, want clusterdeck", got)
	}
}

func TestRestoreRollbackReplacesAnEarlierRequest(t *testing.T) {
	earlier := "apiVersion: v1\ndata:\n  releaseId: testing-shop-earlier\nkind: ConfigMap\nmetadata:\n  name: clusterdeck-restore-request\n"
	listed := strings.Replace(headKustomization, "  - extra.yaml\n", "  - extra.yaml\n  - restore-request.yaml\n", 1)
	head, target := hookedHead(), hookedHead()
	head["kustomization.yaml"], head[RequestFile] = listed, earlier
	target["kustomization.yaml"], target[RequestFile] = strings.Replace(listed, "2.0.0", "1.9.0", 1), earlier
	target["clusterdeck/writers.yaml"] = "writers: target\n"
	target["clusterdeck/gone.yaml"] = "removed: since\n"

	f := restoreFake(target, head)
	openRestore(t, f, restoreRequest())
	got := resultingFolder(t, f, head)
	k := lists(t, got["kustomization.yaml"])
	if strings.Count(strings.Join(k.Resources, " "), RequestFile) != 1 || strings.Count(strings.Join(k.Components, " "), "clusterdeck") != 1 {
		t.Errorf("the request and the hook are each listed once: %v %v", k.Resources, k.Components)
	}
	if d := requestDocs(t, got[RequestFile])[requestName].Data; d["releaseId"] != "testing-shop-head222" {
		t.Errorf("request = %v", d)
	}
	if got["clusterdeck/writers.yaml"] != "writers: head\n" || got["clusterdeck/gone.yaml"] != "" {
		t.Errorf("the hook folder must be main's, not the target's: %v", got)
	}
}

func TestDataOnlyRestoreAddsOnlyTheRequest(t *testing.T) {
	req := restoreRequest()
	req.DataOnly, req.ToRevision = true, ""
	f := restoreFake(unhookedTarget(), hookedHead())
	pr := openRestore(t, f, req)
	if pr.Branch != "clusterdeck/rollback-shop-testing-head222-to-data" {
		t.Fatalf("pr = %+v", pr)
	}
	got, want := resultingFolder(t, f, hookedHead()), hookedHead()
	if got[RequestFile] == "" {
		t.Fatal("no restore request")
	}
	delete(got, RequestFile)
	want["kustomization.yaml"] = strings.Replace(headKustomization, "  - extra.yaml\n", "  - extra.yaml\n  - restore-request.yaml\n", 1)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("folder = %v\nwant %v", got, want)
	}
	pull := f.posted["/pulls"][0]
	if pull["title"] != "Restore data of shop-testing" {
		t.Errorf("title = %v", pull["title"])
	}
	if body := pull["body"].(string); !strings.Contains(body, "configuration stays as it is") || strings.Contains(body, "Files restored") {
		t.Errorf("body:\n%s", body)
	}
}

func TestRestoreRollbackSaysWhatIsLost(t *testing.T) {
	f := restoreFake(unhookedTarget(), hookedHead())
	openRestore(t, f, restoreRequest())
	pull, msg := f.posted["/pulls"][0], f.posted["/git/commits"][0]["message"].(string)
	if pull["title"] != "Roll back shop-testing to old1111 and restore its data" {
		t.Errorf("title = %v", pull["title"])
	}
	body := pull["body"].(string)
	for _, s := range []string{
		"Merging this replaces the application's data",
		"`/backups/testing/shop/pre-release/release-abc-20261221T2100Z.tar.gz`",
		"written after that snapshot is lost",
		"`pre-release/restore-testing-shop-head222.*`",
		"`apps/shop/testing/restore-request.yaml` asks the restore hook",
		"`apps/shop/testing/kustomization.yaml` restored, keeping the backup and restore hooks",
		"`apps/shop/testing/extra.yaml` deleted",
	} {
		if !strings.Contains(body, s) {
			t.Errorf("body lacks %q:\n%s", s, body)
		}
	}
	if !strings.HasPrefix(msg, "Roll back shop-testing to old1111 and restore its data\n") || !hasTrailer(msg, "shop-testing") || !strings.Contains(msg, "testing-shop-head222") {
		t.Errorf("message = %q", msg)
	}
}

func TestRestoreRollbackRefusals(t *testing.T) {
	requested := hookedHead()
	requested[RequestFile] = "apiVersion: v1\ndata:\n  releaseId: testing-shop-head222\nkind: ConfigMap\nmetadata:\n  name: clusterdeck-restore-request\n"
	noEntry := hookedHead()
	noEntry["kustomization.yaml"] = strings.Replace(headKustomization, "  - clusterdeck\n", "", 1)
	noFolder := hookedHead()
	delete(noFolder, "clusterdeck/kustomization.yaml")
	noKustomization := hookedHead()
	delete(noKustomization, "kustomization.yaml")
	flow := unhookedTarget()
	flow["kustomization.yaml"] = "resources: [config.yaml]\n"
	bare := map[string]string{"config.yaml": "v: 1\n"}

	for _, tc := range []struct {
		name         string
		target, head map[string]string
		edit         func(*RestoreRequest)
		want         error
	}{
		{name: "main has no hook entry", head: noEntry, want: ErrUnsupported},
		{name: "main has no hook folder", head: noFolder, want: ErrUnsupported},
		{name: "main has no kustomization", head: noKustomization, want: ErrUnsupported},
		{name: "target has no kustomization", target: bare, want: ErrUnsupported},
		{name: "kustomization cannot be edited safely", target: flow, want: ErrUnsupported},
		{name: "release already restored", head: requested, want: ErrNoChange},
		{name: "release already restored, data only", head: requested, edit: func(r *RestoreRequest) { r.DataOnly = true }, want: ErrNoChange},
		{name: "same revision", edit: func(r *RestoreRequest) { r.ToRevision = r.FromRevision }, want: ErrNoChange},
		{name: "no current revision", edit: func(r *RestoreRequest) { r.DataOnly, r.FromRevision = true, "" }, want: ErrNoChange},
		{name: "not a github repository", edit: func(r *RestoreRequest) { r.Source.RepoURL = "https://gitlab.com/o/r" }, want: ErrUnsupported},
		{name: "folder names no environment", edit: func(r *RestoreRequest) { r.Source.Path = "apps/shop" }, want: ErrUnsupported},
		{name: "no release", edit: func(r *RestoreRequest) { r.ReleaseID = "" }, want: ErrInvalid},
		{name: "release id is a path", edit: func(r *RestoreRequest) { r.ReleaseID = "../x" }, want: ErrInvalid},
		{name: "no snapshot", edit: func(r *RestoreRequest) { r.Snapshot = "" }, want: ErrInvalid},
		{name: "another environment's snapshot", edit: func(r *RestoreRequest) { r.Snapshot = "/backups/production/shop/a.dump" }, want: ErrInvalid},
		{name: "another application's snapshot", edit: func(r *RestoreRequest) { r.Snapshot = "/backups/testing/shopfront/a.dump" }, want: ErrInvalid},
		{name: "snapshot escapes the folder", edit: func(r *RestoreRequest) { r.Snapshot = "/backups/testing/shop/../../production/shop/a" }, want: ErrInvalid},
		{name: "snapshot is the folder", edit: func(r *RestoreRequest) { r.Snapshot = "/backups/testing/shop/" }, want: ErrInvalid},
		{name: "snapshot holds shell characters", edit: func(r *RestoreRequest) { r.Snapshot = "/backups/testing/shop/$(id)" }, want: ErrInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.target == nil {
				tc.target = unhookedTarget()
			}
			if tc.head == nil {
				tc.head = hookedHead()
			}
			req := restoreRequest()
			if tc.edit != nil {
				tc.edit(&req)
			}
			f := restoreFake(tc.target, tc.head)
			if _, err := client(t, f).OpenRestoreRollback(context.Background(), req); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if len(f.posted["/git/refs"])+len(f.posted["/pulls"]) != 0 {
				t.Fatalf("a refused restore must not open anything: %v", f.posted)
			}
		})
	}
}

func TestRestoreRollbackRefusesUnchangedOrMissingTarget(t *testing.T) {
	f := restoreFake(unhookedTarget(), hookedHead())
	f.trees["shopOld"] = f.trees["shopHead"]
	if _, err := client(t, f).OpenRestoreRollback(context.Background(), restoreRequest()); !errors.Is(err, ErrNoChange) {
		t.Fatalf("identical folder: %v", err)
	}
	f = restoreFake(unhookedTarget(), hookedHead())
	f.trees["shopOld"] = nil
	if _, err := client(t, f).OpenRestoreRollback(context.Background(), restoreRequest()); !errors.Is(err, ErrNoChange) {
		t.Fatalf("folder missing at target: %v", err)
	}
}

func TestOpenPullIsReusedOnlyForTheSameRestore(t *testing.T) {
	const branch = "clusterdeck/rollback-shop-testing-head222-to-old1111"
	snapshot := restoreRequest().Snapshot
	for _, tc := range []struct {
		name, branch, body string
		reused             bool
	}{
		{"same restore", branch + "-data", "`testing-shop-head222` `" + snapshot + "`", true},
		{"another snapshot", branch + "-data", "`testing-shop-head222` `" + snapshot + ".older`", false},
		{"another release", branch + "-data", "`testing-shop-other` `" + snapshot + "`", false},
		{"data-only restore of the same snapshot", "clusterdeck/rollback-shop-testing-head222-to-data", "`testing-shop-head222` `" + snapshot + "`", false},
		{"config-only rollback", branch, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := restoreFake(unhookedTarget(), hookedHead())
			f.open = []map[string]any{{"number": 3, "html_url": "u3", "body": tc.body, "head": map[string]any{"ref": tc.branch}}}
			pr, err := client(t, f).OpenRestoreRollback(context.Background(), restoreRequest())
			if tc.reused {
				if err != nil || !pr.Existing || pr.Number != 3 {
					t.Fatalf("pr = %+v err = %v", pr, err)
				}
			} else if !errors.Is(err, ErrExists) || !strings.Contains(err.Error(), "u3") {
				t.Fatalf("err = %v, want ErrExists naming the open pull request", err)
			}
			if len(f.posted) != 0 {
				t.Fatalf("nothing may be written: %v", f.posted)
			}
		})
	}
}

func TestConfigRollbackNeverReturnsAPullThatRestoresData(t *testing.T) {
	open := func(branches ...string) *fakeGitHub {
		f := newFake()
		for i, b := range branches {
			f.open = append(f.open, map[string]any{"number": i + 1, "html_url": "restore-pull", "head": map[string]any{"ref": b}})
		}
		return f
	}
	f := open("clusterdeck/rollback-shop-head222-to-old1111-data")
	if pr, err := client(t, f).OpenRollback(context.Background(), request()); !errors.Is(err, ErrExists) || !strings.Contains(err.Error(), "restore-pull") {
		t.Fatalf("config and data: pr = %+v err = %v, want ErrExists naming the pull request", pr, err)
	}
	if len(f.posted) != 0 {
		t.Fatalf("nothing may be written: %v", f.posted)
	}
	f = open("clusterdeck/rollback-shop-head222-to-data")
	if pr, err := client(t, f).OpenRollback(context.Background(), request()); err != nil || pr.Existing || pr.Number != 7 {
		t.Fatalf("a data-only restore reverts no configuration, so it must not block the rollback: pr = %+v err = %v", pr, err)
	}
	f = open("clusterdeck/rollback-shop-head222-to-data", "clusterdeck/rollback-shop-head222-to-old1111")
	if pr, err := client(t, f).OpenRollback(context.Background(), request()); err != nil || !pr.Existing || pr.Number != 2 {
		t.Fatalf("the open config rollback behind it is still found: pr = %+v err = %v", pr, err)
	}
}

func TestHookFolderMayUseAnyKustomizationName(t *testing.T) {
	head := hookedHead()
	head["clusterdeck/kustomization.yml"] = head["clusterdeck/kustomization.yaml"]
	delete(head, "clusterdeck/kustomization.yaml")
	openRestore(t, restoreFake(unhookedTarget(), head), restoreRequest())
}

func TestLandedRestoreCountsAsARollback(t *testing.T) {
	for _, dataOnly := range []bool{false, true} {
		f := restoreFake(unhookedTarget(), hookedHead())
		req := restoreRequest()
		req.DataOnly = dataOnly
		openRestore(t, f, req)
		f.compare = map[string]any{"commits": []any{ghCommit("x", f.posted["/git/commits"][0]["message"].(string), "2026-01-02T00:00:00Z")}}
		landed, err := client(t, f).RolledBackSince(context.Background(), req.Source, req.App, "old1111aaaa")
		if err != nil || !landed {
			t.Errorf("dataOnly=%v: landed = %v err = %v", dataOnly, landed, err)
		}
	}
}

func TestAddListItem(t *testing.T) {
	for _, tc := range []struct {
		name, in, want string
		err            error
	}{
		{"after the last item, before the next key", "resources:\n  - a\n  - b\n\nimages:\n  - name: x\n", "resources:\n  - a\n  - b\n  - new\n\nimages:\n  - name: x\n", nil},
		{"unindented list", "resources:\n- a\nimages: []\n", "resources:\n- a\n- new\nimages: []\n", nil},
		{"comment after the last item stays below", "resources:\n  - a\n  # note\nkind: K\n", "resources:\n  - a\n  - new\n  # note\nkind: K\n", nil},
		{"commented key", "resources: # all\n  - a\n", "resources: # all\n  - a\n  - new\n", nil},
		{"no trailing newline", "resources:\n  - a", "resources:\n  - a\n  - new\n", nil},
		{"missing key", "kind: K\n", "kind: K\nresources:\n  - new\n", nil},
		{"empty key", "resources:\nkind: K\n", "resources:\n  - new\nkind: K\n", nil},
		{"already listed", "resources:\n  - ./new\n", "resources:\n  - ./new\n", nil},
		{"only the top-level key counts", "x:\n  resources:\n    - a\n", "x:\n  resources:\n    - a\nresources:\n  - new\n", nil},
		{"flow list", "resources: [a]\n", "", ErrUnsupported},
		{"quoted key", "\"resources\":\n  - a\n", "", ErrUnsupported},
		{"not yaml", "a: [\n", "", ErrUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := addListItem(tc.in, "resources", "new")
			if !errors.Is(err, tc.err) || got != tc.want {
				t.Fatalf("got %q, %v\nwant %q, %v", got, err, tc.want, tc.err)
			}
		})
	}
}

func TestRestoreRollbackReportsGitHubFailures(t *testing.T) {
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/pulls"},
		{http.MethodGet, "/git/ref/heads/main"},
		{http.MethodGet, "/git/commits/old1111aaaa"},
		{http.MethodGet, "/git/trees/testingHead"},
		{http.MethodGet, "/git/trees/testingOld"},
		{http.MethodGet, "/git/blobs/sha:kustomization.yaml:Head"},
		{http.MethodGet, "/git/blobs/sha:kustomization.yaml:Old"},
		{http.MethodPost, "/git/blobs"},
		{http.MethodPost, "/pulls"},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			f := restoreFake(unhookedTarget(), hookedHead())
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == tc.method && r.URL.Path == "/repos/o/r"+tc.path {
					http.Error(w, "boom", http.StatusBadGateway)
					return
				}
				f.ServeHTTP(w, r)
			}))
			defer srv.Close()
			pr, err := (&GitHub{API: srv.URL, Token: "t"}).OpenRestoreRollback(context.Background(), restoreRequest())
			if pr != nil || !isStatus(err, http.StatusBadGateway) {
				t.Fatalf("pr = %+v err = %v", pr, err)
			}
		})
	}
}

func decode(t *testing.T, r io.Reader) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.NewDecoder(r).Decode(&out); err != nil {
		t.Error(err)
	}
	return out
}
