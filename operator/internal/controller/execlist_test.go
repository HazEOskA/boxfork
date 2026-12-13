package controller

import (
	"context"
	"fmt"
	"slices"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"boxfork/operator/api/v1alpha1"
)

const execList = "bf-sandbox-pods"

// podOf is a pod that the object with this kind, name and UID controls.
func podOf(name, kind, owner, uid string) *corev1.Pod {
	yes := true
	return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, OwnerReferences: []metav1.OwnerReference{{
		APIVersion: v1alpha1.GroupVersion.String(), Kind: kind, Name: owner, UID: types.UID(uid), Controller: &yes,
	}}}}
}

func sandboxWith(name, uid string, labels map[string]string) *v1alpha1.Sandbox {
	return &v1alpha1.Sandbox{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, UID: types.UID(uid), Labels: labels}}
}

func listed(t *testing.T, c client.Client) []string {
	t.Helper()
	var set v1alpha1.SandboxPodSet
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: ns, Name: execList}, &set); err != nil {
		t.Fatal(err)
	}
	var names []string
	for k := range set.Spec.Pods {
		names = append(names, k)
	}
	slices.Sort(names)
	return names
}

// The list holds the pods that the operator made for the Sandboxes of its
// release, and no other pod of the namespace: not the pods of the chart,
// not a pod whose owner reference names a Sandbox that does not exist, and
// not the pods of another release's Sandboxes. The API server permits the
// API service an exec only into the pods of this list.
func TestTheExecListHoldsTheSandboxPodsAndNothingElse(t *testing.T) {
	yes := true
	notASandbox := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "bf-operator-7d9f8b6c5d-x2k4p", Namespace: ns, OwnerReferences: []metav1.OwnerReference{{
		APIVersion: "apps/v1", Kind: "ReplicaSet", Name: "bf-operator-7d9f8b6c5d", UID: "uid-rs", Controller: &yes,
	}}}}
	c := fake.NewClientBuilder().WithScheme(newScheme(t)).WithObjects(
		sandboxWith("boxfork-sbx-aaaa-1234abcd", "uid-1", map[string]string{v1alpha1.LabelRelease: "bf"}),
		sandboxWith("by-kubectl", "uid-2", nil),
		sandboxWith("moved", "uid-3", nil),
		sandboxWith("of-another-release", "uid-4", map[string]string{v1alpha1.LabelRelease: "other"}),
		podOf("boxfork-sbx-aaaa-1234abcd", "Sandbox", "boxfork-sbx-aaaa-1234abcd", "uid-1"),
		podOf("by-kubectl", "Sandbox", "by-kubectl", "uid-2"),
		// The next pod of a move, under the same Sandbox.
		podOf("moved-m1", "Sandbox", "moved", "uid-3"),
		podOf("of-another-release", "Sandbox", "of-another-release", "uid-4"),
		// An owner reference that names a Sandbox by a UID it does not have.
		podOf("bf-api-5c6d7e8f9a-k2m4p", "Sandbox", "by-kubectl", "uid-forged"),
		// An owner reference that names a Sandbox that is not there.
		podOf("gone", "Sandbox", "gone", "uid-9"),
		notASandbox,
		&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "bf-registry-6b7c8d9e0f-q5r6s", Namespace: ns}},
	).Build()
	l := &ExecList{Client: c, Reader: c, Namespace: ns, Name: execList, Release: "bf"}
	if _, err := l.Reconcile(context.Background(), ctrl.Request{}); err != nil {
		t.Fatal(err)
	}
	want := []string{"boxfork-sbx-aaaa-1234abcd", "by-kubectl", "moved-m1"}
	if got := listed(t, c); !slices.Equal(got, want) {
		t.Fatalf("the list holds %q, want %q", got, want)
	}

	// A second run with no change writes nothing.
	var before v1alpha1.SandboxPodSet
	c.Get(context.Background(), types.NamespacedName{Namespace: ns, Name: execList}, &before)
	if _, err := l.Reconcile(context.Background(), ctrl.Request{}); err != nil {
		t.Fatal(err)
	}
	var after v1alpha1.SandboxPodSet
	c.Get(context.Background(), types.NamespacedName{Namespace: ns, Name: execList}, &after)
	if after.ResourceVersion != before.ResourceVersion {
		t.Fatal("a run with no change wrote the list")
	}

	// A Sandbox that goes takes its pod off the list, and a new one puts
	// its pod on it.
	if err := c.Delete(context.Background(), sandboxWith("by-kubectl", "uid-2", nil)); err != nil {
		t.Fatal(err)
	}
	c.Create(context.Background(), sandboxWith("new", "uid-5", nil))
	c.Create(context.Background(), podOf("new", "Sandbox", "new", "uid-5"))
	if _, err := l.Reconcile(context.Background(), ctrl.Request{}); err != nil {
		t.Fatal(err)
	}
	want = []string{"boxfork-sbx-aaaa-1234abcd", "moved-m1", "new"}
	if got := listed(t, c); !slices.Equal(got, want) {
		t.Fatalf("the list holds %q, want %q", got, want)
	}
}

