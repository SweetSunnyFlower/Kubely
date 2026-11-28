package operator

import (
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1 "github.com/kubely/kubely/api/v1alpha1"
)

func testApp() *v1.Application {
	r := int32(3)
	return &v1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "demo-dev", Generation: 2},
		Spec: v1.ApplicationSpec{Image: "harbor.x/demo/web:1.0", Replicas: &r, Port: 8080, Release: 7,
			Env:     []corev1.EnvVar{{Name: "A", Value: "1"}},
			Ingress: &v1.IngressSpec{Host: "web.example.com", ClassName: "nginx", TLSSecret: "tls"}},
	}
}

func TestMutateDeployment(t *testing.T) {
	app := testApp()
	d := &appsv1.Deployment{}
	MutateDeployment(d, app)
	c := d.Spec.Template.Spec.Containers
	if len(c) != 1 || c[0].Image != app.Spec.Image || *d.Spec.Replicas != 3 || c[0].Ports[0].ContainerPort != 8080 {
		t.Fatalf("bad deployment: %+v", d.Spec)
	}
	if d.Spec.Template.Annotations[ReleaseAnnotation] != "7" {
		t.Fatal("release annotation missing")
	}
	// A sidecar injected by someone else survives; app container updates in place.
	d.Spec.Template.Spec.Containers = append(d.Spec.Template.Spec.Containers, corev1.Container{Name: "sidecar"})
	app.Spec.Image, app.Spec.Port = "harbor.x/demo/web:2.0", 0
	MutateDeployment(d, app)
	c = d.Spec.Template.Spec.Containers
	if len(c) != 2 || c[0].Image != "harbor.x/demo/web:2.0" || c[0].Ports != nil || c[0].ReadinessProbe != nil {
		t.Fatalf("bad update: %+v", c)
	}
}

func TestMutateIngress(t *testing.T) {
	ing := &netv1.Ingress{}
	MutateIngress(ing, testApp())
	r := ing.Spec.Rules[0]
	if r.Host != "web.example.com" || r.HTTP.Paths[0].Path != "/" || *ing.Spec.IngressClassName != "nginx" || ing.Spec.TLS[0].SecretName != "tls" {
		t.Fatalf("bad ingress: %+v", ing.Spec)
	}
}

func TestStatus(t *testing.T) {
	app := testApp()
	r := int32(3)
	d := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Generation: 1}, Spec: appsv1.DeploymentSpec{Replicas: &r},
		Status: appsv1.DeploymentStatus{ObservedGeneration: 1, Replicas: 3, UpdatedReplicas: 3, AvailableReplicas: 3, ReadyReplicas: 3}}
	if st := StatusFromDeployment(app, d); st.Phase != v1.PhaseAvailable || st.Release != 7 {
		t.Fatalf("want available: %+v", st)
	}
	d.Status.UpdatedReplicas = 1
	if st := StatusFromDeployment(app, d); st.Phase != v1.PhaseProgressing {
		t.Fatalf("want progressing: %+v", st)
	}
	d.Status.Conditions = []appsv1.DeploymentCondition{{Type: appsv1.DeploymentProgressing, Status: corev1.ConditionFalse, Message: "deadline"}}
	if st := StatusFromDeployment(app, d); st.Phase != v1.PhaseDegraded {
		t.Fatalf("want degraded: %+v", st)
	}
}
