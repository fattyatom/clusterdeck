package gitops

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const (
	oldCommit  = "old1111aaaa"
	headCommit = "head2222bbbb"
	deployFile = ".doco-cd.testing.yml"
	twoStacks  = "# what runs\nname: testing-shop\nworking_dir: apps/shop\n---\nname: testing-blog\nworking_dir: apps/blog\n"
)

// stackHub is fakeGitHub, where a file can differ between commits (files, by
// "<commit>:<path>"), and with a history of apps/shop.
type stackHub struct {
	*fakeGitHub
	files   map[string]string
	history []any
	refs    []string
	// fail answers the requests that contain it with 502.
	fail string
}

func newStackHub() *stackHub {
	h := &stackHub{fakeGitHub: newFake(), files: map[string]string{}}
	h.history = []any{ghCommit(headCommit, "shop: 2.1.0\n\nbody", "2026-01-02T00:00:00Z"), ghCommit(oldCommit, "shop: 2.0.0", "2026-01-01T00:00:00Z")}
	for _, ref := range []string{oldCommit, headCommit} {
		h.files[ref+":"+deployFile] = twoStacks
		h.files[ref+":apps/shop/compose.yaml"] = "services:\n  web: {image: 'example/shop:" + ref[:3] + "'}\n  cache: {image: 'redis:8'}\n"
	}
	h.compare["files"] = files("apps/shop/compose.yaml", "apps/blog/compose.yaml")
	h.byPath["apps/shop"] = h.history
	return h
}

