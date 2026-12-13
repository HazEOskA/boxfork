package controller

import (
	"context"
	"maps"
	"slices"
	"strconv"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"boxfork/operator/api/v1alpha1"
)

// ExecList keeps the list of the pods that the API service may run a
// process in: the pods that this operator made for Sandbox objects, and no
// other pod. The list is a SandboxPodSet, one key for each pod name, and
// the chart's ValidatingAdmissionPolicy reads it: the API server refuses an
// exec of the API service's account into a pod whose name is not a key.
//
// The right of the API service on pods/exec is a right on every pod of the
// namespace, because a role of Kubernetes cannot select pods by a label.
// The policy holds it to the sandboxes. The list is written by the operator
// and not by the API service, so an API service that is taken over cannot
// add a pod to it; and the operator makes the pods, so it knows which pods
// are sandboxes. A pod is on the list when a Sandbox of this release that
// still exists, with the UID of its owner reference, controls it.
type ExecList struct {
	// Client reads pods and Sandboxes from the operator's cache, and writes
	// the SandboxPodSet.
	Client client.Client
	// Reader reads the SandboxPodSet past the cache: the operator watches
	// none, and has no right to.
	Reader client.Reader
	// Namespace and Name are those of the SandboxPodSet.
	Namespace, Name string
	// Release is the release of the chart, as for SandboxReconciler: the
	// pods of another release's Sandboxes are not on this list.
	Release string
}

// SetupWithManager reconciles the list once for each change of a pod or of
// a Sandbox. All changes go to one key, so one reconcile at a time writes
// the list, and a burst of changes becomes one write.
func (l *ExecList) SetupWithManager(mgr ctrl.Manager) error {
	one := handler.EnqueueRequestsFromMapFunc(func(context.Context, client.Object) []reconcile.Request {
		return []reconcile.Request{{NamespacedName: types.NamespacedName{Namespace: l.Namespace, Name: l.Name}}}
	})
	return ctrl.NewControllerManagedBy(mgr).
		Named("exec-list").
		Watches(&corev1.Pod{}, one).
		Watches(&v1alpha1.Sandbox{}, one).
		WithOptions(controller.Options{MaxConcurrentReconciles: 1}).
		Complete(l)
}

// Reconcile writes the list as the pods are now. Running it again with no
// change writes nothing.
func (l *ExecList) Reconcile(ctx context.Context, _ ctrl.Request) (ctrl.Result, error) {
	want, err := l.sandboxPods(ctx)
	if err != nil {
		return ctrl.Result{}, err
	}
	var set v1alpha1.SandboxPodSet
	err = l.Reader.Get(ctx, types.NamespacedName{Namespace: l.Namespace, Name: l.Name}, &set)
	switch {
	case apierrors.IsNotFound(err):
		set = v1alpha1.SandboxPodSet{
			ObjectMeta: metav1.ObjectMeta{Namespace: l.Namespace, Name: l.Name, Labels: map[string]string{
				"app.kubernetes.io/managed-by": "boxfork-operator",
			}},
		}
		pods, left := bounded(nil, want)
		set.Spec.Pods = pods
		setLeftOut(&set, left)
		return ctrl.Result{}, client.IgnoreAlreadyExists(l.Client.Create(ctx, &set))
	case err != nil:
		return ctrl.Result{}, err
	}
	pods, left := bounded(set.Spec.Pods, want)
	before := set.Annotations[v1alpha1.PodsLeftOut]
	setLeftOut(&set, left)
	if maps.Equal(set.Spec.Pods, pods) && set.Annotations[v1alpha1.PodsLeftOut] == before {
		return ctrl.Result{}, nil
	}
	set.Spec.Pods = pods
	return ctrl.Result{}, l.Client.Update(ctx, &set)
}

// bounded is the list to write: each pod of want that is on the list now,
// and the other pods of want, in the order of their names, for as long as
// the bounds of a SandboxPodSet allow. It gives how many pods of want it
// left out. A pod that is gone leaves the list whatever the size of it: a
// list at its bound must still lose its old names, or the policy would let
// the API service into a pod of that name that is not a sandbox.
func bounded(now, want map[string]string) (map[string]string, int) {
	pods := map[string]string{}
	size := 0
	for name := range want {
		if _, ok := now[name]; ok {
			pods[name] = ""
			size += podBytes(name)
		}
	}
	var added []string
	for name := range want {
		if _, ok := pods[name]; !ok {
			added = append(added, name)
		}
	}
	slices.Sort(added)
	left := 0
	for _, name := range added {
		if len(pods) >= v1alpha1.MaxSandboxPods || size+podBytes(name) > v1alpha1.MaxSandboxPodBytes {
			left++
			continue
		}
		pods[name] = ""
		size += podBytes(name)
	}
	return pods, left
}

// podBytes is what one name takes in the object: the name, its quotes, its
// colon and comma, and its empty value.
func podBytes(name string) int { return len(name) + 6 }

// setLeftOut writes how many pods the list left out, or takes the
// annotation away where it left none out.
func setLeftOut(set *v1alpha1.SandboxPodSet, left int) {
	if left == 0 {
		delete(set.Annotations, v1alpha1.PodsLeftOut)
		return
	}
	if set.Annotations == nil {
		set.Annotations = map[string]string{}
	}
	set.Annotations[v1alpha1.PodsLeftOut] = strconv.Itoa(left)
}

// sandboxPods gives the name of each pod that a Sandbox of this release
// controls, as keys with empty values.
func (l *ExecList) sandboxPods(ctx context.Context) (map[string]string, error) {
	var sandboxes v1alpha1.SandboxList
	if err := l.Client.List(ctx, &sandboxes, client.InNamespace(l.Namespace)); err != nil {
		return nil, err
	}
	ours := map[types.UID]string{}
	for _, sb := range sandboxes.Items {
		if rel, ok := sb.Labels[v1alpha1.LabelRelease]; ok && l.Release != "" && rel != l.Release {
			continue
		}
		ours[sb.UID] = sb.Name
	}
	var pods corev1.PodList
	if err := l.Client.List(ctx, &pods, client.InNamespace(l.Namespace)); err != nil {
		return nil, err
	}
	want := map[string]string{}
	for _, p := range pods.Items {
		owner := metav1.GetControllerOf(&p)
		if owner == nil || owner.APIVersion != v1alpha1.GroupVersion.String() || owner.Kind != "Sandbox" {
			continue
		}
		if name, ok := ours[owner.UID]; ok && name == owner.Name {
			want[p.Name] = ""
		}
	}
	return want, nil
}
