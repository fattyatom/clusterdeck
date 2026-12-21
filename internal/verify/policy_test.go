package verify

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

const policyJSON = `{
 "_comment": "prose is ignored",
 "apps": {
  "dokploy/cloud/pocket-id": {"slug": "pocket-id", "monitor": "{app}-{env}", "images": ["x"], "_note": "n"},
  "infrastructure/argocd/manifests/sure": {"slug": "sure", "error_filter": "body CONTAINS 'boom'", "monitor": "finance-{env}-internal"},
  "infrastructure/argocd/manifests/clusterdeck": {"manual": "logs too rarely"},
  "infrastructure/argocd/manifests/exporter": {"health": "none"},
  "infrastructure/argocd/manifests/both": {"slug": "both", "health": "none"}
 }}`

func TestPolicySaysWhichAppsCanBeChecked(t *testing.T) {
	p, err := ParsePolicy([]byte(policyJSON))
	if err != nil {
		t.Fatal(err)
	}
	for app, want := range map[string]string{
		"dokploy/cloud/pocket-id":                      "",
		"infrastructure/argocd/manifests/sure":         "",
		"infrastructure/argocd/manifests/both":         "",
		"infrastructure/argocd/manifests/clusterdeck":  "logs too rarely",
		"infrastructure/argocd/manifests/exporter":     "no health mapping",
		"infrastructure/argocd/manifests/never-mapped": "no health mapping",
	} {
		c := p.For(app)
		if got := c.Unverifiable(); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%s: Unverifiable() = %q, want %q", app, got, want)
		}
		if c.App != app {
			t.Errorf("For(%q).App = %q", app, c.App)
		}
	}
	if c := p.For("infrastructure/argocd/manifests/sure"); c.Slug != "sure" || c.ErrorFilter != "body CONTAINS 'boom'" {
		t.Errorf("sure = %+v", c)
	}
}

func TestParsePolicyRefusesAFileWithoutApps(t *testing.T) {
	for _, raw := range []string{``, `{`, `{}`, `{"apps":{}}`} {
		if _, err := ParsePolicy([]byte(raw)); err == nil {
			t.Errorf("ParsePolicy(%q) succeeded: an unreadable file must not look like an unmapped app", raw)
		}
	}
}

func TestNamesAreRenderedPerEnvironment(t *testing.T) {
	const k3s = "infrastructure/argocd/manifests/"
	for _, tc := range []struct {
		app, monitor, argo string
		env                string
		wantMonitor        string
		wantArgo           string
		wantErr            bool
	}{
		{app: k3s + "webfinger", monitor: "{app}-{env}", env: "testing", wantMonitor: "webfinger-testing", wantArgo: "webfinger-testing"},
		{app: k3s + "webfinger", monitor: "{app}-{env}", env: "production", wantMonitor: "webfinger", wantArgo: "webfinger"},
		{app: k3s + "sure", monitor: "finance-{env}-internal", env: "testing", wantMonitor: "finance-testing-internal", wantArgo: "sure-testing"},
		{app: k3s + "sure", monitor: "finance-{env}-internal", env: "production", wantMonitor: "finance-internal", wantArgo: "sure"},
		{app: k3s + "x", argo: "{env}-custom", env: "production", wantArgo: "custom"},
		{app: k3s + "x", argo: "{env}-custom", env: "testing", wantArgo: "testing-custom"},
		{app: "dokploy/cloud/pocket-id", monitor: "{app}-{env}", env: "production", wantMonitor: "pocket-id"},
		{app: k3s + "x", monitor: "fixed-name", argo: "fixed", env: "testing", wantErr: true},
		{app: k3s + "x", monitor: "{app}-{env}-{zone}", argo: "{env}{zone}", env: "testing", wantErr: true},
	} {
		c := Contract{App: tc.app, Monitor: tc.monitor, Argo: tc.argo}
		m, errM := c.MonitorName(tc.env)
		a, errA := c.ArgoApplication(tc.env)
		if m != tc.wantMonitor || a != tc.wantArgo || errors.Is(errM, ErrContract) != tc.wantErr || errors.Is(errA, ErrContract) != tc.wantErr {
			t.Errorf("%+v: monitor %q (%v), argo %q (%v)", tc, m, errM, a, errA)
		}
	}
}

