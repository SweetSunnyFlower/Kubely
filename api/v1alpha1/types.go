// Package v1alpha1 contains the kubely.io/v1alpha1 API types reconciled by kubely-operator.
// +kubebuilder:object:generate=true
// +groupName=kubely.io
package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

var (
	GroupVersion  = schema.GroupVersion{Group: "kubely.io", Version: "v1alpha1"}
	SchemeBuilder = runtime.NewSchemeBuilder(func(s *runtime.Scheme) error {
		s.AddKnownTypes(GroupVersion, &Application{}, &ApplicationList{})
		metav1.AddToGroupVersion(s, GroupVersion)
		return nil
	})
	AddToScheme = SchemeBuilder.AddToScheme
)

// ApplicationSpec is the desired state of one app in one environment (namespace).
// The platform rewrites it on every release; the operator turns it into
// Deployment/Service/Ingress.
type ApplicationSpec struct {
	Image    string `json:"image"`
	Replicas *int32 `json:"replicas,omitempty"`
	// Port is the container port. 0 means no Service/Ingress is created.
	Port      int32                       `json:"port,omitempty"`
	Env       []corev1.EnvVar             `json:"env,omitempty"`
	Resources corev1.ResourceRequirements `json:"resources,omitempty"`
	Ingress   *IngressSpec                `json:"ingress,omitempty"`
	// Strategy selects how new releases roll out. Empty means RollingUpdate.
	Strategy *Strategy `json:"strategy,omitempty"`
	// Release is the platform release ID that produced this spec.
	Release int64 `json:"release,omitempty"`
}

type IngressSpec struct {
	Host      string `json:"host"`
	Path      string `json:"path,omitempty"`
	ClassName string `json:"className,omitempty"`
	TLSSecret string `json:"tlsSecret,omitempty"`
}

type StrategyType string

const (
	StrategyRolling   StrategyType = "RollingUpdate"
	StrategyBlueGreen StrategyType = "BlueGreen"
	StrategyCanary    StrategyType = "Canary"
)

// Strategy: BlueGreen and Canary are executed by Argo Rollouts.
type Strategy struct {
	Type StrategyType `json:"type,omitempty"`
	// BlueGreen: promote automatically once the preview is ready (default: wait for manual promote).
	AutoPromote bool `json:"autoPromote,omitempty"`
	// Canary steps; default is 20% -> manual pause -> 50% -> 60s -> 100%.
	Steps []CanaryStep `json:"steps,omitempty"`
	// TrafficRouting makes canary weights exact by shifting traffic at the
	// ingress/mesh layer. Without it, weights are approximated by pod counts.
	TrafficRouting *TrafficRouting `json:"trafficRouting,omitempty"`
}

type TrafficProvider string

const (
	TrafficNginx TrafficProvider = "nginx"
	TrafficIstio TrafficProvider = "istio"
)

// TrafficRouting: nginx uses the app Ingress (spec.ingress is required);
// istio uses a VirtualService named after the app, created by the operator.
type TrafficRouting struct {
	Provider TrafficProvider `json:"provider"`
	// Istio only: gateways to bind (e.g. istio-system/public) and extra hosts.
	// With no gateways the VirtualService applies to mesh traffic only.
	Gateways []string `json:"gateways,omitempty"`
	Hosts    []string `json:"hosts,omitempty"`
}

// CanaryStep sets exactly one of SetWeight or Pause.
type CanaryStep struct {
	SetWeight *int32     `json:"setWeight,omitempty"`
	Pause     *PauseStep `json:"pause,omitempty"`
}

// PauseStep with empty Duration waits for a manual promote.
type PauseStep struct {
	Duration string `json:"duration,omitempty"`
}

func (s *Strategy) Progressive() bool {
	return s != nil && (s.Type == StrategyBlueGreen || s.Type == StrategyCanary)
}

type Phase string

const (
	PhaseProgressing Phase = "Progressing"
	PhaseAvailable   Phase = "Available"
	PhaseDegraded    Phase = "Degraded"
	PhasePaused      Phase = "Paused" // waiting for promote (canary pause / blue-green preview)
)

type ApplicationStatus struct {
	ObservedGeneration int64  `json:"observedGeneration,omitempty"`
	Phase              Phase  `json:"phase,omitempty"`
	Message            string `json:"message,omitempty"`
	Replicas           int32  `json:"replicas,omitempty"`
	ReadyReplicas      int32  `json:"readyReplicas,omitempty"`
	UpdatedReplicas    int32  `json:"updatedReplicas,omitempty"`
	Release            int64  `json:"release,omitempty"`
	// Progressive delivery details (BlueGreen/Canary only).
	Strategy    StrategyType `json:"strategy,omitempty"`
	Step        int32        `json:"step,omitempty"`      // current canary step index
	StepCount   int32        `json:"stepCount,omitempty"` // total canary steps
	Weight      int32        `json:"weight,omitempty"`    // current canary weight %
	StableImage string       `json:"stableImage,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
type Application struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              ApplicationSpec   `json:"spec,omitempty"`
	Status            ApplicationStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type ApplicationList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Application `json:"items"`
}