// The list holds no more pods than a SandboxPodSet can: the API server
// refuses one of more keys than its bound, and etcd one of more bytes.
// A pod that is gone leaves a full list all the same, and only then does a
// new pod take its place. The list says how many pods it left out.
func TestTheExecListStaysInItsBoundsAndAlwaysLosesItsOldNames(t *testing.T) {
	now := map[string]string{}
	want := map[string]string{}
	for i := range v1alpha1.MaxSandboxPods {
		name := fmt.Sprintf("boxfork-sbx-%06d", i)
		now[name] = ""
		want[name] = ""
	}
	delete(want, "boxfork-sbx-000007")
	want["boxfork-sbx-new-a"] = ""
	want["boxfork-sbx-new-b"] = ""
	pods, left := bounded(now, want)
	if _, ok := pods["boxfork-sbx-000007"]; ok {
		t.Fatal("a pod that is gone stayed on a full list")
	}
	if len(pods) != v1alpha1.MaxSandboxPods || left != 1 {
		t.Fatalf("the list holds %d pods and left %d out, want %d and 1", len(pods), left, v1alpha1.MaxSandboxPods)
	}
	if _, ok := pods["boxfork-sbx-new-a"]; !ok {
		t.Fatal("the place of the pod that is gone went to no new pod")
	}

	// Long names reach the bound of bytes first.
	long := map[string]string{}
	for i := range 6000 {
		long[fmt.Sprintf("%0200d", i)] = ""
	}
	pods, left = bounded(nil, long)
	size := 0
	for name := range pods {
		size += podBytes(name)
	}
	if size > v1alpha1.MaxSandboxPodBytes || left == 0 || len(pods)+left != len(long) {
		t.Fatalf("%d long names take %d bytes with %d left out, want at most %d bytes", len(pods), size, left, v1alpha1.MaxSandboxPodBytes)
	}
}

// The list says on itself how many pods it left out, so that the API
// service gives a refusal of a limit for their sandboxes, and it takes the
// mark away once it leaves none out.
func TestTheExecListSaysHowManyPodsItLeftOut(t *testing.T) {
	c := fake.NewClientBuilder().WithScheme(newScheme(t)).WithObjects(
		sandboxWith("a", "uid-1", nil),
		podOf("a", "Sandbox", "a", "uid-1"),
		&v1alpha1.SandboxPodSet{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: execList,
			Annotations: map[string]string{v1alpha1.PodsLeftOut: "3"}}},
	).Build()
	l := &ExecList{Client: c, Reader: c, Namespace: ns, Name: execList, Release: "bf"}
	if _, err := l.Reconcile(context.Background(), ctrl.Request{}); err != nil {
		t.Fatal(err)
	}
	var set v1alpha1.SandboxPodSet
	c.Get(context.Background(), types.NamespacedName{Namespace: ns, Name: execList}, &set)
	if _, ok := set.Annotations[v1alpha1.PodsLeftOut]; ok || !slices.Equal(listed(t, c), []string{"a"}) {
		t.Fatalf("the list is %q with the annotations %v, want the pod and no mark", listed(t, c), set.Annotations)
	}
	setLeftOut(&set, 2)
	if set.Annotations[v1alpha1.PodsLeftOut] != "2" {
		t.Fatalf("the mark is %v, want 2", set.Annotations)
	}
}
