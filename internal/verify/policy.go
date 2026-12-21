package verify

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
)

const k3sRoot = "infrastructure/argocd/manifests/"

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
}

type Policy struct {
	Apps map[string]Contract `json:"apps"`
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
	c := p.Apps[app]
	c.App = app
	return c
}

func (c Contract) Unverifiable() string {
	switch {
	case c.Manual != "":
		return "manual review by contract: " + c.Manual
	case c.Slug == "":
		return "no health mapping in policy.json"
	}
	return ""
}

func (c Contract) MonitorName(env string) (string, error) {
	if c.Monitor == "" {
		return "", nil
	}
	return render(c.Monitor, c.App, env)
}

func (c Contract) ArgoApplication(env string) (string, error) {
	if !onK3s(c.App) {
		return "", nil
	}
	template := c.Argo
	if template == "" {
		template = "{app}-{env}"
	}
	return render(template, c.App, env)
}

func onK3s(app string) bool { return strings.HasPrefix(app, k3sRoot) }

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
