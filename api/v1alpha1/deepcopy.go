package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// Hand-written deepcopy (equivalent to controller-gen output) to avoid a codegen step.

func (in *ApplicationSpec) DeepCopyInto(out *ApplicationSpec) {
	*out = *in
	if in.Replicas != nil {
		r := *in.Replicas
		out.Replicas = &r
	}
	if in.Env != nil {
		out.Env = make([]corev1.EnvVar, len(in.Env))
		for i := range in.Env {
			in.Env[i].DeepCopyInto(&out.Env[i])
		}
	}
	in.Resources.DeepCopyInto(&out.Resources)
	if in.Ingress != nil {
		ing := *in.Ingress
		out.Ingress = &ing
	}
	if in.Strategy != nil {
		out.Strategy = in.Strategy.DeepCopy()
	}
}

func (in *Strategy) DeepCopy() *Strategy {
	if in == nil {
		return nil
	}
	out := *in
	if in.Steps != nil {
		out.Steps = make([]CanaryStep, len(in.Steps))
		for i, st := range in.Steps {
			if st.SetWeight != nil {
				w := *st.SetWeight
				out.Steps[i].SetWeight = &w
			}
			if st.Pause != nil {
				p := *st.Pause
				out.Steps[i].Pause = &p
			}
		}
	}
	if in.TrafficRouting != nil {
		tr := *in.TrafficRouting
		tr.Gateways = append([]string(nil), in.TrafficRouting.Gateways...)
		tr.Hosts = append([]string(nil), in.TrafficRouting.Hosts...)
		out.TrafficRouting = &tr
	}
	return &out
}

func (in *Application) DeepCopyInto(out *Application) {
	*out = *in
	out.TypeMeta = in.TypeMeta
	in.ObjectMeta.DeepCopyInto(&out.ObjectMeta)
	in.Spec.DeepCopyInto(&out.Spec)
	out.Status = in.Status
}

func (in *Application) DeepCopy() *Application {
	if in == nil {
		return nil
	}
	out := new(Application)
	in.DeepCopyInto(out)
	return out
}

func (in *Application) DeepCopyObject() runtime.Object { return in.DeepCopy() }

func (in *ApplicationList) DeepCopyInto(out *ApplicationList) {
	*out = *in
	out.TypeMeta = in.TypeMeta
	in.ListMeta.DeepCopyInto(&out.ListMeta)
	if in.Items != nil {
		out.Items = make([]Application, len(in.Items))
		for i := range in.Items {
			in.Items[i].DeepCopyInto(&out.Items[i])
		}
	}
}

func (in *ApplicationList) DeepCopy() *ApplicationList {
	if in == nil {
		return nil
	}
	out := new(ApplicationList)
	in.DeepCopyInto(out)
	return out
}

func (in *ApplicationList) DeepCopyObject() runtime.Object { return in.DeepCopy() }
