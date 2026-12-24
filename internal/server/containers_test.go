package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func readContainers(t *testing.T, s http.Handler) containerList {
	t.Helper()
	rec := do(s, "GET", "/api/containers", "", authed)
	var got containerList
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("containers = %d %s (%v)", rec.Code, rec.Body, err)
	}
	return got
}

func TestContainersHoldsThoseOfBothPlatforms(t *testing.T) {
	s, _, _, _ := newServer(Options{Docker: fakeDocker{}, ActionsEnabled: true, AuthHeader: "X-Forwarded-Email"})
	got := readContainers(t, s)
	if len(got.Containers) != 7 || len(got.Notices) != 1 {
		t.Fatalf("containers = %+v", got)
	}
	web, backup, docker, migrate := got.Containers[0], got.Containers[1], got.Containers[2], got.Containers[3]
	if web.Platform != "Kubernetes" || web.Owner == nil || web.Owner.Group != "shop" || !web.CanAct || *web.Restarts != 2 || web.Node != "n1" || web.Phase != "Running" || web.Images[0] != "example/a:1" || web.Containers[0] != "a" {
		t.Errorf("pod = %+v", web)
	}
	if web.CPUUsageMilli == nil || *web.CPUUsageMilli != 300 || web.MemUsageBytes == nil || *web.MemUsageBytes != 4096 || docker.CPUUsageMilli != nil {
		t.Errorf("usage = %+v and %+v, want the pod's, and unknown for Docker", web.Usage, docker.Usage)
	}
	if backup.Owner != nil || backup.CanAct {
		t.Errorf("pod of no app = %+v, want no action: nothing may start it again", backup)
	}
	if docker.Platform != "Docker" || docker.Namespace != "testing-web" || docker.Name != "testing-web-web-1" || docker.Phase != "Running" || docker.Restarts != nil || docker.CanAct || docker.Owner == nil || docker.Owner.Env != "testing" || docker.Owner.Group != "web" || docker.Images[0] != "example/web:2" {
		t.Errorf("Docker container = %+v", docker)
	}
	if migrate.Phase != "" {
		t.Errorf("a container that ended is %q", migrate.Phase)
	}
}

func TestContainersCannotBeRestartedByWhoMayNotAct(t *testing.T) {
	s, _, _, _ := newServer(Options{ActionsEnabled: true, AuthHeader: "X-Forwarded-Email", ViewOnlyUsers: []string{"me@example.com"}})
	if got := readContainers(t, s); len(got.Containers) != 2 || got.Containers[0].CanAct {
		t.Errorf("containers = %+v, want no action for a viewer", got.Containers)
	}
}

func TestContainersSayWhatTheyCouldNotRead(t *testing.T) {
	s, fc, _, logs := newServer(Options{Docker: fakeDocker{err: errors.New("no answer")}})
	fc.appsErr = errors.New("no apps")
	got := readContainers(t, s)
	if strings.Join(got.Notices, "|") != "Apps: no apps|Docker: no answer" || got.Containers[0].Name != "a-1" {
		t.Errorf("containers = %+v, want the pods and two notices", got)
	}
	if !strings.Contains(logs.String(), "no answer") || !strings.Contains(logs.String(), "no apps") {
		t.Errorf("log = %q, want both reasons", logs)
	}
	fc.podsErr = errors.New("no pods")
	if rec := do(s, "GET", "/api/containers", "", authed); rec.Code != http.StatusInternalServerError {
		t.Errorf("without pods = %d, want 500", rec.Code)
	}
}
