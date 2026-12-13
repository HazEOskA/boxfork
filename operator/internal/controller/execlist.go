package controller

import (
	"context"
	"maps"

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
// other pod. The list is a ConfigMap, one key for each pod name, and the
// chart's ValidatingAdmissionPolicy reads it: the API server refuses an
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
	// the ConfigMap.
	Client client.Client
	// Reader reads the ConfigMap past the cache: the operator watches no
	// ConfigMap.
	Reader client.Reader
	// Namespace and Name are those of the ConfigMap.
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
	var cm corev1.ConfigMap
	err = l.Reader.Get(ctx, types.NamespacedName{Namespace: l.Namespace, Name: l.Name}, &cm)
	switch {
	case apierrors.IsNotFound(err):
		cm = corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Namespace: l.Namespace, Name: l.Name, Labels: map[string]string{
				"app.kubernetes.io/managed-by": "boxfork-operator",
			}},
			Data: want,
		}
		return ctrl.Result{}, client.IgnoreAlreadyExists(l.Client.Create(ctx, &cm))
	case err != nil:
		return ctrl.Result{}, err
	case maps.Equal(cm.Data, want):
		return ctrl.Result{}, nil
	}
	cm.Data = want
	return ctrl.Result{}, l.Client.Update(ctx, &cm)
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
