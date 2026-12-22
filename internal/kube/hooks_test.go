package kube

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func hookJob(cond batchv1.JobConditionType) *batchv1.Job {
	j := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: BackupHookJob, Namespace: "shop", UID: "new", CreationTimestamp: metav1.NewTime(now)}}
	if cond != "" {
		j.Status.Conditions = []batchv1.JobCondition{{Type: cond, Status: corev1.ConditionTrue}}
	}
	return j
}

func hookPod(name string, owner types.UID, age time.Duration) *corev1.Pod {
	return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "shop", CreationTimestamp: metav1.NewTime(now.Add(-age)),
		OwnerReferences: []metav1.OwnerReference{{Kind: "Job", Name: BackupHookJob, UID: owner}}}}
}

func TestHookRunReadsTheLatestPodOfThisJob(t *testing.T) {
	cs := fake.NewSimpleClientset(hookJob(batchv1.JobComplete), hookPod("a-previous-run", "old", 0), hookPod("b-retry", "new", time.Minute), hookPod("c-first", "new", time.Hour))
	var asked []string
	cs.PrependReactor("get", "pods", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if a.GetSubresource() != "log" {
			return false, nil, nil
		}
		asked = append(asked, a.GetNamespace())
		return true, &runtime.Unknown{Raw: []byte("one\n\ntwo\n")}, nil
	})
	got, err := (&Client{Core: cs}).HookRun(context.Background(), "shop", BackupHookJob)
	want := &HookRun{Created: now, Done: true, Lines: []string{"one", "two"}}
	if err != nil || !got.Created.Equal(now) {
		t.Fatalf("run = %+v, %v", got, err)
	}
	got.Created = now
	if !reflect.DeepEqual(got, want) || len(asked) != 1 {
		t.Fatalf("run = %+v, want %+v", got, want)
	}
}

func TestHookRunStates(t *testing.T) {
	for _, tc := range []struct {
		name         string
		objects      []runtime.Object
		found        bool
		done, failed bool
	}{
		{"no hook", nil, false, false, false},
		{"still running", []runtime.Object{hookJob(""), hookPod("p", "new", 0)}, true, false, false},
		{"failed", []runtime.Object{hookJob(batchv1.JobFailed), hookPod("p", "new", 0)}, true, true, true},
		{"its pod is gone", []runtime.Object{hookJob(batchv1.JobComplete)}, true, true, false},
	} {
		cs := fake.NewSimpleClientset(tc.objects...)
		got, err := (&Client{Core: cs}).HookRun(context.Background(), "shop", BackupHookJob)
		if err != nil || (got != nil) != tc.found {
			t.Errorf("%s: %+v, %v", tc.name, got, err)
			continue
		}
		if got != nil && (got.Done != tc.done || got.Failed != tc.failed) {
			t.Errorf("%s: %+v", tc.name, got)
		}
		for _, a := range cs.Actions() {
			if a.GetSubresource() == "log" {
				t.Errorf("%s: read a log", tc.name)
			}
		}
	}
}

func TestHookRunReportsFailedReads(t *testing.T) {
	for _, tc := range []struct{ verb, resource string }{{"get", "jobs"}, {"list", "pods"}, {"get", "pods"}} {
		cs := fake.NewSimpleClientset(hookJob(batchv1.JobComplete), hookPod("p", "new", 0))
		cs.PrependReactor(tc.verb, tc.resource, func(k8stesting.Action) (bool, runtime.Object, error) { return true, nil, errors.New("no") })
		if _, err := (&Client{Core: cs}).HookRun(context.Background(), "shop", BackupHookJob); err == nil {
			t.Errorf("%s %s: a failed read must not look like an app without a backup", tc.verb, tc.resource)
		}
	}
}

func TestLatestPodOf(t *testing.T) {
	pods := []corev1.Pod{*hookPod("other-job", "old", 0), *hookPod("first", "new", time.Hour), *hookPod("retry", "new", time.Minute), {}}
	if got := latestPodOf("new", pods); got != "retry" {
		t.Fatalf("got %q", got)
	}
}

func TestCheckActions(t *testing.T) {
	c := &Client{ActionNamespaces: []string{"shop"}}
	if err := c.CheckActions("shop"); err != nil {
		t.Fatal(err)
	}
	if err := c.CheckActions("other"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("err = %v", err)
	}
	if err := c.CheckActions(""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("an application without a namespace: %v", err)
	}
}
