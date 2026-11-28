package operator

import (
	"context"
	"errors"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/log"

	v1 "github.com/kubely/kubely/api/v1alpha1"
)

// +kubebuilder:rbac:groups=kubely.io,resources=applications;applications/status,verbs=*
// +kubebuilder:rbac:groups=apps,resources=deployments,verbs=*
// +kubebuilder:rbac:groups="",resources=services,verbs=*
// +kubebuilder:rbac:groups=networking.k8s.io,resources=ingresses,verbs=*

// +kubebuilder:rbac:groups=argoproj.io,resources=rollouts,verbs=*
// +kubebuilder:rbac:groups=networking.istio.io,resources=virtualservices,verbs=*

type Reconciler struct {
	client.Client
	// Rollouts is true when the Argo Rollouts CRD is installed in the cluster.
	Rollouts bool
	// Istio is true when the VirtualService CRD is installed.
	Istio bool
}

func (r *Reconciler) SetupWithManager(mgr ctrl.Manager) error {
	_, err := mgr.GetRESTMapper().RESTMapping(RolloutGVK.GroupKind(), RolloutGVK.Version)
	r.Rollouts = err == nil
	_, err = mgr.GetRESTMapper().RESTMapping(VirtualServiceGVK.GroupKind(), VirtualServiceGVK.Version)
	r.Istio = err == nil
	b := ctrl.NewControllerManagedBy(mgr).
		For(&v1.Application{}).
		Owns(&appsv1.Deployment{}).
		Owns(&corev1.Service{}).
		Owns(&netv1.Ingress{})
	if r.Rollouts {
		b = b.Owns(NewRollout("", ""))
	} else {
		mgr.GetLogger().Info("Argo Rollouts CRD not found; BlueGreen/Canary strategies are disabled")
	}
	return b.Complete(r)
}

func (r *Reconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	lg := log.FromContext(ctx)
	var app v1.Application
	if err := r.Get(ctx, req.NamespacedName, &app); err != nil {
		// Deleted: owned objects are garbage-collected via ownerReferences.
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if app.Spec.Image == "" {
		return ctrl.Result{}, r.setStatus(ctx, &app, v1.ApplicationStatus{
			ObservedGeneration: app.Generation, Phase: v1.PhaseDegraded, Message: "spec.image is empty"})
	}
	meta := metav1.ObjectMeta{Name: app.Name, Namespace: app.Namespace}
	progressive := app.Spec.Strategy.Progressive()
	if progressive && !r.Rollouts {
		return ctrl.Result{}, r.setStatus(ctx, &app, v1.ApplicationStatus{ObservedGeneration: app.Generation,
			Phase: v1.PhaseDegraded, Message: "Argo Rollouts is not installed in this cluster"})
	}

	// Services first: Argo requires them to exist before it reconciles a Rollout.
	wantSvc := app.Spec.Port > 0
	svc := &corev1.Service{ObjectMeta: meta}
	if err := r.ensure(ctx, &app, svc, wantSvc, func() { MutateService(svc, &app) }); err != nil {
		return ctrl.Result{}, err
	}
	preview := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: PreviewName(&app), Namespace: app.Namespace}}
	wantPreview := wantSvc && progressive && app.Spec.Strategy.Type == v1.StrategyBlueGreen
	if err := r.ensure(ctx, &app, preview, wantPreview, func() { MutateService(preview, &app) }); err != nil {
		return ctrl.Result{}, err
	}
	tr := trafficRouting(&app)
	canarySvc := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: CanaryName(&app), Namespace: app.Namespace}}
	if err := r.ensure(ctx, &app, canarySvc, wantSvc && progressive && tr != nil, func() { MutateService(canarySvc, &app) }); err != nil {
		return ctrl.Result{}, err
	}
	if err := r.ensureVirtualService(ctx, &app, wantSvc && progressive && tr != nil && tr.Provider == v1.TrafficIstio); err != nil {
		return ctrl.Result{}, err
	}
	ing := &netv1.Ingress{ObjectMeta: meta}
	wantIng := wantSvc && app.Spec.Ingress != nil && app.Spec.Ingress.Host != ""
	if err := r.ensure(ctx, &app, ing, wantIng, func() { MutateIngress(ing, &app) }); err != nil {
		return ctrl.Result{}, err
	}

	// One workload kind is desired. When the strategy switches, the old one is
	// removed only after the new one is Available, so traffic is never dropped.
	dep := &appsv1.Deployment{ObjectMeta: meta}
	ro := NewRollout(app.Name, app.Namespace)
	var st v1.ApplicationStatus
	if progressive {
		var mutateErr error
		err := r.ensure(ctx, &app, ro, true, func() { mutateErr = MutateRollout(ro, &app) })
		if mutateErr != nil {
			return ctrl.Result{}, r.setStatus(ctx, &app, v1.ApplicationStatus{ObservedGeneration: app.Generation,
				Phase: v1.PhaseDegraded, Message: mutateErr.Error()})
		}
		if err != nil {
			return ctrl.Result{}, err
		}
		st = StatusFromRollout(&app, ro)
		if st.Phase == v1.PhaseAvailable {
			if err := r.ensure(ctx, &app, dep, false, nil); err != nil {
				return ctrl.Result{}, err
			}
		}
	} else {
		if err := r.ensure(ctx, &app, dep, true, func() { MutateDeployment(dep, &app) }); err != nil {
			return ctrl.Result{}, err
		}
		st = StatusFromDeployment(&app, dep)
		if r.Rollouts && st.Phase == v1.PhaseAvailable {
			if err := r.ensure(ctx, &app, ro, false, nil); err != nil {
				return ctrl.Result{}, err
			}
		}
	}
	lg.V(1).Info("reconciled", "phase", st.Phase, "release", st.Release)
	return ctrl.Result{}, r.setStatus(ctx, &app, st)
}