type fakeGitHub struct {
	answers map[string]string
	asked   []string
}

func (f *fakeGitHub) Get(_ context.Context, path string, out any) error {
	f.asked = append(f.asked, path)
	raw, ok := f.answers[path]
	if !ok {
		return errors.New("HTTP 404")
	}
	return json.Unmarshal([]byte(raw), out)
}

func contentsAnswer(encoding, body string) string {
	b64 := base64.StdEncoding.EncodeToString([]byte(body))
	raw, _ := json.Marshal(map[string]string{"encoding": encoding, "content": b64[:20] + "\n" + b64[20:]})
	return string(raw)
}

func TestRepoReadsThePolicyFromTheBranch(t *testing.T) {
	for branch, path := range map[string]string{
		"":         "/repos/o/homelab/contents/docker/pin-promoter/policy.json?ref=main",
		"rel/next": "/repos/o/homelab/contents/docker/pin-promoter/policy.json?ref=rel%2Fnext",
	} {
		gh := &fakeGitHub{answers: map[string]string{path: contentsAnswer("base64", policyJSON)}}
		p, err := (&Repo{GitHub: gh, Owner: "o", Name: "homelab", Branch: branch}).Policy(context.Background())
		if err != nil || p.For("dokploy/cloud/pocket-id").Slug != "pocket-id" {
			t.Errorf("branch %q: policy = %+v, %v (asked %v)", branch, p, err, gh.asked)
		}
	}
}

func TestRepoPolicyFailsWhenTheFileCannotBeRead(t *testing.T) {
	const path = "/repos/o/homelab/contents/docker/pin-promoter/policy.json?ref=main"
	for name, answers := range map[string]map[string]string{
		"missing":       {},
		"too large":     {path: `{"encoding":"none","content":""}`},
		"broken base64": {path: `{"encoding":"base64","content":"%%%"}`},
		"broken json":   {path: contentsAnswer("base64", "this is not a policy file")},
	} {
		if _, err := (&Repo{GitHub: &fakeGitHub{answers: answers}, Owner: "o", Name: "homelab"}).Policy(context.Background()); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func TestRepoContains(t *testing.T) {
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	path := "/repos/o/homelab/compare/" + a + "..." + b + "?per_page=1&page=2"
	for _, tc := range []struct {
		name, commit, revision, status string
		want, fails, noCall            bool
	}{
		{name: "same commit", commit: a, revision: a, want: true, noCall: true},
		{name: "ahead", commit: a, revision: b, status: "ahead", want: true},
		{name: "identical", commit: a, revision: b, status: "identical", want: true},
		{name: "behind", commit: a, revision: b, status: "behind"},
		{name: "diverged", commit: a, revision: b, status: "diverged"},
		{name: "odd answer", commit: a, revision: b, status: "", fails: true},
		{name: "branch name", commit: a, revision: "main", fails: true, noCall: true},
		{name: "empty", commit: "", revision: "", fails: true, noCall: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gh := &fakeGitHub{answers: map[string]string{path: `{"status":"` + tc.status + `"}`}}
			got, err := (&Repo{GitHub: gh, Owner: "o", Name: "homelab"}).Contains(context.Background(), tc.commit, tc.revision)
			if got != tc.want || (err != nil) != tc.fails || (len(gh.asked) == 0) != tc.noCall {
				t.Fatalf("Contains = %v, %v after %v", got, err, gh.asked)
			}
		})
	}
	if _, err := (&Repo{GitHub: &fakeGitHub{}, Owner: "o", Name: "homelab"}).Contains(context.Background(), a, b); err == nil {
		t.Fatal("a failed comparison must be an error, not \"does not contain\"")
	}
}
