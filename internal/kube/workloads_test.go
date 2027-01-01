package kube

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func tracked(name, tracking string, ready int32) *appsv1.StatefulSet {
	two := int32(2)
	return &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "shop", Generation: 2, Annotations: map[string]string{AnnArgoTracking: tracking}},
		Spec:       appsv1.StatefulSetSpec{Replicas: &two},
		Status:     appsv1.StatefulSetStatus{ObservedGeneration: 2, UpdatedReplicas: 2, AvailableReplicas: ready},
	}
}

func TestArgoWorkloadsOfOneApplication(t *testing.T) {
	web := rolloutDeployment(2, map[string]string{AnnArgoTracking: "shop:apps/Deployment:shop/web"})
	other := deployment("shop", "other", "shop", 1, 1)
	other.Annotations = map[string]string{AnnArgoTracking: "shop-extras:apps/Deployment:shop/other"}
	labelled := deployment("shop", "labelled", "shop", 1, 1)
	labelled.Labels = map[string]string{LabelArgoInstance: "shop"}
	stale := tracked("stale", "shop:x", 2)
	stale.Status.ObservedGeneration = 1
	partial := tracked("partial", "shop:x", 2)
	partial.Status.UpdatedReplicas = 1
	c := &Client{Core: fake.NewSimpleClientset(web, rs(1, "web:1", 2), rs(2, "web:2", 1), crashingPod(2), other, labelled,
		tracked("db", "shop:apps/StatefulSet:shop/db", 2), tracked("queue", "shop:apps/StatefulSet:shop/queue", 1), stale, partial, tracked("loose", "", 2))}
	got, err := c.ArgoWorkloads(context.Background(), "shop", "shop")
	if err != nil {
		t.Fatal(err)
	}
	phases := map[string]string{}
	for _, w := range got {
		phases[w.Name] = w.Phase
		if w.Name == "deployment/web" && !reflect.DeepEqual(w.Problems, []string{"web-new-1: CrashLoopBackOff"}) {
			t.Errorf("problems = %v", w.Problems)
		}
	}
	want := map[string]string{"deployment/web": "failed", "deployment/labelled": "progressing", "statefulset/db": "complete", "statefulset/queue": "progressing", "statefulset/stale": "progressing", "statefulset/partial": "progressing"}
	if !reflect.DeepEqual(phases, want) {
		t.Fatalf("workloads = %v, want %v", phases, want)
	}
}

func TestArgoWorkloadsReportsAFailedRead(t *testing.T) {
	for _, resource := range []string{"deployments", "replicasets", "pods", "statefulsets", "cronjobs"} {
		cs := fake.NewSimpleClientset()
		cs.PrependReactor("list", resource, func(k8stesting.Action) (bool, runtime.Object, error) { return true, nil, errors.New("no") })
		if _, err := (&Client{Core: cs}).ArgoWorkloads(context.Background(), "shop", "shop"); err == nil {
			t.Errorf("%s: a failed read must not look like an app without workloads", resource)
		}
	}
}

func TestArgoWorkloadsSaysWhichWantNoPods(t *testing.T) {
	off := deployment("shop", "off", "shop", 0, 0)
	off.Labels = map[string]string{LabelArgoInstance: "shop"}
	on := deployment("shop", "on", "shop", 1, 1)
	on.Labels = map[string]string{LabelArgoInstance: "shop"}
	yes, no := true, false
	cron := func(name, tracking string, suspend *bool) *batchv1.CronJob {
		return &batchv1.CronJob{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "shop", Annotations: map[string]string{AnnArgoTracking: tracking}}, Spec: batchv1.CronJobSpec{Suspend: suspend}}
	}
	db, zero := tracked("db", "shop:x", 0), int32(0)
	db.Spec.Replicas = &zero
	c := &Client{Core: fake.NewSimpleClientset(off, on, db, tracked("queue", "shop:x", 2), cron("backup", "shop:x", &yes), cron("report", "shop:x", &no), cron("clean", "shop:x", nil), cron("other", "blog:x", &yes))}
	got, err := c.ArgoWorkloads(context.Background(), "shop", "shop")
	if err != nil {
		t.Fatal(err)
	}
	idle := map[string]bool{}
	for _, w := range got {
		idle[w.Name] = w.Idle
		if strings.HasPrefix(w.Name, "cronjob/") && w.Phase != "complete" {
			t.Errorf("%s is %s: a CronJob has no rollout to wait for", w.Name, w.Phase)
		}
	}
	want := map[string]bool{"deployment/off": true, "deployment/on": false, "statefulset/db": true, "statefulset/queue": false,
		"cronjob/backup": true, "cronjob/report": false, "cronjob/clean": false}
	if !reflect.DeepEqual(idle, want) {
		t.Fatalf("idle = %v, want %v", idle, want)
	}
}

func TestAnApplicationNamesTheKindsItManages(t *testing.T) {
	res := func(group, kind string) any { return map[string]any{"group": group, "kind": kind, "name": "x"} }
	a := describeApplication(unstructured.Unstructured{Object: map[string]any{"status": map[string]any{"resources": []any{
		res("rbac.authorization.k8s.io", "Role"), map[string]any{"kind": "ConfigMap"}, res("rbac.authorization.k8s.io", "Role"),
	}}}})
	if want := []string{"/ConfigMap", "rbac.authorization.k8s.io/Role"}; !reflect.DeepEqual(a.Kinds, want) {
		t.Fatalf("kinds = %q, want %q", a.Kinds, want)
	}
	a = describeApplication(unstructured.Unstructured{Object: map[string]any{"status": map[string]any{"resources": []any{
		res("apps", "Deployment"), res("apps", "Deployment"), res("apps", "StatefulSet"), res("batch", "CronJob"),
		res("apps", "DaemonSet"), res("batch", "Job"), res("example.com", "Deployment"), map[string]any{"kind": "Service"},
	}}}})
	if a.Workloads != 4 {
		t.Errorf("%d workloads, want the 4 that ArgoWorkloads can read", a.Workloads)
	}
	if a := describeApplication(unstructured.Unstructured{Object: map[string]any{}}); a.Kinds != nil || a.Workloads != 0 {
		t.Fatalf("kinds = %q of an application that lists none", a.Kinds)
	}
}
