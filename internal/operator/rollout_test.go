package operator

import (
	"encoding/json"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	v1 "github.com/kubely/kubely/api/v1alpha1"
)

func progressiveApp(t v1.StrategyType) *v1.Application {
	return &v1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "prod", Generation: 2},
		Spec: v1.ApplicationSpec{Image: "reg/web:2", Port: 8080, Release: 7,
			Strategy: &v1.Strategy{Type: t}},
	}
}

func TestMutateRolloutBlueGreen(t *testing.T) {
	app := progressiveApp(v1.StrategyBlueGreen)
	ro := NewRollout("web", "prod")
	if err := MutateRollout(ro, app); err != nil {
		t.Fatal(err)
	}
	bg, _, _ := unstructured.NestedMap(ro.Object, "spec", "strategy", "blueGreen")
	if bg["activeService"] != "web" || bg["previewService"] != "web-preview" || bg["autoPromotionEnabled"] != false {
		t.Fatalf("blueGreen = %v", bg)
	}
	img, _, _ := unstructured.NestedSlice(ro.Object, "spec", "template", "spec", "containers")
	if c := img[0].(map[string]any); c["image"] != "reg/web:2" {
		t.Fatalf("container = %v", c)
	}
	// Idempotent: a second mutate over the live object yields the same spec.
	before := ro.DeepCopy()
	if err := MutateRollout(ro, app); err != nil {
		t.Fatal(err)
	}
	if !equalSpec(before, ro) {
		t.Fatal("second mutate changed spec")
	}
}

func equalSpec(a, b *unstructured.Unstructured) bool {
	x, _, _ := unstructured.NestedFieldCopy(a.Object, "spec")
	y, _, _ := unstructured.NestedFieldCopy(b.Object, "spec")
	return fmtAny(x) == fmtAny(y)
}

func fmtAny(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestMutateRolloutCanaryDefaultsAndErrors(t *testing.T) {
	app := progressiveApp(v1.StrategyCanary)
	ro := NewRollout("web", "prod")
	if err := MutateRollout(ro, app); err != nil {
		t.Fatal(err)
	}
	steps, _, _ := unstructured.NestedSlice(ro.Object, "spec", "strategy", "canary", "steps")
	if len(steps) != 5 {
		t.Fatalf("steps = %v", steps)
	}
	app.Spec.Strategy.Steps = []v1.CanaryStep{{SetWeight: int32p(10), Pause: &v1.PauseStep{}}}
	if err := MutateRollout(NewRollout("web", "prod"), app); err == nil {
		t.Fatal("want error for step with both fields")
	}
	app.Spec.Port = 0
	app.Spec.Strategy = &v1.Strategy{Type: v1.StrategyBlueGreen}
	if err := MutateRollout(NewRollout("web", "prod"), app); err == nil {
		t.Fatal("want error for BlueGreen without port")
	}
}

func TestStatusFromRollout(t *testing.T) {
	app := progressiveApp(v1.StrategyCanary)
	ro := NewRollout("web", "prod")
	ro.SetGeneration(3)
	ro.Object["status"] = map[string]any{
		"observedGeneration": "3", "phase": "Paused", "message": "CanaryPauseStep",
		"currentStepIndex": int64(1), "replicas": int64(5), "readyReplicas": int64(5), "updatedReplicas": int64(1),
	}
	st := StatusFromRollout(app, ro)
	if st.Phase != v1.PhasePaused || st.Weight != 20 || st.Step != 1 || st.StepCount != 5 || st.Release != 7 {
		t.Fatalf("status = %+v", st)
	}
	ro.Object["status"].(map[string]any)["observedGeneration"] = "2"
	if st := StatusFromRollout(app, ro); st.Phase != v1.PhaseProgressing {
		t.Fatalf("stale status phase = %s", st.Phase)
	}
	ro.Object["status"].(map[string]any)["observedGeneration"] = "3"
	ro.Object["status"].(map[string]any)["phase"] = "Healthy"
	if st := StatusFromRollout(app, ro); st.Phase != v1.PhaseAvailable || st.Weight != 100 {
		t.Fatalf("healthy status = %+v", st)
	}
	ro.Object["status"].(map[string]any)["abort"] = true
	if st := StatusFromRollout(app, ro); st.Phase != v1.PhaseDegraded {
		t.Fatalf("aborted phase = %s", st.Phase)
	}
}

func TestCanaryTrafficRouting(t *testing.T) {
	app := progressiveApp(v1.StrategyCanary)
	app.Spec.Strategy.TrafficRouting = &v1.TrafficRouting{Provider: v1.TrafficNginx}
	ro := NewRollout("web", "prod")
	if err := MutateRollout(ro, app); err == nil {
		t.Fatal("nginx without ingress should fail")
	}
	app.Spec.Ingress = &v1.IngressSpec{Host: "web.example.com"}
	if err := MutateRollout(ro, app); err != nil {
		t.Fatal(err)
	}
	c, _, _ := unstructured.NestedMap(ro.Object, "spec", "strategy", "canary")
	if c["stableService"] != "web" || c["canaryService"] != "web-canary" {
		t.Fatalf("canary = %v", c)
	}
	if ing, _, _ := unstructured.NestedString(c, "trafficRouting", "nginx", "stableIngress"); ing != "web" {
		t.Fatalf("stableIngress = %q", ing)
	}

	app.Spec.Strategy.TrafficRouting = &v1.TrafficRouting{Provider: v1.TrafficIstio, Gateways: []string{"istio-system/public"}}
	if err := MutateRollout(ro, app); err != nil {
		t.Fatal(err)
	}
	if n, _, _ := unstructured.NestedString(ro.Object, "spec", "strategy", "canary", "trafficRouting", "istio", "virtualService", "name"); n != "web" {
		t.Fatalf("vs name = %q", n)
	}
	vs := NewVirtualService(app)
	gw, _, _ := unstructured.NestedStringSlice(vs.Object, "spec", "gateways")
	if len(gw) != 2 || gw[1] != "mesh" {
		t.Fatalf("gateways = %v", gw)
	}
	routes, _, _ := unstructured.NestedSlice(vs.Object, "spec", "http")
	if routes[0].(map[string]any)["name"] != "primary" {
		t.Fatalf("http = %v", routes)
	}
}
