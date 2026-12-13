package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// SandboxPodSet is the set of the pods of the sandboxes of one release: the
// pods that the API service may run a process in. The operator writes it,
// and the chart's ValidatingAdmissionPolicy reads it as its parameter.
//
// It is a resource of its own and not a ConfigMap. The API server watches
// the parameter of a policy, and for a ConfigMap it uses its shared
// informer of ConfigMaps: once a policy with that parameter is deleted, the
// API server stops that informer, and a policy made again sees a list that
// never changes until the API server restarts. A parameter of a resource of
// its own gets an informer of its own each time.
//
// +kubebuilder:object:root=true
// +kubebuilder:resource:categories=boxfork
type SandboxPodSet struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec SandboxPodSetSpec `json:"spec"`
}

// The bounds of a SandboxPodSet. The API server refuses an object of more
// than MaxSandboxPods keys, the bound of the CRD, and etcd one of more than
// 1.5 MiB; MaxSandboxPodBytes keeps the names under the second with room to
// spare. The operator puts no more pods on the list than both allow, and
// says how many it left out in the annotation PodsLeftOut.
const (
	MaxSandboxPods     = 20000
	MaxSandboxPodBytes = 1 << 20
	PodsLeftOut        = "boxfork.dev/pods-left-out"
)

// SandboxPodSetSpec holds the names of the pods.
type SandboxPodSetSpec struct {
	// Pods has one key for each pod of a sandbox, with an empty value: the
	// policy looks a name up as a key.
	//
	// +optional
	// +kubebuilder:validation:MaxProperties=20000
	Pods map[string]string `json:"pods,omitempty"`
}

// SandboxPodSetList is a list of SandboxPodSets.
//
// +kubebuilder:object:root=true
type SandboxPodSetList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []SandboxPodSet `json:"items"`
}

func init() {
	SchemeBuilder.Register(&SandboxPodSet{}, &SandboxPodSetList{})
}
