package server

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestAppWarningsAreThoseOfItsNamespace(t *testing.T) {
	s, fc, _, _ := newServer(Options{Docker: fakeDocker{}})
	rec := do(s, "GET", "/api/apps/production/shop/warnings", "", authed)
	if body := rec.Body.String(); rec.Code != http.StatusOK || strings.Count(body, `"object"`) != 2 || !strings.Contains(body, "job/import") || strings.Contains(body, "other") {
		t.Errorf("warnings = %d %s, want those of the app and of its jobs only", rec.Code, body)
	}
	if rec := do(s, "GET", "/api/apps/testing/web/warnings", "", authed); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"warnings":[]`) {
		t.Errorf("a Docker app = %d %s, want none", rec.Code, rec.Body)
	}
	if rec := do(s, "GET", "/api/apps/production/nothing/warnings", "", authed); rec.Code != http.StatusBadRequest {
		t.Errorf("an unknown app = %d", rec.Code)
	}
	fc.warningsErr = errors.New("no events")
	if rec := do(s, "GET", "/api/apps/production/shop/warnings", "", authed); rec.Code < 500 {
		t.Errorf("events that cannot be read = %d, want a failure and not an empty list", rec.Code)
	}
}

func TestContainerWarningsAreItsOwn(t *testing.T) {
	s, _, _, _ := newServer(Options{Docker: fakeDocker{}})
	rec := do(s, "GET", "/api/containers/shop/a-1/warnings", "", authed)
	if body := rec.Body.String(); rec.Code != http.StatusOK || strings.Count(body, `"object"`) != 1 || !strings.Contains(body, `"namespace":"shop"`) {
		t.Errorf("warnings = %d %s, want those of the pod only", rec.Code, body)
	}
}
