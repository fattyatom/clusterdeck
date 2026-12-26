package release

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/fattyatom/clusterdeck/internal/gitops"
)

// commitsAPI answers the commits of a path at a revision, and what they came from.
type commitsAPI struct {
	byPath map[string]any // folder, or revision:folder -> commits
	other  map[string]any // API path under the repository -> response
	fail   string
	calls  []string
}

func (c *commitsAPI) Get(_ context.Context, p string, out any) error {
	c.calls = append(c.calls, p)
	u, _ := url.Parse(p)
	rest := strings.TrimPrefix(u.Path, repo)
	if c.fail != "" && strings.HasPrefix(rest, c.fail) {
		return forbidden()
	}
	v, ok := c.other[rest]
	if rest == "/commits" {
		dir, sha := u.Query().Get("path"), u.Query().Get("sha")
		v, ok = c.byPath[sha+":"+dir], sha != ""
		if v == nil {
			v = c.byPath[dir]
		}
		if v == nil {
			v = []any{}
		}
	}
	if !ok {
		v = []any{}
	}
	raw, _ := json.Marshal(v)
	return json.Unmarshal(raw, out)
}

func gitCommit(sha string, ago time.Duration, login string) []map[string]any {
	return []map[string]any{{"sha": sha, "author": map[string]any{"login": login}, "commit": map[string]any{
		"message": "change " + sha + "\n\nbody", "author": map[string]any{"name": "A Name"}, "committer": map[string]any{"date": ts(now.Add(-ago))}}}}
}

func merged(n int, sha string, extra map[string]any) map[string]any {
	p := map[string]any{"number": n, "title": "PR title", "html_url": "https://github.com/acme/infra/pull/1",
		"merged_at": ts(now.Add(-time.Hour)), "merge_commit_sha": sha}
	for k, v := range extra {
		p[k] = v
	}
	return p
}

const shopDir = "apps/shop"

func shopSource(env string) gitops.Source {
	return gitops.Source{RepoURL: "https://github.com/acme/infra.git", Path: shopDir + "/" + env}
}

func withAPI(api GitHub) *Promotions {
	return &Promotions{GitHub: api, Owner: "acme", Repo: "infra"}
}

func TestMergeForNamesThePullRequestAndWhoMergedIt(t *testing.T) {
	api := &commitsAPI{
		byPath: map[string]any{shopDir + "/testing": gitCommit("c1", 2*time.Hour, "author")},
		other: map[string]any{
			"/commits/c1/pulls": []any{merged(3, "other", nil), map[string]any{"number": 4}, merged(7, "c1", nil)},
			"/pulls/7":          merged(7, "c1", map[string]any{"merged_by": map[string]any{"login": "pin-promoter[bot]"}}),
		},
	}
	m, err := withAPI(api).MergeFor(context.Background(), shopSource("testing"), "head")
	if err != nil {
		t.Fatal(err)
	}
	if m.SHA != "c1" || m.PR != 7 || m.Title != "PR title" || m.By != "pin-promoter" || !m.At.Equal(now.Add(-time.Hour)) || m.Kind != "" || m.URL == "" {
		t.Fatalf("merge = %+v", m)
	}
	if !strings.Contains(api.calls[0], "sha=head") {
		t.Fatalf("asked %s, want the history as of the synced revision", api.calls[0])
	}
}

func TestMergeForFollowsTheSharedBase(t *testing.T) {
	api := &commitsAPI{byPath: map[string]any{
		shopDir + "/testing":    gitCommit("old", 5*time.Hour, "a"),
		shopDir + "/base":       gitCommit("base", time.Hour, "b"),
		shopDir + "/production": gitCommit("prod", time.Minute, "c"),
	}}
	m, _ := withAPI(api).MergeFor(context.Background(), shopSource("testing"), "head")
	if m == nil || m.SHA != "base" || m.PR != 0 || m.By != "b" || m.Title != "change base" {
		t.Fatalf("merge = %+v, want the newer commit to base and not production's", m)
	}
}

func TestMergeForADirectPushWithoutALogin(t *testing.T) {
	api := &commitsAPI{byPath: map[string]any{"platform/x": gitCommit("c1", time.Hour, "")}}
	m, _ := withAPI(api).MergeFor(context.Background(), gitops.Source{Path: "/platform/x/"}, "head")
	if m == nil || m.By != "A Name" || len(api.calls) != 2 {
		t.Fatalf("merge = %+v after %v", m, api.calls)
	}
}

func TestMergeForNothingFoundOrRefused(t *testing.T) {
	if m, err := withAPI(&commitsAPI{}).MergeFor(context.Background(), shopSource("testing"), "head"); m != nil || err != nil {
		t.Fatalf("merge = %+v, %v", m, err)
	}
	for _, fail := range []string{"/commits", "/commits/c1/pulls", "/pulls/7"} {
		api := &commitsAPI{fail: fail, byPath: map[string]any{shopDir + "/testing": gitCommit("c1", time.Hour, "a")},
			other: map[string]any{"/commits/c1/pulls": []any{merged(7, "c1", nil)}}}
		if m, err := withAPI(api).MergeFor(context.Background(), shopSource("testing"), "head"); err == nil || m != nil {
			t.Fatalf("%s refused: merge = %+v, %v; want an error so it is asked again", fail, m, err)
		}
	}
}

func TestMergeKinds(t *testing.T) {
	for _, tc := range []struct {
		name  string
		extra map[string]any
		want  Merge
	}{
		{"promotion", map[string]any{"labels": labels(LabelPromotion), "body": footer(map[string]any{"old_tag": "1", "new_tag": "2"})}, Merge{Kind: KindPromotion, From: "1", To: "2"}},
		{"folder promotion", map[string]any{"labels": labels(LabelFolderPromotion)}, Merge{Kind: KindPromotion}},
		{"pin rollback", map[string]any{"labels": labels(LabelPromotion, LabelRollback), "body": footer(map[string]any{"old_tag": "2", "new_tag": "1", "rollback": 5})}, Merge{Kind: KindRollback, From: "2", To: "1", RollbackOf: 5}},
		{"clusterdeck rollback", map[string]any{"head": map[string]any{"ref": gitops.BranchFor("shop", "abc") + "x"}}, Merge{Kind: KindRollback, BackTo: "x"}},
		{"any other change", nil, Merge{}},
	} {
		raw, _ := json.Marshal(merged(1, "c", tc.extra))
		var p pull
		if err := json.Unmarshal(raw, &p); err != nil {
			t.Fatal(err)
		}
		var got Merge
		got.classify(p)
		if got != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestOwnsOnlyItsRepository(t *testing.T) {
	p := withAPI(&commitsAPI{})
	other := gitops.Source{RepoURL: "https://github.com/someone/charts"}
	mine := shopSource("testing")
	if !p.Owns(&mine) || p.Owns(&other) || p.Owns(nil) || (*Promotions)(nil).Owns(&mine) {
		t.Fatal("Owns must match the configured repository only")
	}
}
