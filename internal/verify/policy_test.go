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
  "compose/login": {"slug": "login", "monitor": "{app}-{env}", "images": ["x"], "_note": "n"},
  "apps/shop": {"slug": "shop", "error_filter": "body CONTAINS 'boom'", "monitor": "store-{env}-internal"},
  "apps/clusterdeck": {"manual": "logs too rarely"},
  "apps/exporter": {"health": "none"},
  "apps/both": {"slug": "both", "health": "none"}
 }}`

func TestPolicySaysWhichAppsCanBeChecked(t *testing.T) {
	p, err := ParsePolicy([]byte(policyJSON))
	if err != nil {
		t.Fatal(err)
	}
	for app, want := range map[string]string{
		"compose/login":     "",
		"apps/shop":         "",
		"apps/both":         "",
		"apps/clusterdeck":  "logs too rarely",
		"apps/exporter":     "no health mapping",
		"apps/never-mapped": "no health mapping",
	} {
		c := p.For(app)
		if got := c.Unverifiable(); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%s: Unverifiable() = %q, want %q", app, got, want)
		}
		if c.App != app {
			t.Errorf("For(%q).App = %q", app, c.App)
		}
	}
	if c := p.For("apps/shop"); c.Slug != "shop" || c.ErrorFilter != "body CONTAINS 'boom'" {
		t.Errorf("shop = %+v", c)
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
	const k3s = "apps/"
	for _, tc := range []struct {
		app, monitor, argo string
		env                string
		wantMonitor        string
		wantArgo           string
		wantErr            bool
	}{
		{app: k3s + "search", monitor: "{app}-{env}", env: "testing", wantMonitor: "search-testing", wantArgo: "search-testing"},
		{app: k3s + "search", monitor: "{app}-{env}", env: "production", wantMonitor: "search", wantArgo: "search"},
		{app: k3s + "shop", monitor: "store-{env}-internal", env: "testing", wantMonitor: "store-testing-internal", wantArgo: "shop-testing"},
		{app: k3s + "shop", monitor: "store-{env}-internal", env: "production", wantMonitor: "store-internal", wantArgo: "shop"},
		{app: k3s + "x", argo: "{env}-custom", env: "production", wantArgo: "custom"},
		{app: k3s + "x", argo: "{env}-custom", env: "testing", wantArgo: "testing-custom"},
		{app: "compose/login", monitor: "{app}-{env}", env: "production", wantMonitor: "login", wantArgo: "login"},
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
		"":         "/repos/o/infra/contents/health/policy.json?ref=main",
		"rel/next": "/repos/o/infra/contents/health/policy.json?ref=rel%2Fnext",
	} {
		gh := &fakeGitHub{answers: map[string]string{path: contentsAnswer("base64", policyJSON)}}
		p, err := (&Repo{GitHub: gh, Owner: "o", Name: "infra", Branch: branch, PolicyPath: "health/policy.json"}).Policy(context.Background())
		if err != nil || p.For("compose/login").Slug != "login" {
			t.Errorf("branch %q: policy = %+v, %v (asked %v)", branch, p, err, gh.asked)
		}
	}
}

func TestRepoPolicyFailsWhenTheFileCannotBeRead(t *testing.T) {
	const path = "/repos/o/infra/contents/health/policy.json?ref=main"
	for name, answers := range map[string]map[string]string{
		"missing":       {},
		"too large":     {path: `{"encoding":"none","content":""}`},
		"broken base64": {path: `{"encoding":"base64","content":"%%%"}`},
		"broken json":   {path: contentsAnswer("base64", "this is not a policy file")},
	} {
		if _, err := (&Repo{GitHub: &fakeGitHub{answers: answers}, Owner: "o", Name: "infra", PolicyPath: "health/policy.json"}).Policy(context.Background()); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func TestRepoContains(t *testing.T) {
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	path := "/repos/o/infra/compare/" + a + "..." + b + "?per_page=1&page=2"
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
			got, err := (&Repo{GitHub: gh, Owner: "o", Name: "infra"}).Contains(context.Background(), tc.commit, tc.revision)
			if got != tc.want || (err != nil) != tc.fails || (len(gh.asked) == 0) != tc.noCall {
				t.Fatalf("Contains = %v, %v after %v", got, err, gh.asked)
			}
		})
	}
	if _, err := (&Repo{GitHub: &fakeGitHub{}, Owner: "o", Name: "infra"}).Contains(context.Background(), a, b); err == nil {
		t.Fatal("a failed comparison must be an error, not \"does not contain\"")
	}
}

func TestAReleaseRuleTakesTheContractsPlace(t *testing.T) {
	p, err := ParsePolicy([]byte(`{
 "apps": {
  "apps/shop": {"manual": "a person promotes it", "slug": ""},
  "apps/blog": {"slug": "blog", "monitor": "{app}-{env}"},
  "apps/search": {"manual": "a person promotes it"}
 },
 "releases": {
  "apps/shop": {"monitor": "{app}-{env}"},
  "apps/blog": {},
  "platform/relay": {"slug": "relay", "run_proof": "body CONTAINS 'done'"}
 }}`))
	if err != nil {
		t.Fatal(err)
	}
	for app, want := range map[string]Contract{
		"apps/shop":      {App: "apps/shop", Monitor: "{app}-{env}", release: true},
		"apps/blog":      {App: "apps/blog", release: true},
		"platform/relay": {App: "platform/relay", Slug: "relay", RunProof: "body CONTAINS 'done'", release: true},
		"apps/search":    {App: "apps/search", Manual: "a person promotes it"},
	} {
		if got := p.For(app); got != want {
			t.Errorf("For(%q) = %+v, want %+v", app, got, want)
		}
	}
	for app, want := range map[string]string{"apps/shop": "", "apps/blog": "", "platform/relay": "", "apps/search": "a person promotes it"} {
		if got := p.For(app).Unverifiable(); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%s: Unverifiable() = %q, want %q", app, got, want)
		}
	}
}

func TestAReleaseRuleThatReadsLogsNeedsASlug(t *testing.T) {
	for _, c := range []Contract{{RunProof: "x", release: true}, {ErrorFilter: "x", release: true}} {
		if got := c.Unverifiable(); !strings.Contains(got, "needs a slug") {
			t.Errorf("%+v: Unverifiable() = %q", c, got)
		}
	}
}

func TestAMisspelledReleaseRuleIsNotCheckedByTheRolloutAlone(t *testing.T) {
	p, err := ParsePolicy([]byte(`{"apps": {"apps/blog": {"slug": "blog", "typo": 1}}, "releases": {
  "apps/shop": {"_note": "prose is ignored", "monitr": "{app}-{env}"},
  "apps/photos": {"_note": "prose is ignored", "monitor": "{app}-{env}"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := p.For("apps/shop").Unverifiable(); !strings.Contains(got, `"monitr"`) {
		t.Errorf("shop: Unverifiable() = %q, want the unknown key named", got)
	}
	for _, app := range []string{"apps/photos", "apps/blog"} {
		if got := p.For(app).Unverifiable(); got != "" {
			t.Errorf("%s: Unverifiable() = %q", app, got)
		}
	}
	for _, raw := range []string{`{"apps":{"a":{}},"releases":[]}`, `{"apps":{"a":{}},"releases":{"b":1}}`} {
		if _, err := ParsePolicy([]byte(raw)); err == nil {
			t.Errorf("ParsePolicy(%s) succeeded", raw)
		}
	}
}

func TestAReleaseRuleWithAnEmptyValueIsNotCheckedByTheRolloutAlone(t *testing.T) {
	for _, rule := range []string{`null`, `{"monitor": ""}`, `{"monitor": null}`, `{"slug": ""}`, `{"monitor": " "}`, `{"slug": "shop", "run_proof": ""}`} {
		p, err := ParsePolicy([]byte(`{"apps": {"a": {}}, "releases": {"apps/shop": ` + rule + `}}`))
		if err != nil {
			t.Fatal(err)
		}
		if got := p.For("apps/shop").Unverifiable(); !strings.Contains(got, "empty") {
			t.Errorf("%s: Unverifiable() = %q, want it refused as empty", rule, got)
		}
	}
}

func TestOnlyAReleaseRuleOfItsOwnSaysConfigOnly(t *testing.T) {
	p, err := ParsePolicy([]byte(`{"apps": {"apps/blog": {"slug": "blog", "config_only": "ignored"}, "apps/shop": {"manual": "a person promotes it"}}, "releases": {
  "apps/shop": {"config_only": "routes"},
  "apps/photos": {"config_only": "routes", "monitor": "{app}-{env}"},
  "apps/search": {"config_only": "routes", "slug": "search"},
  "apps/empty": {"config_only": ""}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := p.For("apps/blog"); got.ConfigOnly != "" || got.Unverifiable() != "" {
		t.Errorf("blog = %+v, want its logs checked as ever", got)
	}
	if got := p.For("apps/shop"); got.ConfigOnly != "routes" || got.Unverifiable() != "" {
		t.Errorf("shop = %+v, %q", got, got.Unverifiable())
	}
	for app, want := range map[string]string{"apps/photos": "config_only", "apps/search": "config_only", "apps/empty": "empty"} {
		if got := p.For(app).Unverifiable(); !strings.Contains(got, want) {
			t.Errorf("%s: Unverifiable() = %q, want it refused", app, got)
		}
	}
}