// ensureVirtualService creates the Istio VirtualService once; Argo rewrites
// its route weights during a rollout, so an existing one is left untouched.
func (r *Reconciler) ensureVirtualService(ctx context.Context, app *v1.Application, want bool) error {
	if !r.Istio {
		if want {
			return errors.New("istio traffic routing requested but the VirtualService CRD is not installed")
		}
		return nil
	}
	vs := NewVirtualService(app)
	if !want {
		return r.ensure(ctx, app, vs, false, nil)
	}
	live := vs.DeepCopy()
	err := r.Get(ctx, client.ObjectKeyFromObject(vs), live)
	if err == nil || !apierrors.IsNotFound(err) {
		return err
	}
	if err := controllerutil.SetControllerReference(app, vs, r.Scheme()); err != nil {
		return err
	}
	return client.IgnoreAlreadyExists(r.Create(ctx, vs))
}

// ensure creates/updates obj when want, otherwise deletes it if we own it.
func (r *Reconciler) ensure(ctx context.Context, app *v1.Application, obj client.Object, want bool, mutate func()) error {
	if want {
		_, err := controllerutil.CreateOrUpdate(ctx, r.Client, obj, func() error {
			mutate()
			return controllerutil.SetControllerReference(app, obj, r.Scheme())
		})
		return err
	}
	if err := r.Get(ctx, client.ObjectKeyFromObject(obj), obj); err != nil {
		return client.IgnoreNotFound(err)
	}
	if !metav1.IsControlledBy(obj, app) {
		return nil // not ours; leave it alone
	}
	return client.IgnoreNotFound(r.Delete(ctx, obj))
}

func (r *Reconciler) setStatus(ctx context.Context, app *v1.Application, st v1.ApplicationStatus) error {
	if app.Status == st {
		return nil
	}
	app.Status = st
	err := r.Status().Update(ctx, app)
	if apierrors.IsConflict(err) {
		return errors.New("status conflict, requeue")
	}
	return err
}
