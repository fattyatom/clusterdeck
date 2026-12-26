package rollback

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	authv1 "k8s.io/api/authentication/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/fattyatom/clusterdeck/internal/gitops"
	"github.com/fattyatom/clusterdeck/internal/kube"
	"github.com/fattyatom/clusterdeck/internal/release"
)

const (
	account  = "system:serviceaccount:clusterdeck:clusterdeck"
	audience = "clusterdeck-rollback"
)

// The client is what both users of git writes in clusterdeck take.
var (
	_ release.Git        = (*Client)(nil)
	_ kube.GitRollbacker = (*Client)(nil)
	_ Git                = (*gitops.GitHub)(nil)
	_ Apps               = (*kube.Client)(nil)
)

// reviewer knows a few tokens, and answers like the API server: with the
// audiences of the request that the token has.
func reviewer(t *testing.T) *fake.Clientset {
	t.Helper()
	cs := fake.NewSimpleClientset()
	cs.PrependReactor("create", "tokenreviews", func(a k8stesting.Action) (bool, runtime.Object, error) {
		review := a.(k8stesting.CreateAction).GetObject().(*authv1.TokenReview).DeepCopy()
		known := func(user string, audiences ...string) {
			review.Status = authv1.TokenReviewStatus{Authenticated: true, Audiences: audiences, User: authv1.UserInfo{Username: user}}
		}
		if len(review.Spec.Audiences) != 1 || review.Spec.Audiences[0] != audience {
			t.Errorf("asked for audiences %v, want %s", review.Spec.Audiences, audience)
		}
		switch review.Spec.Token {
		case "good":
			known(account, audience)
		case "neighbour":
			known("system:serviceaccount:clusterdeck:default", audience)
		case "old-api-server":
			known(account)
		case "expired":
			known(account, audience)
			review.Status.Authenticated = false
		case "down":
			return true, nil, errors.New("dial tcp 10.0.0.1:443: refused")
		}
		return true, review, nil
	})
	return cs
}

type fakeRoller struct {
	asked []Request
	pr    *gitops.PullRequest
	err   error
}

func (f *fakeRoller) RollBack(_ context.Context, req Request) (*gitops.PullRequest, error) {
	f.asked = append(f.asked, req)
	return f.pr, f.err
}

func serve(t *testing.T, service Roller) (string, *bytes.Buffer) {
	t.Helper()
	log := &bytes.Buffer{}
	srv := httptest.NewServer(Handler(&Callers{Core: reviewer(t), User: account, Audience: audience, Logger: slog.New(slog.NewJSONHandler(log, nil))}, service))
	t.Cleanup(srv.Close)
	return srv.URL, log
}

func post(t *testing.T, url, auth, body string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, url+path, strings.NewReader(body))
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out := map[string]any{}
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestOnlyClusterdecksAccountIsLetIn(t *testing.T) {
	for _, tc := range []struct {
		name, auth string
		status     int
	}{
		{"its token", "Bearer good", 200},
		{"no token", "", 401},
		{"an empty token", "Bearer ", 401},
		{"another scheme", "Basic good", 401},
		{"an unknown token", "Bearer nonsense", 401},
		{"a token Kubernetes no longer accepts", "Bearer expired", 401},
		{"a token whose audience was not confirmed", "Bearer old-api-server", 401},
		{"another account", "Bearer neighbour", 403},
		{"no answer from Kubernetes", "Bearer down", 502},
	} {
		service := &fakeRoller{pr: &gitops.PullRequest{Number: 9}}
		url, log := serve(t, service)
		status, body := post(t, url, tc.auth, `{"application":"shop-testing"}`)
		if status != tc.status || (len(service.asked) == 1) != (tc.status == 200) {
			t.Errorf("%s: HTTP %d %v, %d requests let in, want HTTP %d", tc.name, status, body, len(service.asked), tc.status)
		}
		if said := fmt.Sprint(body) + log.String(); strings.Contains(said, "good") || strings.Contains(said, "nonsense") || strings.Contains(fmt.Sprint(body), "10.0.0.1") {
			t.Errorf("%s: gives too much away: %s", tc.name, said)
		}
	}
	nobody := httptest.NewServer(Handler(&Callers{Core: anonymous(), Audience: audience, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}, &fakeRoller{pr: &gitops.PullRequest{}}))
	defer nobody.Close()
	if status, _ := post(t, nobody.URL, "Bearer good", `{}`); status != 403 {
		t.Errorf("without an account set: HTTP %d, want 403", status)
	}
}

