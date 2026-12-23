package rollback

import (
	"bytes"
	"os"
	"strings"
	"testing"

	admissionv1 "k8s.io/api/admissionregistration/v1"
	appsv1 "k8s.io/api/apps/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"

	"github.com/fattyatom/clusterdeck/internal/config"
)

func TestTheExampleRunsWithTheLeastAccess(t *testing.T) {
	raw, err := os.ReadFile("../../examples/rollback-service.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var deployment appsv1.Deployment
	var policy networkingv1.NetworkPolicy
	var fence admissionv1.ValidatingAdmissionPolicy
	var fenced admissionv1.ValidatingAdmissionPolicyBinding
	granted := []string{}
	for _, doc := range bytes.Split(raw, []byte("\n---\n")) {
		var kind metav1.TypeMeta
		if err := yaml.Unmarshal(doc, &kind); err != nil {
			t.Fatal(err)
		}
		switch kind.Kind {
		case "Deployment":
			err = yaml.UnmarshalStrict(doc, &deployment)
		case "NetworkPolicy":
			err = yaml.UnmarshalStrict(doc, &policy)
		case "ValidatingAdmissionPolicy":
			err = yaml.UnmarshalStrict(doc, &fence)
		case "ValidatingAdmissionPolicyBinding":
			err = yaml.UnmarshalStrict(doc, &fenced)
		case "Role", "ClusterRole":
			var role rbacv1.ClusterRole
			err = yaml.UnmarshalStrict(doc, &role)
			for _, r := range role.Rules {
				granted = append(granted, kind.Kind+" "+role.Namespace+": "+strings.Join(r.Verbs, ",")+" "+strings.Join(r.Resources, ","))
			}
		}
		if err != nil {
			t.Fatalf("%s: %v", kind.Kind, err)
		}
	}
	if got, want := strings.Join(granted, "; "), "ClusterRole : create tokenreviews; Role argocd: get applications"; got != want {
		t.Errorf("granted %q, want %q", got, want)
	}
	if deployment.Spec.Replicas == nil || *deployment.Spec.Replicas != 1 || deployment.Spec.Strategy.Type != appsv1.RecreateDeploymentStrategyType {
		t.Errorf("replicas %v, %v: two would each count their own limits", deployment.Spec.Replicas, deployment.Spec.Strategy.Type)
	}
	if len(policy.Spec.Ingress) != 1 || len(policy.Spec.Ingress[0].From) != 1 || policy.Spec.Ingress[0].From[0].PodSelector == nil || len(policy.Spec.PolicyTypes) != 2 {
		t.Errorf("network policy = %+v, want clusterdeck's pods alone let in", policy.Spec)
	}
	container := deployment.Spec.Template.Spec.Containers[0]
	if len(container.Command) != 1 || container.Command[0] != "/clusterdeck-rollback" {
		t.Errorf("command = %v", container.Command)
	}
	env := map[string]string{}
	for _, e := range container.Env {
		env[e.Name] = e.Value
		if e.ValueFrom != nil {
			env[e.Name] = "from a Secret"
		}
	}
	if _, err := config.RollbackServiceFromEnv(func(k string) string { return env[k] }); err != nil {
		t.Errorf("the service would not start: %v", err)
	}
	if c := fence.Spec.MatchConditions; len(c) != 1 || !strings.Contains(c[0].Expression, "'"+env["ROLLBACK_CALLER"]+"'") {
		t.Errorf("the policy on Applications is for %+v, want the caller %s", c, env["ROLLBACK_CALLER"])
	}
	if fenced.Spec.PolicyName != fence.Name || len(fenced.Spec.ValidationActions) != 1 || fenced.Spec.ValidationActions[0] != admissionv1.Deny {
		t.Errorf("binding = %+v, want it to enforce %s", fenced.Spec, fence.Name)
	}
	for _, field := range []string{"object.spec == oldObject.spec", "object.status == oldObject.status", "object.operation.sync"} {
		if !strings.Contains(string(raw), field) {
			t.Errorf("the policy does not fence %s", field)
		}
	}
}
