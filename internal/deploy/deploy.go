// Package deploy renders and applies kubely.io Applications to target clusters.
package deploy

import (
	"context"
	"encoding/json"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	v1 "github.com/kubely/kubely/api/v1alpha1"
)

var GVR = schema.GroupVersionResource{Group: "kubely.io", Version: "v1alpha1", Resource: "applications"}

const fieldManager = "kubely-server"

// RenderSpec merges per-env config (everything but image/release) with the image and release ID.
func RenderSpec(envConfig json.RawMessage, image string, release int64) (v1.ApplicationSpec, error) {
	var spec v1.ApplicationSpec
	if len(envConfig) > 0 {
		if err := json.Unmarshal(envConfig, &spec); err != nil {
			return spec, fmt.Errorf("invalid environment config: %w", err)
		}
	}
	spec.Image, spec.Release = image, release
	return spec, nil
}

// Apply ensures the namespace exists and server-side-applies the Application CR.
func Apply(ctx context.Context, rc *rest.Config, cs kubernetes.Interface, ns, name string, spec v1.ApplicationSpec) error {
	if _, err := cs.CoreV1().Namespaces().Get(ctx, ns, metav1.GetOptions{}); apierrors.IsNotFound(err) {
		_, err = cs.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
			Name: ns, Labels: map[string]string{"app.kubernetes.io/managed-by": "kubely"}}}, metav1.CreateOptions{})
		if err != nil && !apierrors.IsAlreadyExists(err) {
			return fmt.Errorf("create namespace: %w", err)
		}
	} else if err != nil {
		return fmt.Errorf("get namespace: %w", err)
	}

	obj, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&v1.Application{
		TypeMeta:   metav1.TypeMeta{APIVersion: v1.GroupVersion.String(), Kind: "Application"},
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
		Spec:       spec,
	})
	if err != nil {
		return err
	}
	delete(obj, "status")
	data, err := json.Marshal(&unstructured.Unstructured{Object: obj})
	if err != nil {
		return err
	}
	dc, err := dynamic.NewForConfig(rc)
	if err != nil {
		return err
	}
	force := true
	_, err = dc.Resource(GVR).Namespace(ns).Patch(ctx, name, types.ApplyPatchType, data,
		metav1.PatchOptions{FieldManager: fieldManager, Force: &force})
	if err != nil {
		return fmt.Errorf("apply application: %w", err)
	}
	return nil
}

// Get returns the live Application, or nil if it was never deployed.
func Get(ctx context.Context, rc *rest.Config, ns, name string) (*v1.Application, error) {
	dc, err := dynamic.NewForConfig(rc)
	if err != nil {
		return nil, err
	}
	u, err := dc.Resource(GVR).Namespace(ns).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var app v1.Application
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(u.Object, &app); err != nil {
		return nil, err
	}
	return &app, nil
}

var RolloutGVR = schema.GroupVersionResource{Group: "argoproj.io", Version: "v1alpha1", Resource: "rollouts"}

// RolloutAction is a manual control on a BlueGreen/Canary rollout, mirroring
// `kubectl argo rollouts promote|promote --full|abort|retry`.
type RolloutAction string

const (
	ActionPromote     RolloutAction = "promote"      // continue past the current pause
	ActionPromoteFull RolloutAction = "promote-full" // skip remaining steps
	ActionAbort       RolloutAction = "abort"        // return traffic to the stable version
	ActionRetry       RolloutAction = "retry"        // restart an aborted rollout
)

// ControlRollout applies a manual action to the Argo Rollout named name.
func ControlRollout(ctx context.Context, rc *rest.Config, ns, name string, action RolloutAction) error {
	dc, err := dynamic.NewForConfig(rc)
	if err != nil {
		return err
	}
	ri := dc.Resource(RolloutGVR).Namespace(ns)
	patch := func(body string, sub ...string) error {
		_, err := ri.Patch(ctx, name, types.MergePatchType, []byte(body), metav1.PatchOptions{}, sub...)
		return err
	}
	switch action {
	case ActionPromote:
		if err := patch(`{"spec":{"paused":false}}`); err != nil {
			return err
		}
		return patch(`{"status":{"pauseConditions":null}}`, "status")
	case ActionPromoteFull:
		return patch(`{"status":{"promoteFull":true}}`, "status")
	case ActionAbort:
		return patch(`{"status":{"abort":true}}`, "status")
	case ActionRetry:
		return patch(`{"status":{"abort":false}}`, "status")
	}
	return fmt.Errorf("unknown action %q", action)
}
