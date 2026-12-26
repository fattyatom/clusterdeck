package gitops

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// merging answers the merge call with each status in turn, and the rest like f.
func merging(t *testing.T, f *fakeGitHub, statuses ...int) (*GitHub, *[]map[string]any) {
	t.Helper()
	var asked []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			f.ServeHTTP(w, r)
			return
		}
		if r.URL.Path != "/repos/o/r/pulls/7/merge" {
			t.Errorf("merged %s", r.URL.Path)
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		asked = append(asked, body)
		w.WriteHeader(statuses[min(len(asked), len(statuses))-1])
		w.Write([]byte(`{"message":"Base branch was modified"}`))
	}))
	t.Cleanup(srv.Close)
	return &GitHub{API: srv.URL, Token: "t", MergeWait: 1}, &asked
}

func reviewless() *fakeGitHub {
	f := restoreFake(unhookedTarget(), hookedHead())
	f.compare["files"] = []any{map[string]any{"filename": shopDir + "/config.yaml"}}
	f.contents[shopDir] = dirListing("kustomization.yaml", "config.yaml")
	f.contents[shopDir+"/kustomization.yaml"] = kfile("resources:\n- config.yaml\n")
	return f
}

func TestMergeRollbackMergesOnlyWhatItOpened(t *testing.T) {
	g, asked := merging(t, reviewless(), http.StatusOK)
	req := restoreRequest()
	pr, err := g.OpenRestoreRollback(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if pr.Review != "" {
		t.Fatalf("review = %q, want none: only the application's folder changed", pr.Review)
	}
	if err := g.MergeRollback(context.Background(), req.Source, pr); err != nil {
		t.Fatal(err)
	}
	got := (*asked)[0]
	if got["sha"] != "newcommit" || got["merge_method"] != "squash" || got["commit_title"] != "Roll back shop-testing to old1111 and restore its data (#7)" {
		t.Fatalf("merge = %v, want the commit it wrote pinned", got)
	}
	if body := got["commit_message"].(string); !strings.Contains(body, TrailerFor("shop-testing")) || strings.HasPrefix(body, "Roll back") {
		t.Fatalf("message = %q, want the trailer that marks a rollback kept, and no second title", body)
	}
}

func TestMergeRollbackTriesAgainWhenTheBranchMoved(t *testing.T) {
	for _, tc := range []struct {
		name     string
		statuses []int
		calls    int
		ok       bool
	}{
		{"the base moved", []int{405, 200}, 2, true},
		{"it stays refused", []int{405}, mergeTries, false},
		{"someone pushed to the pull request", []int{409}, 1, false},
		{"no permission", []int{403}, 1, false},
	} {
		g, asked := merging(t, reviewless(), tc.statuses...)
		pr, err := g.OpenRestoreRollback(context.Background(), restoreRequest())
		if err != nil {
			t.Fatal(err)
		}
		if err := g.MergeRollback(context.Background(), restoreRequest().Source, pr); (err == nil) != tc.ok || len(*asked) != tc.calls {
			t.Errorf("%s: %d calls, %v", tc.name, len(*asked), err)
		}
	}
}

func TestMergeRollbackStopsWithTheRequest(t *testing.T) {
	g, asked := merging(t, reviewless(), 405)
	pr, _ := g.OpenRestoreRollback(context.Background(), restoreRequest())
	g.MergeWait = 1 << 40
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := g.MergeRollback(ctx, restoreRequest().Source, pr); err == nil || len(*asked) > 1 {
		t.Fatalf("%d calls, %v", len(*asked), err)
	}
}

func TestMergeRollbackRefusals(t *testing.T) {
	src := restoreRequest().Source
	for name, pr := range map[string]*PullRequest{
		"opened earlier, so its content is not known": {Number: 7, Branch: BranchPrefix + "x", Existing: true, head: "c"},
		"not a rollback branch":                       {Number: 7, Branch: "feature", head: "c"},
		"no commit to pin":                            {Number: 7, Branch: BranchPrefix + "x"},
		"needs a look":                                {Number: 7, Branch: BranchPrefix + "x", head: "c", Review: "base/ changed too"},
	} {
		g, asked := merging(t, newFake(), 200)
		if err := g.MergeRollback(context.Background(), src, pr); !errors.Is(err, ErrInvalid) || len(*asked) != 0 {
			t.Errorf("%s: %d calls, %v", name, len(*asked), err)
		}
	}
	g, _ := merging(t, newFake(), 200)
	if err := g.MergeRollback(context.Background(), Source{RepoURL: "https://example.com/x"}, &PullRequest{Number: 7, Branch: BranchPrefix + "x", head: "c"}); !errors.Is(err, ErrUnsupported) {
		t.Errorf("another host: %v", err)
	}
}

func TestReviewIsAskedForWhatARollbackLeavesOut(t *testing.T) {
	many := make([]any, maxCompareFiles)
	for i := range many {
		many[i] = map[string]any{"filename": shopDir + "/config.yaml"}
	}
	for _, tc := range []struct {
		name   string
		change func(*fakeGitHub)
		want   string
	}{
		{"a file it uses outside its folder changed", func(f *fakeGitHub) {
			f.contents[shopDir+"/kustomization.yaml"] = kfile("resources:\n- ../base\n")
			f.contents["apps/shop/base"] = dirListing("deploy.yaml")
			f.compare["files"] = []any{map[string]any{"filename": "apps/shop/base/deploy.yaml"}}
		}, "outside"},
		{"its kustomization cannot be followed", func(f *fakeGitHub) { delete(f.contents, shopDir+"/kustomization.yaml") }, "kustomization"},
		{"the list of changes is cut", func(f *fakeGitHub) { f.compare["files"] = many }, "too many"},
	} {
		f := reviewless()
		tc.change(f)
		g, _ := merging(t, f, 200)
		pr, err := g.OpenRestoreRollback(context.Background(), restoreRequest())
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(pr.Review, tc.want) {
			t.Errorf("%s: review = %q, want %q", tc.name, pr.Review, tc.want)
		}
		plain, err := g.OpenRollback(context.Background(), Request{App: "other", Source: restoreRequest().Source, FromRevision: "head2222bbbb", ToRevision: "old1111aaaa", User: "me"})
		if err != nil || !strings.Contains(plain.Review, tc.want) {
			t.Errorf("%s: a rollback without data: %+v, %v", tc.name, plain, err)
		}
	}
	f := reviewless()
	f.contents[shopDir+"/kustomization.yaml"] = nil
	req := restoreRequest()
	req.DataOnly = true
	g, _ := merging(t, f, 200)
	if pr, err := g.OpenRestoreRollback(context.Background(), req); err != nil || pr.Review != "" {
		t.Errorf("a data restore leaves no file out: %+v, %v", pr, err)
	}
}
