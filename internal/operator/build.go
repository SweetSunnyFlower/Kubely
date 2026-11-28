// Package operator reconciles kubely.io Applications into native workloads.
package operator

import (
	"strconv"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	v1 "github.com/kubely/kubely/api/v1alpha1"
)

const ReleaseAnnotation = "kubely.io/release"

func selectorLabels(app *v1.Application) map[string]string {
	return map[string]string{"app.kubernetes.io/name": app.Name, "app.kubernetes.io/instance": app.Name}
}

func labels(app *v1.Application) map[string]string {
	l := selectorLabels(app)
	l["app.kubernetes.io/managed-by"] = "kubely"
	return l
}

func mergeLabels(meta *metav1.ObjectMeta, app *v1.Application) {
	if meta.Labels == nil {
		meta.Labels = map[string]string{}
	}
	for k, v := range labels(app) {
		meta.Labels[k] = v
	}
}

// MutateDeployment sets the fields kubely owns, preserving everything else
// (e.g. defaults filled by the API server) so updates don't thrash.
func MutateDeployment(d *appsv1.Deployment, app *v1.Application) {
	mergeLabels(&d.ObjectMeta, app)
	s := app.Spec
	replicas := int32(1)
	if s.Replicas != nil {
		replicas = *s.Replicas
	}
	d.Spec.Replicas = &replicas
	// Selector is immutable; set only on create.
	if d.Spec.Selector == nil {
		d.Spec.Selector = &metav1.LabelSelector{MatchLabels: selectorLabels(app)}
	}
	tpl := &d.Spec.Template
	mergeLabels(&tpl.ObjectMeta, app)
	for k, v := range selectorLabels(app) {
		tpl.Labels[k] = v
	}
	if tpl.Annotations == nil {
		tpl.Annotations = map[string]string{}
	}
	// A new release always rolls pods, even when only env vars changed.
	tpl.Annotations[ReleaseAnnotation] = strconv.FormatInt(s.Release, 10)

	var c *corev1.Container
	for i := range tpl.Spec.Containers {
		if tpl.Spec.Containers[i].Name == "app" {
			c = &tpl.Spec.Containers[i]
		}
	}
	if c == nil {
		tpl.Spec.Containers = append(tpl.Spec.Containers, corev1.Container{Name: "app"})
		c = &tpl.Spec.Containers[len(tpl.Spec.Containers)-1]
	}
	c.Image = s.Image
	c.Env = s.Env
	c.Resources = s.Resources
	if s.Port > 0 {
		c.Ports = []corev1.ContainerPort{{Name: "http", ContainerPort: s.Port, Protocol: corev1.ProtocolTCP}}
		probe := &corev1.Probe{ProbeHandler: corev1.ProbeHandler{
			TCPSocket: &corev1.TCPSocketAction{Port: intstr.FromString("http")}}, PeriodSeconds: 10}
		c.ReadinessProbe = probe
	} else {
		c.Ports, c.ReadinessProbe = nil, nil
	}
}

func MutateService(svc *corev1.Service, app *v1.Application) {
	mergeLabels(&svc.ObjectMeta, app)
	sel := selectorLabels(app)
	// Argo Rollouts pins Services to a ReplicaSet via this key; keep it.
	if h, ok := svc.Spec.Selector[PodTemplateHashKey]; ok && app.Spec.Strategy.Progressive() {
		sel[PodTemplateHashKey] = h
	}
	svc.Spec.Selector = sel
	svc.Spec.Ports = []corev1.ServicePort{{
		Name: "http", Port: 80, TargetPort: intstr.FromString("http"), Protocol: corev1.ProtocolTCP,
	}}
}

func MutateIngress(ing *netv1.Ingress, app *v1.Application) {
	mergeLabels(&ing.ObjectMeta, app)
	s := app.Spec.Ingress
	path := s.Path
	if path == "" {
		path = "/"
	}
	pt := netv1.PathTypePrefix
	ing.Spec.IngressClassName = nil
	if s.ClassName != "" {
		ing.Spec.IngressClassName = &s.ClassName
	}
	ing.Spec.Rules = []netv1.IngressRule{{
		Host: s.Host,
		IngressRuleValue: netv1.IngressRuleValue{HTTP: &netv1.HTTPIngressRuleValue{Paths: []netv1.HTTPIngressPath{{
			Path: path, PathType: &pt,
			Backend: netv1.IngressBackend{Service: &netv1.IngressServiceBackend{
				Name: app.Name, Port: netv1.ServiceBackendPort{Name: "http"}}},
		}}}},
	}}
	ing.Spec.TLS = nil
	if s.TLSSecret != "" {
		ing.Spec.TLS = []netv1.IngressTLS{{Hosts: []string{s.Host}, SecretName: s.TLSSecret}}
	}
}

// StatusFromDeployment derives the Application phase from its Deployment.
func StatusFromDeployment(app *v1.Application, d *appsv1.Deployment) v1.ApplicationStatus {
	st := v1.ApplicationStatus{
		ObservedGeneration: app.Generation,
		Release:            app.Spec.Release,
		Replicas:           d.Status.Replicas,
		ReadyReplicas:      d.Status.ReadyReplicas,
		UpdatedReplicas:    d.Status.UpdatedReplicas,
	}
	want := int32(1)
	if d.Spec.Replicas != nil {
		want = *d.Spec.Replicas
	}
	for _, c := range d.Status.Conditions {
		if c.Type == appsv1.DeploymentProgressing && c.Status == corev1.ConditionFalse {
			st.Phase, st.Message = v1.PhaseDegraded, c.Message
			return st
		}
		if c.Type == appsv1.DeploymentReplicaFailure && c.Status == corev1.ConditionTrue {
			st.Phase, st.Message = v1.PhaseDegraded, c.Message
			return st
		}
	}
	if d.Status.ObservedGeneration >= d.Generation && d.Status.UpdatedReplicas == want &&
		d.Status.AvailableReplicas == want && d.Status.Replicas == want {
		st.Phase = v1.PhaseAvailable
	} else {
		st.Phase = v1.PhaseProgressing
	}
	return st
}
