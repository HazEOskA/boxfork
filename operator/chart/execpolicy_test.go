package chart

import (
	"slices"
	"strings"
	"testing"

	admissionv1 "k8s.io/api/admissionregistration/v1"
)

const execPolicy = namespace + "-" + release + "-exec"

// The chart holds the API service's right to run a process to the pods of
// the release's sandboxes. The policy matches each exec of the API
// service's account, in each namespace, and permits only one into a pod
// whose name is in the SandboxPodSet that the operator keeps; a missing
// one refuses. Only the operator can write it, and only that one.
func TestTheExecPolicyHoldsTheAPIServiceToTheSandboxPods(t *testing.T) {
	for _, r := range renderers() {
		t.Run(r.name, func(t *testing.T) {
			objs := r.render(t, "")
			var p admissionv1.ValidatingAdmissionPolicy
			if !find(t, objs, "ValidatingAdmissionPolicy", execPolicy, &p) {
				t.Fatal("no policy for the exec of the API service")
			}
			if p.Spec.FailurePolicy == nil || *p.Spec.FailurePolicy != admissionv1.Fail {
				t.Errorf("failure policy %v: a policy that cannot be read must refuse", p.Spec.FailurePolicy)
			}
			// Not a ConfigMap: the API server stops its shared informer of
			// ConfigMaps when such a policy is deleted, and a policy made
			// again then reads a list that never changes.
			if p.Spec.ParamKind == nil || p.Spec.ParamKind.Kind != "SandboxPodSet" || p.Spec.ParamKind.APIVersion != "boxfork.dev/v1alpha1" {
				t.Errorf("the policy reads %+v, want a SandboxPodSet", p.Spec.ParamKind)
			}
			matched := p.Spec.MatchConstraints.ResourceRules
			if len(matched) != 1 || !slices.Equal(matched[0].Resources, []string{"pods/exec"}) || !slices.Equal(matched[0].Operations, []admissionv1.OperationType{admissionv1.Connect}) {
				t.Errorf("the policy matches %+v, want the CONNECT of pods/exec", matched)
			}
			if len(p.Spec.MatchConditions) != 1 || p.Spec.MatchConditions[0].Expression != `request.userInfo.username == "system:serviceaccount:`+namespace+`:`+release+`-api"` {
				t.Errorf("the policy holds %+v, want the account of the API service alone", p.Spec.MatchConditions)
			}
			if len(p.Spec.Validations) != 1 || p.Spec.Validations[0].Expression != `request.namespace == "`+namespace+`" && has(params.spec.pods) && request.name in params.spec.pods` {
				t.Errorf("the policy permits %+v, want only the names of the list, in the namespace of the release", p.Spec.Validations)
			}

			var b admissionv1.ValidatingAdmissionPolicyBinding
			if !find(t, objs, "ValidatingAdmissionPolicyBinding", execPolicy, &b) {
				t.Fatal("no binding of the policy")
			}
			ref := b.Spec.ParamRef
			if b.Spec.PolicyName != execPolicy || !slices.Equal(b.Spec.ValidationActions, []admissionv1.ValidationAction{admissionv1.Deny}) ||
				ref == nil || ref.Name != release+"-sandbox-pods" || ref.Namespace != namespace ||
				ref.ParameterNotFoundAction == nil || *ref.ParameterNotFoundAction != admissionv1.DenyAction {
				t.Errorf("binding %+v, want a refusal with the list %s-sandbox-pods, and a refusal without it", b.Spec, release)
			}

			if a := args(objs, release+"-operator"); !slices.Contains(a, "--exec-allow-list="+release+"-sandbox-pods") {
				t.Errorf("the operator keeps no list: %v", a)
			}
			got := rules(t, objs, release+"-operator")
			for _, want := range []string{"boxfork.dev/sandboxpodsets:create", "boxfork.dev/sandboxpodsets:get,update" + release + "-sandbox-pods"} {
				if !slices.Contains(got, want) {
					t.Errorf("the operator's rights %v lack %s", got, want)
				}
			}
			// The API service reads the list to say why the policy refuses
			// it, and it can change nothing of it: an API service that is
			// taken over must not put a pod on it.
			for _, rule := range rules(t, objs, release+"-api") {
				if strings.Contains(rule, "sandboxpodsets") && rule != "boxfork.dev/sandboxpodsets:get"+release+"-sandbox-pods" {
					t.Errorf("the API service can write the list: %s", rule)
				}
			}
			if a := args(objs, release+"-api"); !slices.Contains(a, "--exec-allow-list="+release+"-sandbox-pods") {
				t.Errorf("the API service does not know the list: %v", a)
			}
		})
	}
}

// On a cluster without the policy API, before 1.30, the chart does not
// install, and says which value turns the policy off and what is lost then.
// With that value, there is no policy, no list and no right on SandboxPodSets.
func TestTheExecPolicyNeedsItsAPIOrAnExplicitNo(t *testing.T) {
	_, err := renderGoIn(t, "", map[string]map[string]any{"KubeVersion": {"Version": "v1.29.9"}})
	if err == nil || !strings.Contains(err.Error(), "execPolicy.enabled=false") || !strings.Contains(err.Error(), "operator") || !strings.Contains(err.Error(), "v1.29.9") {
		t.Fatalf("a cluster without the policy API gave %v", err)
	}
	if _, err := renderGoIn(t, "", map[string]map[string]any{"KubeVersion": {"Version": "v1.30.0"}}); err != nil {
		t.Fatalf("a cluster of 1.30: %v", err)
	}
	if _, err := renderGoIn(t, "execPolicy: {enabled: false}", map[string]map[string]any{"KubeVersion": {"Version": "v1.29.9"}}); err != nil {
		t.Fatalf("execPolicy.enabled=false on a cluster of 1.29: %v", err)
	}
	for _, r := range renderers() {
		t.Run(r.name, func(t *testing.T) {
			objs := r.render(t, "execPolicy: {enabled: false}")
			var p admissionv1.ValidatingAdmissionPolicy
			if find(t, objs, "ValidatingAdmissionPolicy", execPolicy, &p) {
				t.Error("a policy with execPolicy.enabled=false")
			}
			for _, a := range args(objs, release+"-operator") {
				if strings.HasPrefix(a, "--exec-allow-list") {
					t.Errorf("argument %s", a)
				}
			}
			for _, rule := range rules(t, objs, release+"-operator") {
				if strings.Contains(rule, "sandboxpodsets") {
					t.Errorf("the operator keeps a right on SandboxPodSets: %s", rule)
				}
			}
		})
	}
}
