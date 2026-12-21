package kube

import (
	"context"
	"reflect"
	"testing"
	"time"
)

func oneApp(t *testing.T, obj map[string]any) ArgoApplication {
	t.Helper()
	c, _ := newClient(t, argoDyn(t, obj))
	apps, err := c.ArgoApplications(context.Background())
	if err != nil || len(apps) != 1 {
		t.Fatalf("apps = %+v, err = %v", apps, err)
	}
	return apps[0]
}

func TestArgoApplicationReadsItsOperation(t *testing.T) {
	obj := argoAppObj("shop", nil)
	obj["spec"].(map[string]any)["source"] = map[string]any{"repoURL": "https://github.com/o/r.git", "path": "apps/shop/testing", "targetRevision": "main"}
	st := obj["status"].(map[string]any)
	st["summary"] = map[string]any{"images": []any{"web:2", "db:16"}}
	st["operationState"] = map[string]any{
		"phase": "Running", "message": "Retrying attempt #3", "retryCount": int64(3), "startedAt": "2026-12-20T09:00:00Z",
		"operation": map[string]any{
			"sync":        map[string]any{"revision": "newrev"},
			"retry":       map[string]any{"limit": int64(10)},
			"initiatedBy": map[string]any{"username": "me@example.com"},
		},
		"syncResult": map[string]any{"revision": "oldrev", "resources": []any{
			map[string]any{"kind": "Job", "name": "pre-release-backup", "syncPhase": "Sync", "hookPhase": "Running"},
		}},
	}
	a := oneApp(t, obj)
	started := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	want := &ArgoOperation{Phase: "Running", Message: "Retrying attempt #3", Revision: "newrev", RetryCount: 3, RetryLimit: 10, User: "me@example.com", StartedAt: &started, BackingUp: true}
	if !reflect.DeepEqual(a.Operation, want) {
		t.Fatalf("operation = %+v, want %+v", a.Operation, want)
	}
	if a.Source == nil || a.Source.Path != "apps/shop/testing" || !reflect.DeepEqual(a.Images, []string{"web:2", "db:16"}) {
		t.Fatalf("source = %+v, images = %v", a.Source, a.Images)
	}
	if len(a.History) != 2 || a.History[0].Revision != "abcdef1234" {
		t.Fatalf("history = %+v, want newest first", a.History)
	}
}

func TestArgoOperationBacksUpWhileItsHookRuns(t *testing.T) {
	for _, tc := range []struct {
		name, kind, job, hookPhase string
		want                       bool
	}{
		{"backup hook running", "Job", BackupHookJob, "Running", true},
		{"backup hook done", "Job", BackupHookJob, "Succeeded", false},
		{"another hook running", "Job", "restore-hook", "Running", false},
		{"another kind of that name", "ServiceAccount", BackupHookJob, "Running", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			obj := argoAppObj("shop", nil)
			obj["status"].(map[string]any)["operationState"] = map[string]any{"phase": "Running", "syncResult": map[string]any{
				"revision": "done", "resources": []any{map[string]any{"kind": tc.kind, "name": tc.job, "syncPhase": "Sync", "hookPhase": tc.hookPhase}}}}
			if op := oneApp(t, obj).Operation; op == nil || op.BackingUp != tc.want || op.Revision != "done" {
				t.Fatalf("operation = %+v, want BackingUp %v at the synced revision", op, tc.want)
			}
		})
	}
}

func TestArgoApplicationWithSeveralSourcesUsesTheGitOne(t *testing.T) {
	obj := argoAppObj("immich-testing", nil)
	obj["spec"].(map[string]any)["sources"] = []any{
		map[string]any{"repoURL": "oci://ghcr.io/immich-app/immich-charts/immich", "path": "."},
		map[string]any{"repoURL": "https://github.com/o/r.git", "path": "apps/immich/testing"},
	}
	st := obj["status"].(map[string]any)
	st["history"] = []any{map[string]any{"id": int64(1), "revisions": []any{"0.13.4", "gitsha1"}, "deployedAt": "2026-11-20T10:00:00Z"}}
	st["operationState"] = map[string]any{"phase": "Succeeded", "operation": map[string]any{"sync": map[string]any{"revisions": []any{"0.13.4", "gitsha2"}}}}
	a := oneApp(t, obj)
	if a.Source == nil || a.Source.Path != "apps/immich/testing" {
		t.Fatalf("source = %+v, want the github.com one", a.Source)
	}
	if a.Operation.Revision != "gitsha2" || len(a.History) != 1 || a.History[0].Revision != "gitsha1" {
		t.Fatalf("operation = %+v, history = %+v, want the git revisions", a.Operation, a.History)
	}
}

func TestArgoApplicationThatNeverSynced(t *testing.T) {
	obj := argoAppObj("new", nil)
	obj["status"] = map[string]any{}
	if a := oneApp(t, obj); a.Operation != nil || len(a.History) != 0 {
		t.Fatalf("app = %+v, want no operation and no history", a)
	}
}
