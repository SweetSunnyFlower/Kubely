package operator

import (
	"fmt"
	"strconv"

	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"

	v1 "github.com/kubely/kubely/api/v1alpha1"
)

// Argo Rollouts executes BlueGreen and Canary strategies. It is used via
// unstructured objects so the operator has no compile-time dependency on it.
var RolloutGVK = schema.GroupVersionKind{Group: "argoproj.io", Version: "v1alpha1", Kind: "Rollout"}

// PodTemplateHashKey is injected by Argo into Service selectors; we must keep it.
const PodTemplateHashKey = "rollouts-pod-template-hash"

func NewRollout(name, ns string) *unstructured.Unstructured {
	u := &unstructured.Unstructured{}
	u.SetGroupVersionKind(RolloutGVK)
	u.SetName(name)
	u.SetNamespace(ns)
	return u
}

func PreviewName(app *v1.Application) string { return app.Name + "-preview" }
func CanaryName(app *v1.Application) string  { return app.Name + "-canary" }

// VirtualServiceGVK is the Istio resource Argo shifts weights on.
var VirtualServiceGVK = schema.GroupVersionKind{Group: "networking.istio.io", Version: "v1beta1", Kind: "VirtualService"}

// trafficRouting returns the canary traffic config, or nil for replica-based canaries.
func trafficRouting(app *v1.Application) *v1.TrafficRouting {
	s := app.Spec.Strategy
	if s == nil || s.Type != v1.StrategyCanary {
		return nil
	}
	return s.TrafficRouting
}

// NewVirtualService builds the initial VirtualService: one HTTP route split
// between the stable and canary Services. Argo owns the weights afterwards.
func NewVirtualService(app *v1.Application) *unstructured.Unstructured {
	u := &unstructured.Unstructured{}
	u.SetGroupVersionKind(VirtualServiceGVK)
	u.SetName(app.Name)
	u.SetNamespace(app.Namespace)
	u.SetLabels(labels(app))
	tr := trafficRouting(app)
	hosts := []any{app.Name}
	var gws []any
	if tr != nil {
		for _, h := range tr.Hosts {
			hosts = append(hosts, h)
		}
		for _, g := range tr.Gateways {
			gws = append(gws, g)
		}
	}
	if len(gws) > 0 {
		gws = append(gws, "mesh")
	}
	dest := func(host string, w int64) any {
		return map[string]any{"destination": map[string]any{"host": host, "port": map[string]any{"number": int64(app.Spec.Port)}}, "weight": w}
	}
	spec := map[string]any{
		"hosts": hosts,
		"http":  []any{map[string]any{"name": "primary", "route": []any{dest(app.Name, 100), dest(CanaryName(app), 0)}}},
	}
	if len(gws) > 0 {
		spec["gateways"] = gws
	}
	u.Object["spec"] = spec
	return u
}

func int32p(v int32) *int32 { return &v }

// DefaultCanarySteps: 20% -> manual -> 50% -> 60s -> 100%.
func DefaultCanarySteps() []v1.CanaryStep {
	return []v1.CanaryStep{
		{SetWeight: int32p(20)}, {Pause: &v1.PauseStep{}},
		{SetWeight: int32p(50)}, {Pause: &v1.PauseStep{Duration: "60s"}},
		{SetWeight: int32p(100)},
	}
}

func canarySteps(s *v1.Strategy) []v1.CanaryStep {
	if len(s.Steps) == 0 {
		return DefaultCanarySteps()
	}
	return s.Steps
}

// MutateRollout sets the fields kubely owns on an Argo Rollout.
func MutateRollout(u *unstructured.Unstructured, app *v1.Application) error {
	l := u.GetLabels()
	if l == nil {
		l = map[string]string{}
	}
	for k, v := range labels(app) {
		l[k] = v
	}
	u.SetLabels(l)

	// Reuse the Deployment rendering for the pod template, starting from the
	// live template so API-server defaults don't cause churn.
	var d appsv1.Deployment
	if raw, ok, _ := unstructured.NestedMap(u.Object, "spec", "template"); ok {
		_ = runtime.DefaultUnstructuredConverter.FromUnstructured(raw, &d.Spec.Template)
	}
	MutateDeployment(&d, app)
	tpl, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&d.Spec.Template)
	if err != nil {
		return err
	}
	delete(tpl["metadata"].(map[string]any), "creationTimestamp")

	sel := map[string]any{}
	for k, v := range selectorLabels(app) {
		sel[k] = v
	}
	strategy, err := renderStrategy(app)
	if err != nil {
		return err
	}
	spec, _, _ := unstructured.NestedMap(u.Object, "spec")
	if spec == nil {
		spec = map[string]any{}
	}
	spec["replicas"] = int64(*d.Spec.Replicas)
	spec["revisionHistoryLimit"] = int64(5)
	spec["selector"] = map[string]any{"matchLabels": sel}
	spec["template"] = tpl
	spec["strategy"] = strategy
	return unstructured.SetNestedMap(u.Object, spec, "spec")
}