// anonymous confirms every token, without a name.
func anonymous() *fake.Clientset {
	cs := fake.NewSimpleClientset()
	cs.PrependReactor("create", "tokenreviews", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, &authv1.TokenReview{Status: authv1.TokenReviewStatus{Authenticated: true, Audiences: []string{audience}}}, nil
	})
	return cs
}

func TestRequestsThatCannotBeRead(t *testing.T) {
	for name, body := range map[string]string{
		"not JSON":                 "shop",
		"a field it has no say in": `{"application":"shop-testing","path":"apps/photos/production"}`,
		"far too long":             `{"application":"` + strings.Repeat("a", maxBodyBytes) + `"}`,
	} {
		service := &fakeRoller{pr: &gitops.PullRequest{}}
		url, _ := serve(t, service)
		if status, got := post(t, url, "Bearer good", body); status != 400 || got["kind"] != "invalid" || len(service.asked) != 0 {
			t.Errorf("%s: HTTP %d %v, %d requests", name, status, got, len(service.asked))
		}
	}
}

func TestHealthNeedsNoToken(t *testing.T) {
	url, _ := serve(t, &fakeRoller{})
	resp, err := http.Get(url + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if body, _ := io.ReadAll(resp.Body); resp.StatusCode != 200 || string(body) != "ok" {
		t.Fatalf("HTTP %d %q", resp.StatusCode, body)
	}
}

func tokenFile(t *testing.T, token string) string {
	t.Helper()
	name := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(name, []byte(token), 0o600); err != nil {
		t.Fatal(err)
	}
	return name
}

func client(t *testing.T, url string) (*Client, *bytes.Buffer) {
	log := &bytes.Buffer{}
	return &Client{URL: url, TokenFile: tokenFile(t, "good\n"), Logger: slog.New(slog.NewJSONHandler(log, nil))}, log
}

func TestTheClientSendsNothingAboutWhereToWrite(t *testing.T) {
	service := &fakeRoller{pr: &gitops.PullRequest{Number: 9, URL: "https://github.com/acme/infra/pull/9", Branch: "clusterdeck/rollback-x", Existing: true, Unmerged: "a review is required"}}
	url, _ := serve(t, service)
	c, _ := client(t, url+"/")
	base := gitops.Request{App: "shop-testing", Source: gitops.Source{RepoURL: "https://github.com/acme/infra", Path: "apps/shop/testing"}, FromRevision: current, ToRevision: earlier, User: "me@example.com"}

	pr, err := c.RollBack(ctx, gitops.RestoreRequest{Request: base, ReleaseID: "testing-shop-3333333", Snapshot: dump})
	if err != nil || pr.Number != 9 || pr.URL != service.pr.URL || pr.Branch != service.pr.Branch || !pr.Existing || pr.Unmerged != "a review is required" {
		t.Fatalf("answer = %+v, %v", pr, err)
	}
	if _, err := c.RollBack(ctx, gitops.RestoreRequest{Request: base, ReleaseID: "r", Snapshot: dump, DataOnly: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.OpenRollback(ctx, base); err != nil {
		t.Fatal(err)
	}
	auto := base
	auto.Auto, auto.User, auto.Reason = true, "clusterdeck", "CrashLoopBackOff"
	if _, err := c.RollBack(ctx, gitops.RestoreRequest{Request: auto}); err != nil {
		t.Fatal(err)
	}
	want := []Request{askData(), askData(), ask(), ask()}
	want[1].Release, want[1].DataOnly = "r", true
	want[2].Merge = false
	want[3].Auto, want[3].User, want[3].Reason = true, "clusterdeck", "CrashLoopBackOff"
	if fmt.Sprint(service.asked) != fmt.Sprint(want) {
		t.Fatalf("asked\n%+v, want\n%+v", service.asked, want)
	}
}

func TestTheClientTellsARefusalFromAFailure(t *testing.T) {
	for _, known := range []error{gitops.ErrInvalid, gitops.ErrExists, gitops.ErrNoChange, gitops.ErrUnsupported} {
		refusal := fmt.Errorf("%w: because", known)
		url, _ := serve(t, &fakeRoller{err: refusal})
		c, _ := client(t, url)
		if _, err := c.OpenRollback(ctx, gitops.Request{}); !errors.Is(err, known) || err.Error() != refusal.Error() {
			t.Errorf("err = %v, want %v said once", err, refusal)
		}
	}
	url, _ := serve(t, &fakeRoller{err: errors.New("github: HTTP 502")})
	c, _ := client(t, url)
	if _, err := c.RollBack(ctx, gitops.RestoreRequest{}); err == nil || gitops.Refused(err) || !strings.Contains(err.Error(), "github: HTTP 502") {
		t.Errorf("GitHub failing: %v", err)
	}
	c.TokenFile = tokenFile(t, "neighbour")
	if _, err := c.RollBack(ctx, gitops.RestoreRequest{}); err == nil || gitops.Refused(err) || !strings.Contains(err.Error(), "may not ask") {
		t.Errorf("not let in: %v", err)
	}
}

func TestTheTokenIsReadForEveryRequest(t *testing.T) {
	url, _ := serve(t, &fakeRoller{pr: &gitops.PullRequest{Number: 9}})
	c, _ := client(t, url)
	os.WriteFile(c.TokenFile, []byte("expired"), 0o600)
	if _, err := c.OpenRollback(ctx, gitops.Request{}); err == nil {
		t.Fatal("an expired token was accepted")
	}
	os.WriteFile(c.TokenFile, []byte("good"), 0o600)
	if _, err := c.OpenRollback(ctx, gitops.Request{}); err != nil {
		t.Fatalf("a replaced token: %v", err)
	}
	c.TokenFile += "-missing"
	if _, err := c.OpenRollback(ctx, gitops.Request{}); err == nil || strings.Contains(err.Error(), c.TokenFile) {
		t.Fatalf("no token: %v, want an error without the path", err)
	}
}

func TestAServiceThatDoesNotAnswer(t *testing.T) {
	gone := httptest.NewServer(nil)
	gone.Close()
	c, log := client(t, gone.URL)
	_, err := c.RollBack(ctx, gitops.RestoreRequest{})
	if err == nil || gitops.Refused(err) || !strings.Contains(err.Error(), "nothing was changed") || strings.Contains(err.Error(), "127.0.0.1") {
		t.Errorf("not running: %v", err)
	}
	if !strings.Contains(log.String(), "127.0.0.1") {
		t.Errorf("log = %s, want the cause", log)
	}

	cut := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }))
	defer cut.Close()
	c, _ = client(t, cut.URL)
	if _, err := c.RollBack(ctx, gitops.RestoreRequest{}); err == nil || !strings.Contains(err.Error(), "look on GitHub") || strings.Contains(err.Error(), "127.0.0.1") {
		t.Errorf("cut off: %v, want it said that a pull request may be open", err)
	}

	odd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("<html>")) }))
	defer odd.Close()
	c, _ = client(t, odd.URL)
	if _, err := c.RollBack(ctx, gitops.RestoreRequest{}); err == nil {
		t.Error("something else answered, and that passed for a rollback")
	}
	empty := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("{}")) }))
	defer empty.Close()
	c, _ = client(t, empty.URL)
	if _, err := c.RollBack(ctx, gitops.RestoreRequest{}); err == nil {
		t.Error("an answer without a pull request passed for a rollback")
	}
}

func TestTheTokenIsNotSentElsewhere(t *testing.T) {
	asked := 0
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked++ }))
	defer other.Close()
	away := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	defer away.Close()
	c, _ := client(t, away.URL)
	if _, err := c.RollBack(ctx, gitops.RestoreRequest{}); err == nil || asked != 0 {
		t.Fatalf("err = %v, followed %d times", err, asked)
	}
}
