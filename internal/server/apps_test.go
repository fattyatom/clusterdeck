package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestAppsStillAnswerWithoutTheirBackups(t *testing.T) {
	for name, tc := range map[string]struct {
		jobsErr, restoreErr error
		want                string
		jobs, templates     bool
	}{
		"all read":            {nil, nil, "", true, true},
		"jobs refused":        {errors.New("no cronjobs"), nil, "no cronjobs", false, true},
		"templates refused":   {nil, errors.New("no configmaps"), "no configmaps", true, false},
		"neither can be read": {errors.New("no cronjobs"), errors.New("no configmaps"), "no cronjobs", false, false},
	} {
		t.Run(name, func(t *testing.T) {
			s, fc, _, logs := newServer(Options{AuthHeader: "X-User"})
			fc.jobsErr, fc.restoreErr = tc.jobsErr, tc.restoreErr
			if rec := do(s, "GET", "/api/apps", "", nil); rec.Code != http.StatusUnauthorized {
				t.Fatalf("signed out = %d, want 401", rec.Code)
			}
			rec := do(s, "GET", "/api/apps", "", map[string]string{"X-User": "alex@example.com"})
			var got appList
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK || len(got.Environments) != 1 {
				t.Fatalf("apps = %d %s", rec.Code, rec.Body)
			}
			g := got.Environments[0].Groups[0]
			if got.BackupError != tc.want || (g.Jobs != nil) != tc.jobs || (g.Templates != nil) != tc.templates {
				t.Errorf("error %q, group %+v", got.BackupError, g)
			}
			if tc.want != "" && !strings.Contains(logs.String(), tc.want) {
				t.Errorf("the log does not say why: %s", logs)
			}
		})
	}
}
