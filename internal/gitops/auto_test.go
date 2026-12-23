package gitops

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestOnlyATestingFolderGoesBackWithoutAPerson(t *testing.T) {
	for dir, ok := range map[string]bool{"apps/shop/testing": true, "apps/shop/production": false, "apps/shop": false, "apps/testing/shop": false} {
		err := aloneIn(dir)
		if ok != (err == nil) || err != nil && !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v, allowed should be %v", dir, err, ok)
		}
	}
}

func TestAnAutomaticRollbackOfProductionWritesNothing(t *testing.T) {
	h := newStackHub()
	g, merged := h.start(t)
	req := stackRequest()
	req.Auto, req.Reason = true, "unhealthy"
	if _, err := g.RollBackStack(context.Background(), req); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "testing") || len(h.posted) != 0 || len(*merged) != 0 {
		t.Fatalf("a stack in apps/shop: %v, wrote %v", err, h.posted)
	}
	f := reviewless()
	g, asked := merging(t, f, http.StatusOK)
	for _, dir := range []string{"apps/shop/production", "apps/shop"} {
		r := restoreRequest()
		r.Auto, r.Reason, r.Source.Path = true, "checks failed", dir
		if _, err := g.RollBack(context.Background(), r); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "testing") || len(f.posted) != 0 || len(*asked) != 0 {
			t.Errorf("an application in %s: %v, wrote %v", dir, err, f.posted)
		}
	}
}

func TestAnAutomaticRollbackSaysWhy(t *testing.T) {
	f := reviewless()
	g, asked := merging(t, f, http.StatusOK)
	r := restoreRequest()
	r.Auto, r.User, r.Reason = true, "clusterdeck", "3 error lines"
	pr, err := g.RollBack(context.Background(), r)
	if err != nil || pr.Unmerged != "" || len(*asked) != 1 {
		t.Fatalf("%+v, %v, merged %v", pr, err, *asked)
	}
	if body := f.posted["/pulls"][0]["body"].(string); !strings.Contains(body, "automatically because the rollout failed: 3 error lines") {
		t.Errorf("body = %s", body)
	}
}
