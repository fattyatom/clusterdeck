package kube

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
)

func ownedPod(ns, name string, controlled bool) *corev1.Pod {
	p := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, UID: types.UID(name + "-uid")}}
	if controlled {
		p.OwnerReferences = []metav1.OwnerReference{{Kind: "ReplicaSet", Name: "web-1", UID: "rs-uid", Controller: ptr(true)}}
	}
	return p
}

func TestRestartPodDeletesAControlledPod(t *testing.T) {
	c, cs := newClient(t, nil, ownedPod("shop", "web-abc", true))
	ctx := context.Background()
	if err := c.RestartPod(ctx, "shop", "web-abc"); err != nil {
		t.Fatal(err)
	}
	if _, err := cs.CoreV1().Pods("shop").Get(ctx, "web-abc", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("pod should be gone, got %v", err)
	}
}

func TestRestartPodRefusesABarePod(t *testing.T) {
	c, cs := newClient(t, nil, ownedPod("shop", "debug", false))
	ctx := context.Background()
	if err := c.RestartPod(ctx, "shop", "debug"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("err = %v", err)
	}
	if _, err := cs.CoreV1().Pods("shop").Get(ctx, "debug", metav1.GetOptions{}); err != nil {
		t.Fatalf("bare pod must survive: %v", err)
	}
}

func TestActionsStayInsideActionNamespaces(t *testing.T) {
	c, cs := newClient(t, nil, ownedPod("shop", "web-abc", true), deployment("shop", "web", "shop", 1, 1))
	c.ActionNamespaces = []string{"shop-testing"}
	ctx := context.Background()
	if err := c.RestartPod(ctx, "shop", "web-abc"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("pod restart outside scope: %v", err)
	}
	if err := c.RestartWorkload(ctx, "shop", "deployment", "web"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("workload restart outside scope: %v", err)
	}
	if _, err := cs.CoreV1().Pods("shop").Get(ctx, "web-abc", metav1.GetOptions{}); err != nil {
		t.Fatalf("pod must survive: %v", err)
	}
}

func TestPodInfoReportsStartAndReason(t *testing.T) {
	p := ownedPod("shop", "web-abc", true)
	p.Status.StartTime = &metav1.Time{Time: now}
	p.Status.ContainerStatuses = []corev1.ContainerStatus{
		{Name: "app", RestartCount: 4, State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}},
	}
	info := podInfo(*p)
	if info.Started == nil || !info.Started.Equal(now) || info.Reason != "CrashLoopBackOff" || *info.Restarts != 4 {
		t.Fatalf("info = %+v", info)
	}
	p.DeletionTimestamp = &metav1.Time{Time: now}
	if info := podInfo(*p); info.Reason != "Terminating" {
		t.Fatalf("terminating pod reason = %q", info.Reason)
	}
}

