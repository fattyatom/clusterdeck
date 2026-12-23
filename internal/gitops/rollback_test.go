package gitops

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestARollbackOnlyGoesBackToACommitOfTheBranch(t *testing.T) {
	for _, tc := range []struct {
		relation string
		ok       bool
	}{
		{"ahead", true},
		{"identical", true},
		{"diverged", false},
		{"behind", false},
		{"unknown", false},
		{"something new", false},
	} {
		t.Run(tc.relation, func(t *testing.T) {
			for name, open := range map[string]func(*GitHub) error{
				"rollback": func(g *GitHub) error {
					_, err := g.OpenRollback(context.Background(), restoreRequest().Request)
					return err
				},
				"with data": func(g *GitHub) error {
					_, err := g.OpenRestoreRollback(context.Background(), restoreRequest())
					return err
				},
			} {
				f := reviewless()
				f.relation = tc.relation
				err := open(client(t, f))
				if tc.ok && err != nil || !tc.ok && !errors.Is(err, ErrInvalid) {
					t.Errorf("%s: err = %v, want accepted %v", name, err, tc.ok)
				}
				if !tc.ok && len(f.posted) != 0 {
					t.Errorf("%s: wrote %v", name, f.posted)
				}
				if !slices.Equal(f.related, []string{"old1111aaaa...head2222bbbb"}) {
					t.Errorf("%s: compared %v, want the target with the branch's head", name, f.related)
				}
			}
		})
	}
}

func TestRestoringOnlyDataNamesNoCommitToCheck(t *testing.T) {
	f := reviewless()
	f.relation = "diverged"
	req := restoreRequest()
	req.DataOnly, req.ToRevision = true, ""
	if _, err := client(t, f).OpenRestoreRollback(context.Background(), req); err != nil {
		t.Fatal(err)
	}
}

func TestRollBackOpensAndMerges(t *testing.T) {
	withData, codeOnly := restoreRequest(), RestoreRequest{Request: restoreRequest().Request}
	for name, tc := range map[string]struct {
		req   RestoreRequest
		title string
	}{
		"with data":    {withData, "Roll back shop-testing to old1111 and restore its data (#7)"},
		"without data": {codeOnly, "Roll back shop-testing to old1111 (#7)"},
	} {
		g, asked := merging(t, reviewless(), 200)
		pr, err := g.RollBack(context.Background(), tc.req)
		if err != nil || pr.Number != 7 || pr.Unmerged != "" || len(*asked) != 1 || (*asked)[0]["commit_title"] != tc.title {
			t.Errorf("%s: %+v, %v, merged %v", name, pr, err, *asked)
		}
	}
}

func TestRollBackNeverDropsHalfARestore(t *testing.T) {
	for name, change := range map[string]func(*RestoreRequest){
		"no snapshot":            func(r *RestoreRequest) { r.Snapshot = "" },
		"no release":             func(r *RestoreRequest) { r.ReleaseID = "" },
		"only data, but no file": func(r *RestoreRequest) { r.ReleaseID, r.Snapshot, r.DataOnly = "", "", true },
	} {
		f := reviewless()
		g, asked := merging(t, f, 200)
		req := restoreRequest()
		change(&req)
		if _, err := g.RollBack(context.Background(), req); !errors.Is(err, ErrInvalid) || len(f.posted) != 0 || len(*asked) != 0 {
			t.Errorf("%s: %v, wrote %v", name, err, f.posted)
		}
	}
}

func TestRollBackLeavesAPullRequestOpenAndSaysWhy(t *testing.T) {
	outside := func(f *fakeGitHub) { delete(f.contents, shopDir+"/kustomization.yaml") }
	open := func(f *fakeGitHub) {
		f.open = []map[string]any{{"number": 5, "html_url": "https://github.com/o/r/pull/5", "head": map[string]any{"ref": "clusterdeck/rollback-shop-testing-head222-to-old1111"}}}
	}
	for name, tc := range map[string]struct {
		change   func(*fakeGitHub)
		status   int
		merges   int
		existing bool
		says     string
	}{
		"it needs a look":   {outside, 200, 0, false, "needs a look first"},
		"it was open":       {open, 200, 0, true, ""},
		"GitHub refuses it": {func(*fakeGitHub) {}, 403, 1, false, "HTTP 403"},
	} {
		f := reviewless()
		tc.change(f)
		g, asked := merging(t, f, tc.status)
		pr, err := g.RollBack(context.Background(), RestoreRequest{Request: restoreRequest().Request})
		if err != nil || pr.Existing != tc.existing || len(*asked) != tc.merges || (tc.says == "") != (pr.Unmerged == "") || !strings.Contains(pr.Unmerged, tc.says) {
			t.Errorf("%s: %+v, %v, %d merges", name, pr, err, len(*asked))
		}
	}
}

func TestNothingIsWrittenWithoutLeave(t *testing.T) {
	full := errors.New("too many")
	for name, req := range map[string]RestoreRequest{"with data": restoreRequest(), "without data": {Request: restoreRequest().Request}} {
		f := reviewless()
		g, asked := merging(t, f, 200)
		var apps []string
		g.BeforeWriting(func(app string) error { apps = append(apps, app); return full })
		if _, err := g.RollBack(context.Background(), req); !errors.Is(err, full) || len(f.posted) != 0 || len(*asked) != 0 {
			t.Errorf("%s: %v, wrote %v", name, err, f.posted)
		}
		if !slices.Equal(apps, []string{"shop-testing"}) {
			t.Errorf("%s: asked for %v", name, apps)
		}
	}

	f := reviewless()
	f.relation = "diverged"
	g := client(t, f)
	g.BeforeWriting(func(string) error { t.Error("asked for a request that does not hold"); return nil })
	g.OpenRollback(context.Background(), restoreRequest().Request)
}

func TestRefusedTellsARequestFromAFailure(t *testing.T) {
	for _, err := range []error{ErrInvalid, ErrExists, ErrNoChange, ErrUnsupported} {
		if !Refused(fmt.Errorf("%w: x", err)) {
			t.Errorf("%v: want refused", err)
		}
	}
	for _, err := range []error{nil, errors.New("boom"), &apiError{Status: 403}} {
		if Refused(err) {
			t.Errorf("%v: want a failure", err)
		}
	}
}
