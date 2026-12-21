package gitops

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

const fullSHA = "0123456789abcdef0123456789abcdef01234567"

func TestPublishReleaseStatus(t *testing.T) {
	var path string
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, got = r.Method+" "+r.URL.Path, decode(t, r.Body)
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	g := &GitHub{API: srv.URL, Token: "t"}
	st := ReleaseStatus{Env: "testing", State: "success", Description: "shop healthy for 15 min", TargetURL: "https://deck.example.com/apps/shop"}
	if err := g.PublishReleaseStatus(context.Background(), request().Source, fullSHA, st); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"context": "clusterdeck/release-testing", "state": "success", "description": "shop healthy for 15 min", "target_url": "https://deck.example.com/apps/shop"}
	if path != "POST /repos/o/r/statuses/"+fullSHA || !reflect.DeepEqual(got, want) {
		t.Fatalf("%s %v, want %v", path, got, want)
	}

	st = ReleaseStatus{Env: "production", State: "failure", Description: strings.Repeat("é", 200)}
	if err := g.PublishReleaseStatus(context.Background(), request().Source, fullSHA, st); err != nil {
		t.Fatal(err)
	}
	if got["context"] != "clusterdeck/release-production" || got["description"] != strings.Repeat("é", 139)+"…" {
		t.Fatalf("GitHub refuses descriptions over 140 characters: %v", got)
	}
	if _, ok := got["target_url"]; ok {
		t.Fatalf("an empty link is left out: %v", got)
	}
}

func TestPublishReleaseStatusRefusals(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		http.Error(w, `{"message":"Resource not accessible by integration"}`, http.StatusForbidden)
	}))
	defer srv.Close()
	g := &GitHub{API: srv.URL, Token: "t"}
	ok := ReleaseStatus{Env: "testing", State: "pending"}
	for _, tc := range []struct {
		name string
		src  Source
		sha  string
		st   ReleaseStatus
		want error
	}{
		{"unknown environment", request().Source, fullSHA, ReleaseStatus{Env: "staging", State: "pending"}, ErrInvalid},
		{"unknown state", request().Source, fullSHA, ReleaseStatus{Env: "testing", State: "good"}, ErrInvalid},
		{"short sha", request().Source, "0123456", ok, ErrInvalid},
		{"branch instead of a sha", request().Source, "main", ok, ErrInvalid},
		{"not a github repository", Source{RepoURL: "https://gitlab.com/o/r"}, fullSHA, ok, ErrUnsupported},
	} {
		if err := g.PublishReleaseStatus(context.Background(), tc.src, tc.sha, tc.st); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", tc.name, err, tc.want)
		}
	}
	if calls != 0 {
		t.Fatalf("refused statuses reached GitHub %d times", calls)
	}
	err := g.PublishReleaseStatus(context.Background(), request().Source, fullSHA, ok)
	if !IsForbidden(err) || !strings.Contains(err.Error(), "Commit statuses: write") {
		t.Fatalf("err = %v, want a 403 naming the missing permission", err)
	}
}