func TestSyncArgoQueuesASyncOperation(t *testing.T) {
	app := argoAppObj("shop", map[string]any{"selfHeal": true})
	app["spec"].(map[string]any)["source"] = map[string]any{"targetRevision": "main"}
	c, _ := newClient(t, argoDyn(t, app))
	ctx := context.Background()
	out, err := c.SyncArgo(ctx, "argocd", "shop", "me@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if out != "sync of shop to main requested" {
		t.Fatalf("result = %q", out)
	}
	got, err := c.Dynamic.Resource(argoAppGVR).Namespace("argocd").Get(ctx, "shop", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	user, _, _ := unstructured.NestedString(got.Object, "operation", "initiatedBy", "username")
	if _, found, _ := unstructured.NestedMap(got.Object, "operation", "sync"); !found || user != "me@example.com" {
		t.Fatalf("operation = %v", got.Object["operation"])
	}
	if prune, found, _ := unstructured.NestedBool(got.Object, "operation", "sync", "prune"); found && prune {
		t.Fatal("a requested sync must not prune")
	}
	if got.GetAnnotations()["argocd.argoproj.io/refresh"] != "normal" {
		t.Fatalf("annotations = %v", got.GetAnnotations())
	}
	if _, err := c.SyncArgo(ctx, "argocd", "shop", "me@example.com"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a second sync while one is queued: %v", err)
	}
}

func TestSyncArgoRefusals(t *testing.T) {
	running := argoAppObj("running", nil)
	running["status"].(map[string]any)["operationState"] = map[string]any{"phase": "Running"}
	c, _ := newClient(t, argoDyn(t, argoAppObj("shop", nil), running))
	ctx := context.Background()
	if _, err := c.SyncArgo(ctx, "argocd", "running", "me"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("running sync: %v", err)
	}
	c.ActionNamespaces = []string{"shop-testing"}
	if _, err := c.SyncArgo(ctx, "argocd", "shop", "me"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("destination outside scope: %v", err)
	}
	if _, err := c.SyncArgo(ctx, "argocd", "missing", "me"); !apierrors.IsNotFound(err) {
		t.Fatalf("missing app: %v", err)
	}
	noArgo, _ := newClient(t, nil)
	if _, err := noArgo.SyncArgo(ctx, "argocd", "shop", "me"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("no dynamic client: %v", err)
	}
}

func TestBackupsRestoresAndRollbackStayInsideActionNamespaces(t *testing.T) {
	ctx := context.Background()
	newScoped := func(t *testing.T, scope ...string) (*Client, *fake.Clientset) {
		c, cs := newClient(t, nil,
			cronJob("shop", "db-backup", map[string]string{"clusterdeck.io/role": "backup"}),
			restoreTemplate("shop", "restore-db", restoreJob, true),
			rolloutDeployment(3, nil), rs(1, "web:1", 72*time.Hour), rs(2, "web:2", 48*time.Hour), rs(3, "web:3", time.Hour),
		)
		c.ActionNamespaces = scope
		return c, cs
	}
	actions := map[string]func(*Client) error{
		"run cronjob": func(c *Client) error { _, err := c.RunCronJob(ctx, "shop", "db-backup", "me"); return err },
		"run restore": func(c *Client) error {
			_, err := c.RunRestore(ctx, "shop", "restore-db", nil, "shop/restore-db", "me")
			return err
		},
		"rollback": func(c *Client) error { _, err := c.Rollback(ctx, "shop", "web", 0, "me"); return err },
	}
	for name, act := range actions {
		t.Run(name+" outside scope is refused and changes nothing", func(t *testing.T) {
			c, cs := newScoped(t, "shop-testing")
			if err := act(c); !errors.Is(err, ErrForbidden) {
				t.Fatalf("err = %v, want ErrForbidden", err)
			}
			if jobs, _ := cs.BatchV1().Jobs("").List(ctx, metav1.ListOptions{}); len(jobs.Items) != 0 {
				t.Fatalf("created %d jobs", len(jobs.Items))
			}
			if d, _ := cs.AppsV1().Deployments("shop").Get(ctx, "web", metav1.GetOptions{}); d.Spec.Template.Spec.Containers[0].Image != "web:3" {
				t.Fatalf("deployment changed to %s", d.Spec.Template.Spec.Containers[0].Image)
			}
		})
		t.Run(name+" inside scope runs", func(t *testing.T) {
			c, _ := newScoped(t, "shop-testing", "shop")
			if err := act(c); err != nil {
				t.Fatal(err)
			}
		})
		t.Run(name+" with no scope runs", func(t *testing.T) {
			c, _ := newScoped(t)
			if err := act(c); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRolloutsReportRollbackRefusedOutsideActionNamespaces(t *testing.T) {
	ctx := context.Background()
	c, _ := newClient(t, nil, rolloutDeployment(3, nil), rs(1, "web:1", 72*time.Hour), rs(2, "web:2", 48*time.Hour), rs(3, "web:3", time.Hour))
	c.ActionNamespaces = []string{"shop-testing"}
	r, err := c.Rollouts(ctx, "shop", "shop")
	if err != nil || len(r) != 1 {
		t.Fatalf("rollouts = %+v, %v", r, err)
	}
	if r[0].Rollback.Allowed || !strings.Contains(r[0].Rollback.Reason, "not enabled in namespace shop") {
		t.Fatalf("rollback outside scope must be refused with a reason: %+v", r[0].Rollback)
	}
	c.ActionNamespaces = []string{"shop"}
	if r, _ := c.Rollouts(ctx, "shop", "shop"); !r[0].Rollback.Allowed {
		t.Fatalf("rollback inside scope: %+v", r[0].Rollback)
	}
}