func renderStrategy(app *v1.Application) (map[string]any, error) {
	s := app.Spec.Strategy
	switch s.Type {
	case v1.StrategyBlueGreen:
		if app.Spec.Port == 0 {
			return nil, fmt.Errorf("BlueGreen requires spec.port")
		}
		return map[string]any{"blueGreen": map[string]any{
			"activeService":         app.Name,
			"previewService":        PreviewName(app),
			"autoPromotionEnabled":  s.AutoPromote,
			"scaleDownDelaySeconds": int64(30),
		}}, nil
	case v1.StrategyCanary:
		var steps []any
		for i, st := range canarySteps(s) {
			switch {
			case st.SetWeight != nil && st.Pause == nil:
				if *st.SetWeight < 0 || *st.SetWeight > 100 {
					return nil, fmt.Errorf("step %d: setWeight must be 0-100", i)
				}
				steps = append(steps, map[string]any{"setWeight": int64(*st.SetWeight)})
			case st.Pause != nil && st.SetWeight == nil:
				p := map[string]any{}
				if st.Pause.Duration != "" {
					p["duration"] = st.Pause.Duration
				}
				steps = append(steps, map[string]any{"pause": p})
			default:
				return nil, fmt.Errorf("step %d: set exactly one of setWeight or pause", i)
			}
		}
		canary := map[string]any{"steps": steps}
		if tr := s.TrafficRouting; tr != nil {
			if app.Spec.Port == 0 {
				return nil, fmt.Errorf("canary traffic routing requires spec.port")
			}
			canary["stableService"] = app.Name
			canary["canaryService"] = CanaryName(app)
			switch tr.Provider {
			case v1.TrafficNginx:
				if app.Spec.Ingress == nil || app.Spec.Ingress.Host == "" {
					return nil, fmt.Errorf("nginx traffic routing requires spec.ingress")
				}
				canary["trafficRouting"] = map[string]any{"nginx": map[string]any{"stableIngress": app.Name}}
			case v1.TrafficIstio:
				canary["trafficRouting"] = map[string]any{"istio": map[string]any{
					"virtualService": map[string]any{"name": app.Name, "routes": []any{"primary"}}}}
			default:
				return nil, fmt.Errorf("unsupported traffic provider %q", tr.Provider)
			}
		}
		return map[string]any{"canary": canary}, nil
	}
	return nil, fmt.Errorf("unsupported strategy %q", s.Type)
}

// StatusFromRollout maps Argo Rollout status onto the Application status.
func StatusFromRollout(app *v1.Application, u *unstructured.Unstructured) v1.ApplicationStatus {
	st := v1.ApplicationStatus{
		ObservedGeneration: app.Generation,
		Release:            app.Spec.Release,
		Strategy:           app.Spec.Strategy.Type,
	}
	i64 := func(f ...string) int32 {
		v, _, _ := unstructured.NestedInt64(u.Object, append([]string{"status"}, f...)...)
		return int32(v)
	}
	st.Replicas, st.ReadyReplicas, st.UpdatedReplicas = i64("replicas"), i64("readyReplicas"), i64("updatedReplicas")
	phase, _, _ := unstructured.NestedString(u.Object, "status", "phase")
	msg, _, _ := unstructured.NestedString(u.Object, "status", "message")

	if app.Spec.Strategy.Type == v1.StrategyCanary {
		steps := canarySteps(app.Spec.Strategy)
		st.StepCount = int32(len(steps))
		st.Step = i64("currentStepIndex")
		st.Weight = 100
		if phase != "Healthy" {
			st.Weight = 0
			for i := 0; i <= int(st.Step) && i < len(steps); i++ {
				if steps[i].SetWeight != nil {
					st.Weight = *steps[i].SetWeight
				}
			}
		}
	}

	// Argo reports observedGeneration as a string; ignore stale status.
	og, _, _ := unstructured.NestedFieldNoCopy(u.Object, "status", "observedGeneration")
	var observed int64
	switch v := og.(type) {
	case string:
		observed, _ = strconv.ParseInt(v, 10, 64)
	case int64:
		observed = v
	}
	if observed < u.GetGeneration() {
		st.Phase = v1.PhaseProgressing
		return st
	}
	switch phase {
	case "Healthy":
		st.Phase = v1.PhaseAvailable
	case "Paused":
		st.Phase, st.Message = v1.PhasePaused, msg
	case "Degraded":
		st.Phase, st.Message = v1.PhaseDegraded, msg
	default:
		st.Phase, st.Message = v1.PhaseProgressing, msg
	}
	if aborted, _, _ := unstructured.NestedBool(u.Object, "status", "abort"); aborted {
		st.Phase = v1.PhaseDegraded
		if st.Message == "" {
			st.Message = "rollout aborted"
		}
	}
	return st
}
