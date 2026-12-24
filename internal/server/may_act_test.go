package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/fattyatom/clusterdeck/internal/release"
)

func TestEachItemSaysWhetherTheUserMayActOnIt(t *testing.T) {
	const user = "alex@example.com"
	for name, tc := range map[string]struct {
		opts Options
		want bool
	}{
		"everywhere":        {Options{ActionsEnabled: true}, true},
		"in this namespace": {Options{ActionsEnabled: true, ActionNamespaces: []string{"blog", "shop"}}, true},
		"only in another":   {Options{ActionsEnabled: true, ActionNamespaces: []string{"blog"}}, false},
		"actions off":       {Options{ActionNamespaces: []string{"shop"}}, false},
		"view-only":         {Options{ActionsEnabled: true, ViewOnlyUsers: []string{user}}, false},
	} {
		t.Run(name, func(t *testing.T) {
			tc.opts.AuthHeader = "X-User"
			tc.opts.Releases = &fakeReleases{offers: map[string]release.Offer{"r": {Namespace: "shop"}}}
			s, _, _, _ := newServer(tc.opts)
			for path, items := range map[string]int{"/api/apps": 4, "/api/backups": 1, "/api/restores": 1, "/api/releases?application=shop": 1} {
				body := do(s, "GET", path, "", map[string]string{"X-User": user}).Body.String()
				if yes, no := strings.Count(body, `"canAct":true`), strings.Count(body, `"canAct":false`); (tc.want && (yes != items || no != 0)) || (!tc.want && (no != items || yes != 0)) {
					t.Errorf("%s: %d yes and %d no of %d, want all %v: %s", path, yes, no, items, tc.want, body)
				}
			}
		})
	}
}

func TestNobodySignedInMayAct(t *testing.T) {
	s, _, _, _ := newServer(Options{ActionsEnabled: true})
	if body := do(s, "GET", "/api/backups", "", nil).Body.String(); !strings.Contains(body, `"canAct":false`) {
		t.Errorf("backups = %s", body)
	}
}

func TestABrokenTemplateCannotBeRun(t *testing.T) {
	s, fc, _, _ := newServer(Options{ActionsEnabled: true, AuthHeader: "X-User"})
	fc.templateError = "no such field"
	var got []struct{ CanAct bool }
	body := do(s, "GET", "/api/restores", "", map[string]string{"X-User": "alex@example.com"}).Body.Bytes()
	if err := json.Unmarshal(body, &got); err != nil || len(got) != 1 || got[0].CanAct {
		t.Errorf("restores = %s", body)
	}
}