func (h *stackHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimPrefix(r.URL.Path, "/repos/o/r")
	q := r.URL.Query()
	if h.fail != "" && strings.Contains(r.URL.String(), h.fail) {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	switch {
	case p == "/commits" && q.Get("since") == "":
		if q.Get("path") != "apps/shop" {
			json.NewEncoder(w).Encode([]any{})
			return
		}
		list := h.history
		if q.Get("sha") == oldCommit {
			list = list[1:]
		}
		if q.Get("per_page") == "1" {
			list = list[:min(1, len(list))]
		}
		json.NewEncoder(w).Encode(list)
	case strings.HasPrefix(p, "/contents/"):
		ref := q.Get("ref")
		if ref == "main" {
			ref = headCommit
		}
		name := strings.TrimPrefix(p, "/contents/")
		if body, ok := h.files[ref+":"+name]; ok {
			json.NewEncoder(w).Encode(kfile(body))
			return
		}
		var list []string
		for f := range h.files {
			if rest, ok := strings.CutPrefix(f, ref+":"+name+"/"); ok && !strings.Contains(rest, "/") {
				list = append(list, rest)
			}
		}
		if len(list) == 0 {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		json.NewEncoder(w).Encode(dirListing(list...))
	default:
		h.fakeGitHub.ServeHTTP(w, r)
	}
}

func (h *stackHub) start(t *testing.T) (*GitHub, *[]map[string]any) {
	t.Helper()
	var merged []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			merged = append(merged, body)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return &GitHub{API: srv.URL, Token: "t", MergeWait: 1}, &merged
}

func shopStacks() Stacks {
	return Stacks{RepoURL: "https://github.com/o/r", Branch: "main", Config: deployFile}
}

func stackRequest() StackRequest {
	return StackRequest{Stacks: shopStacks(), Name: "testing-shop", From: headCommit, To: oldCommit, User: "me@example.com"}
}

func TestAStackGoesBackAndIsMerged(t *testing.T) {
	h := newStackHub()
	g, merged := h.start(t)
	pr, err := g.RollBackStack(context.Background(), stackRequest())
	if err != nil || pr.Unmerged != "" || len(*merged) != 1 || (*merged)[0]["sha"] != "newcommit" {
		t.Fatalf("%+v, %v, merged %v", pr, err, *merged)
	}
	if want := "clusterdeck/rollback-docker-testing-shop-head222-to-old1111"; pr.Branch != want {
		t.Errorf("branch = %s, want %s", pr.Branch, want)
	}
	for _, e := range h.posted["/git/trees"][0]["tree"].([]any) {
		if p := e.(map[string]any)["path"].(string); !strings.HasPrefix(p, "apps/shop/") {
			t.Errorf("wrote %s, outside the stack's folder", p)
		}
	}
	body := h.posted["/pulls"][0]["body"].(string)
	for _, want := range []string{"doco-cd deploys **testing-shop**", "`apps/shop`", "data in its volumes stays", "Requested by me@example.com"} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "Argo CD") || strings.Contains(body, "its kustomization") || strings.Contains(body, "apps/blog") {
		t.Errorf("body talks about something else:\n%s", body)
	}
}

func TestAStackRollbackThatNeedsALookIsNotMerged(t *testing.T) {
	shared := func(h *stackHub, service string) {
		for _, ref := range []string{oldCommit, headCommit} {
			h.files[ref+":apps/shop/compose.yaml"] = "services:\n  web: " + service + "\n"
			h.files[ref+":base/shared.yaml"] = "services:\n  web: {image: x, env_file: deep.env}\n"
		}
	}
	for name, tc := range map[string]struct {
		change func(*stackHub)
		says   string
	}{
		"its entry in the deployment file changed": {func(h *stackHub) {
			h.files[headCommit+":"+deployFile] = strings.Replace(twoStacks, "apps/shop\n", "apps/shop\nenvironment: {MODE: new}\n", 1)
		}, "its entry in " + deployFile},
		"a file it extends changed": {func(h *stackHub) {
			shared(h, "{extends: {file: ../../base/shared.yaml, service: web}}")
			h.compare["files"] = files("base/shared.yaml")
		}, "outside its folder"},
		"a file used by a file it extends changed": {func(h *stackHub) {
			shared(h, "{extends: {file: ../../base/shared.yaml, service: web}}")
			h.compare["files"] = files("base/deep.env")
		}, "outside its folder"},
		"a file it extended only then changed": {func(h *stackHub) {
			h.files[oldCommit+":apps/shop/compose.yaml"] = "services: {web: {extends: {file: ../../base/shared.yaml}}}\n"
			h.files[oldCommit+":base/shared.yaml"] = "{}"
			h.compare["files"] = files("base/shared.yaml")
		}, "outside its folder"},
		"a path depends on a variable":        {func(h *stackHub) { shared(h, "{env_file: '../${APP}.env'}") }, "could not be followed"},
		"it builds from the whole repository": {func(h *stackHub) { shared(h, "{build: {context: ../.., dockerfile: apps/shop/Dockerfile}}") }, "could not be followed"},
		"a file it used then has moved": {func(h *stackHub) {
			h.files[oldCommit+":apps/shop/compose.yaml"] = "services: {web: {env_file: ../../shared/a.env}}\n"
			h.compare["files"] = []any{map[string]any{"filename": "apps/shop/a.env", "previous_filename": "shared/a.env"}}
		}, "outside its folder"},
		"no Compose file then": {func(h *stackHub) {
			delete(h.files, oldCommit+":apps/shop/compose.yaml")
			h.files[oldCommit+":apps/shop/notes.txt"] = "x"
		}, "could not be followed"},
	} {
		h := newStackHub()
		tc.change(h)
		g, merged := h.start(t)
		pr, err := g.RollBackStack(context.Background(), stackRequest())
		if err != nil || len(*merged) != 0 || !strings.Contains(pr.Unmerged, tc.says) {
			t.Errorf("%s: %+v, %v, %d merges, want it left open about %q", name, pr, err, len(*merged), tc.says)
		}
	}
	h := newStackHub()
	h.files[headCommit+":"+deployFile] = strings.Replace(twoStacks, "apps/blog\n", "apps/blog\npause: true\n", 1)
	g, merged := h.start(t)
	if pr, err := g.RollBackStack(context.Background(), stackRequest()); err != nil || len(*merged) != 1 {
		t.Errorf("another stack's entry changed: %+v, %v, want it merged", pr, err)
	}
}

func TestStackRollbacksThatAreRefused(t *testing.T) {
	entry := func(ref, extra string) func(*stackHub, *StackRequest) {
		return func(h *stackHub, _ *StackRequest) {
			h.files[ref+":"+deployFile] = "name: testing-shop\n" + extra + "\n"
		}
	}
	for name, tc := range map[string]struct {
		change func(*stackHub, *StackRequest)
		want   error
	}{
		"a stack the file does not have":  {func(_ *stackHub, r *StackRequest) { r.Name = "production-shop" }, ErrInvalid},
		"git changed since it was chosen": {func(_ *stackHub, r *StackRequest) { r.From = "older000" }, ErrInvalid},
		"not one of its last versions":    {func(h *stackHub, _ *StackRequest) { h.history = h.history[:1] }, ErrInvalid},
		"a commit of another branch":      {func(h *stackHub, _ *StackRequest) { h.relation = "diverged" }, ErrInvalid},
		"it is the newest version":        {func(_ *stackHub, r *StackRequest) { r.To = headCommit }, ErrNoChange},
		"it was not deployed then": {func(h *stackHub, _ *StackRequest) {
			h.files[oldCommit+":"+deployFile] = "name: testing-blog\nworking_dir: apps/blog\n"
		}, ErrInvalid},
		"there was no deployment file":     {func(h *stackHub, _ *StackRequest) { delete(h.files, oldCommit+":"+deployFile) }, ErrInvalid},
		"it was in another folder":         {entry(oldCommit, "working_dir: apps/old"), ErrUnsupported},
		"it comes from another repository": {entry(headCommit, "working_dir: apps/shop\nrepository_url: https://github.com/o/other"), ErrUnsupported},
		"it follows another branch":        {entry(headCommit, "working_dir: apps/shop\nreference: next"), ErrUnsupported},
		"it has no folder":                 {entry(headCommit, "compose_files: [a.yaml]"), ErrUnsupported},
		"its folder is outside":            {entry(headCommit, "working_dir: ../shop"), ErrUnsupported},
		"another stack is in its folder":   {entry(headCommit, "working_dir: apps/shop\n---\nname: testing-blog\nworking_dir: apps/shop/blog"), ErrUnsupported},
		"it is in another stack's folder":  {entry(headCommit, "working_dir: apps/shop\n---\nname: testing-blog\nworking_dir: apps"), ErrUnsupported},
		"it is there twice":                {entry(headCommit, "working_dir: apps/shop\n---\nname: testing-shop\nworking_dir: apps/blog"), ErrUnsupported},
		"the file is not YAML":             {entry(headCommit, "\t{"), ErrUnsupported},
		"not on GitHub":                    {func(_ *stackHub, r *StackRequest) { r.RepoURL = "https://git.example.com/o/r" }, ErrUnsupported},
	} {
		h, req := newStackHub(), stackRequest()
		tc.change(h, &req)
		g, merged := h.start(t)
		if _, err := g.RollBackStack(context.Background(), req); !errors.Is(err, tc.want) || len(h.posted) != 0 || len(*merged) != 0 {
			t.Errorf("%s: %v, wrote %v, want %v", name, err, h.posted, tc.want)
		}
	}
}

func TestAStackRollbackAsksForLeave(t *testing.T) {
	h := newStackHub()
	g, _ := h.start(t)
	full := errors.New("too many")
	g.BeforeWriting(func(app string) error {
		if app != "docker/testing-shop" {
			t.Errorf("asked for %s", app)
		}
		return full
	})
	if _, err := g.RollBackStack(context.Background(), stackRequest()); !errors.Is(err, full) || len(h.posted) != 0 {
		t.Fatalf("%v, wrote %v", err, h.posted)
	}
}

func TestStackNamesLeavesOutWhatCannotBeRolledBack(t *testing.T) {
	h := newStackHub()
	h.files[headCommit+":"+deployFile] = twoStacks + "---\n# nothing\n---\nname: testing-far\nworking_dir: x\nrepository_url: https://github.com/o/other\n---\nname: testing-here\nworking_dir: y\nreference: refs/heads/main\n"
	g, _ := h.start(t)
	names, err := g.StackNames(context.Background(), shopStacks())
	if err != nil || !slices.Equal(names, []string{"testing-shop", "testing-blog", "testing-here"}) {
		t.Fatalf("%v, %v", names, err)
	}
	folders, err := g.StackFolders(context.Background(), shopStacks())
	if err != nil || len(folders) != 3 || folders["testing-far"] != "" || folders["testing-shop"] != "apps/shop" {
		t.Errorf("folders = %v, %v, want those of this repository", folders, err)
	}
	from := shopStacks()
	from.Config = "none.yml"
	if _, err := g.StackFolders(context.Background(), from); !errors.Is(err, ErrInvalid) {
		t.Errorf("folders of no such file: %v", err)
	}
	if _, err := g.StackNames(context.Background(), from); !errors.Is(err, ErrInvalid) {
		t.Errorf("no such file: %v", err)
	}
	from.RepoURL = "x"
	if _, err := g.StackNames(context.Background(), from); !errors.Is(err, ErrUnsupported) {
		t.Errorf("no such host: %v", err)
	}
}

func TestStackVersions(t *testing.T) {
	h := newStackHub()
	h.history = append(h.history, ghCommit("moved000", "shop: moved here", "2025-12-01T00:00:00Z"), ghCommit("first000", "shop: first", "2025-11-01T00:00:00Z"))
	h.files["moved000:"+deployFile] = strings.Replace(twoStacks, "apps/shop\n", "apps/shop\npause: true\n", 1)
	g, _ := h.start(t)
	got, err := g.StackVersions(context.Background(), shopStacks(), "testing-shop", oldCommit)
	if err != nil || len(got) != 4 {
		t.Fatalf("%+v, %v", got, err)
	}
	if v := got[0]; v.Revision != headCommit || v.Title != "shop: 2.1.0" || v.Running || !reflect.DeepEqual(v.Images, []string{"example/shop:hea", "redis:8"}) || v.At.IsZero() {
		t.Errorf("newest = %+v", v)
	}
	if v := got[1]; !v.Running || v.Blocked != "" || v.Review != "" || !slices.Contains(v.Images, "example/shop:old") {
		t.Errorf("running = %+v", v)
	}
	if v := got[2]; v.Blocked != "" || !strings.Contains(v.Review, deployFile) || v.Images != nil {
		t.Errorf("another entry = %+v, want it offered for review", v)
	}
	if v := got[3]; !strings.Contains(v.Blocked, "there is no "+deployFile) {
		t.Errorf("before the deployment file = %+v, want it blocked", v)
	}
	if got, err := g.StackVersions(context.Background(), shopStacks(), "testing-shop", ""); err != nil || slices.ContainsFunc(got, func(v StackVersion) bool { return v.Running }) {
		t.Errorf("nothing known to run: %+v, %v", got, err)
	}
	if _, err := g.StackVersions(context.Background(), shopStacks(), "ghost", ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("a stack that is not there: %v", err)
	}
	h.fail = "contents/" + deployFile + "?ref=" + oldCommit
	if _, err := g.StackVersions(context.Background(), shopStacks(), "testing-shop", ""); err == nil || Refused(err) {
		t.Errorf("GitHub failing: %v, want no list that lacks a version", err)
	}
}

func TestComposeFilesAreFollowed(t *testing.T) {
	h := newStackHub()
	h.files = map[string]string{
		headCommit + ":apps/shop/a.yaml": `
include:
  - ../inc/one.yaml
  - {path: [../inc/two.yaml], env_file: ../inc/two.env}
  - {path: ../inc/three.yaml, project_directory: ../project}
  - {path: [../inc/four.yaml, ../far/five.yaml]}
services:
  web:
    image: old
    env_file: [web.env, {path: ../env/web.env, required: false}]
    label_file: ../labels/web
    build: {context: ../src, dockerfile: ../docker/Web, additional_contexts: {lib: ../lib}}
    volumes: ["../conf/web:/conf:ro", "data:/data", "/etc/x:/x", {type: bind, source: ../bind}, {type: volume, source: data}]
  worker: {build: ../worker, extends: {service: web}}
  tool: {build: {context: ../tool, additional_contexts: ["lib=../toollib"]}, extends: {file: ../ext/x.yaml, service: x}}
configs: {c: {file: ../conf/c.json}}
secrets: {s: {file: ../secret/s}, e: {environment: S}}
`,
		headCommit + ":apps/shop/b.yaml":    "services: {web: {image: new}}\n",
		headCommit + ":apps/inc/one.yaml":   "include: [../shop/a.yaml]\nconfigs: {d: {file: ./d.json}}\n",
		headCommit + ":apps/inc/two.yaml":   "{}",
		headCommit + ":apps/inc/three.yaml": "services: {x: {env_file: q.env}}",
		headCommit + ":apps/inc/four.yaml":  "{}",
		headCommit + ":apps/far/five.yaml":  "services: {x: {env_file: five.env}}",
		headCommit + ":apps/ext/x.yaml":     "services: {x: {env_file: x.env}}",
		headCommit + ":base/c.yaml":         "services: {x: {env_file: ../top.env}}",
	}
	g, _ := h.start(t)
	set := newRenderSet()
	images, err := g.composed(context.Background(), "/repos/o/r", headCommit, stack{Name: "testing-shop", WorkingDir: "apps/shop/", ComposeFiles: []string{"a.yaml", "b.yaml", "../../base/c.yaml"}, EnvFiles: []string{"../env/all.env"}}, set)
	if err != nil || !slices.Equal(images, []string{"new"}) {
		t.Fatalf("images %v, %v, want the later file to win", images, err)
	}
	for _, f := range []string{
		"apps/inc/one.yaml", "apps/inc/d.json", "apps/inc/two.yaml", "apps/inc/two.env", "apps/shop/web.env", "apps/env/web.env", "apps/env/all.env",
		"apps/labels/web", "apps/src/main.go", "apps/docker/Web", "apps/lib/x", "apps/conf/web/nginx.conf", "apps/bind/x", "apps/worker/x", "apps/conf/c.json", "apps/secret/s",
		"apps/project/q.env", "apps/inc/five.env", "apps/tool/x", "apps/toollib/x", "apps/ext/x.env", "apps/top.env",
	} {
		if !set.has(f) {
			t.Errorf("%s is used, and was not found", f)
		}
	}
	for _, f := range []string{"apps/shop/data", "etc/x", "apps/other/x", "apps/conf/other.json", "apps/inc/q.env", "apps/far/five.env", "top.env"} {
		if set.has(f) {
			t.Errorf("%s is not used", f)
		}
	}
}

func TestComposeFilesThatCannotBeFollowed(t *testing.T) {
	for name, tc := range map[string]struct{ file, body string }{
		"not YAML":              {"a.yaml", "\t{"},
		"a missing include":     {"a.yaml", "include: [gone.yaml]"},
		"a mount by variable":   {"a.yaml", "services: {web: {volumes: ['${CONF:-../conf}/x:/x']}}"},
		"a project by variable": {"a.yaml", "include: [{path: b.yaml, project_directory: '${DIR}'}]"},
		"a build of numbers":    {"a.yaml", "services: {web: {build: {context: ../src, additional_contexts: 3}}}"},
		"a file on the machine": {"/etc/a.yaml", ""},
	} {
		h := newStackHub()
		h.files[headCommit+":apps/shop/a.yaml"] = tc.body
		g, _ := h.start(t)
		if _, err := g.composed(context.Background(), "/repos/o/r", headCommit, stack{Name: "s", WorkingDir: "apps/shop", ComposeFiles: []string{tc.file}}, newRenderSet()); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}
