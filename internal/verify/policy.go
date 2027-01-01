package verify

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
)

const DefaultErrorFilter = "severity_text IN ('ERROR', 'FATAL') OR body REGEXP ' (ERR|FTL|PNC) '"

var ErrContract = errors.New("policy.json contract cannot be used")

type Contract struct {
	App         string `json:"-"`
	Slug        string `json:"slug"`
	ErrorFilter string `json:"error_filter"`
	Monitor     string `json:"monitor"`
	Argo        string `json:"argo"`
	RunProof    string `json:"run_proof"`
	Manual      string `json:"manual"`
	Health      string `json:"health"`

	release bool
}

// Policy is a promotion policy, whose apps also say how a release is checked. An
// entry in releases replaces the app's own for that, and names all there is to check.
type Policy struct {
	Apps     map[string]Contract `json:"apps"`
	Releases map[string]Contract `json:"releases"`
}

func ParsePolicy(raw []byte) (Policy, error) {
	var p Policy
	if err := json.Unmarshal(raw, &p); err != nil {
		return Policy{}, fmt.Errorf("policy.json: %w", err)
	}
	if len(p.Apps) == 0 {
		return Policy{}, errors.New("policy.json: no apps")
	}
	return p, nil
}

func (p Policy) For(app string) Contract {
	c, release := p.Releases[app]
	if !release {
		c = p.Apps[app]
	}
	c.App, c.release = app, release
	return c
}

func (c Contract) Unverifiable() string {
	switch {
	case c.Manual != "":
		return "manual review by contract: " + c.Manual
	case c.release && c.Slug == "" && (c.RunProof != "" || c.ErrorFilter != ""):
		return "its release rule reads logs, so it needs a slug in policy.json"
	case c.Slug == "" && !c.release:
		return "no health mapping in policy.json"
	}
	return ""
}

// judgesErrors says whether error lines count. A release rule has to ask for it:
// it is for apps whose logs say too little, or too much, for the usual check.
func (c Contract) judgesErrors() bool { return !c.release || c.ErrorFilter != "" }

func (c Contract) MonitorName(env string) (string, error) {
	if c.Monitor == "" {
		return "", nil
	}
	return render(c.Monitor, c.App, env)
}

func (c Contract) ArgoApplication(env string) (string, error) {
	template := c.Argo
	if template == "" {
		template = "{app}-{env}"
	}
	return render(template, c.App, env)
}

var dashes = regexp.MustCompile(`-{2,}`)

func render(template, app, env string) (string, error) {
	if !strings.Contains(template, "{env}") {
		return "", fmt.Errorf("%w: template %q has no {env}", ErrContract, template)
	}
	production := env == "production"
	if production {
		env = ""
	}
	name := strings.NewReplacer("{app}", path.Base(app), "{env}", env).Replace(template)
	if strings.ContainsAny(name, "{}") {
		return "", fmt.Errorf("%w: template %q names an unknown field", ErrContract, template)
	}
	if production {
		name = strings.Trim(dashes.ReplaceAllString(name, "-"), "-")
	}
	return name, nil
}
