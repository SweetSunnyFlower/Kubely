// Package observe reads live runtime state (pods, events, logs, metrics) and
// opens exec sessions for one kubely Application in one namespace.
package observe

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/httpstream"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"
)

// InstanceLabel is set on every pod the operator creates for an app.
const InstanceLabel = "app.kubernetes.io/instance"

func selector(app string) string { return InstanceLabel + "=" + app }

type Container struct {
	Name     string `json:"name"`
	Image    string `json:"image"`
	Ready    bool   `json:"ready"`
	Restarts int32  `json:"restarts"`
	State    string `json:"state"`  // running | waiting | terminated
	Reason   string `json:"reason"` // e.g. CrashLoopBackOff, OOMKilled
	// Usage from metrics-server, empty if unavailable.
	CPU    string `json:"cpu,omitempty"`
	Memory string `json:"memory,omitempty"`
}

type Pod struct {
	Name       string      `json:"name"`
	Phase      string      `json:"phase"`
	Ready      bool        `json:"ready"`
	Node       string      `json:"node"`
	IP         string      `json:"ip"`
	Release    string      `json:"release"`
	Revision   string      `json:"revision"` // ReplicaSet hash, distinguishes stable vs canary
	CreatedAt  time.Time   `json:"createdAt"`
	Containers []Container `json:"containers"`
}

func containerState(s corev1.ContainerState) (string, string) {
	switch {
	case s.Running != nil:
		return "running", ""
	case s.Waiting != nil:
		return "waiting", s.Waiting.Reason
	case s.Terminated != nil:
		return "terminated", s.Terminated.Reason
	}
	return "unknown", ""
}

func toPod(p corev1.Pod) Pod {
	out := Pod{Name: p.Name, Phase: string(p.Status.Phase), Node: p.Spec.NodeName, IP: p.Status.PodIP,
		Release: p.Annotations["kubely.io/release"], CreatedAt: p.CreationTimestamp.Time,
		Revision: p.Labels["pod-template-hash"]}
	if h := p.Labels["rollouts-pod-template-hash"]; h != "" {
		out.Revision = h
	}
	if p.DeletionTimestamp != nil {
		out.Phase = "Terminating"
	}
	for _, c := range p.Status.Conditions {
		if c.Type == corev1.PodReady {
			out.Ready = c.Status == corev1.ConditionTrue
		}
	}
	for _, cs := range p.Status.ContainerStatuses {
		st, reason := containerState(cs.State)
		if reason == "" && cs.LastTerminationState.Terminated != nil && cs.RestartCount > 0 {
			reason = "last: " + cs.LastTerminationState.Terminated.Reason
		}
		out.Containers = append(out.Containers, Container{Name: cs.Name, Image: cs.Image, Ready: cs.Ready,
			Restarts: cs.RestartCount, State: st, Reason: reason})
	}
	return out
}

// Pods lists the app's pods, newest first, with best-effort metrics.
func Pods(ctx context.Context, cs kubernetes.Interface, rc *rest.Config, ns, app string) ([]Pod, error) {
	list, err := cs.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{LabelSelector: selector(app)})
	if err != nil {
		return nil, err
	}
	out := make([]Pod, 0, len(list.Items))
	for _, p := range list.Items {
		out = append(out, toPod(p))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	addMetrics(ctx, rc, ns, app, out)
	return out, nil
}

var podMetricsGVR = schema.GroupVersionResource{Group: "metrics.k8s.io", Version: "v1beta1", Resource: "pods"}

// addMetrics fills CPU/memory from metrics-server; silently skipped if absent.
func addMetrics(ctx context.Context, rc *rest.Config, ns, app string, pods []Pod) {
	dc, err := dynamic.NewForConfig(rc)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	list, err := dc.Resource(podMetricsGVR).Namespace(ns).List(ctx, metav1.ListOptions{LabelSelector: selector(app)})
	if err != nil {
		return
	}
	usage := map[string]map[string]any{} // pod/container -> usage
	for _, m := range list.Items {
		cs, _ := m.Object["containers"].([]any)
		for _, c := range cs {
			cm, _ := c.(map[string]any)
			u, _ := cm["usage"].(map[string]any)
			usage[m.GetName()+"/"+fmt.Sprint(cm["name"])] = u
		}
	}
	for i := range pods {
		for j := range pods[i].Containers {
			c := &pods[i].Containers[j]
			u := usage[pods[i].Name+"/"+c.Name]
			if u == nil {
				continue
			}
			if q, err := resource.ParseQuantity(fmt.Sprint(u["cpu"])); err == nil {
				c.CPU = fmt.Sprintf("%dm", q.MilliValue())
			}
			if q, err := resource.ParseQuantity(fmt.Sprint(u["memory"])); err == nil {
				c.Memory = fmt.Sprintf("%dMi", q.Value()/(1024*1024))
			}
		}
	}
}

type Event struct {
	Type    string    `json:"type"`
	Reason  string    `json:"reason"`
	Object  string    `json:"object"`
	Message string    `json:"message"`
	Count   int32     `json:"count"`
	LastAt  time.Time `json:"lastAt"`
}

// ownedBy reports whether an object name belongs to the app: the app itself,
// its preview Service, or its ReplicaSets/pods (name-<hash>[-<suffix>]).
func ownedBy(name, app string) bool {
	return name == app || strings.HasPrefix(name, app+"-")
}

// Events returns recent events for the app's objects, newest first.
func Events(ctx context.Context, cs kubernetes.Interface, ns, app string) ([]Event, error) {
	list, err := cs.CoreV1().Events(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	var out []Event
	for _, e := range list.Items {
		if !ownedBy(e.InvolvedObject.Name, app) {
			continue
		}
		last := e.LastTimestamp.Time
		if last.IsZero() {
			last = e.EventTime.Time
		}
		if last.IsZero() {
			last = e.CreationTimestamp.Time
		}
		out = append(out, Event{Type: e.Type, Reason: e.Reason, Message: e.Message, Count: e.Count, LastAt: last,
			Object: e.InvolvedObject.Kind + "/" + e.InvolvedObject.Name})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LastAt.After(out[j].LastAt) })
	if len(out) > 200 {
		out = out[:200]
	}
	return out, nil
}

// ErrNotOwned means the pod exists but does not belong to the app.
var ErrNotOwned = fmt.Errorf("pod does not belong to this app")

// CheckPod verifies pod belongs to app so callers can't reach arbitrary pods.
func CheckPod(ctx context.Context, cs kubernetes.Interface, ns, app, pod string) (*corev1.Pod, error) {
	p, err := cs.CoreV1().Pods(ns).Get(ctx, pod, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	if p.Labels[InstanceLabel] != app {
		return nil, ErrNotOwned
	}
	return p, nil
}

type LogOptions struct {
	Container string
	Follow    bool
	Previous  bool
	TailLines int64
}

func Logs(ctx context.Context, cs kubernetes.Interface, ns, pod string, o LogOptions) (io.ReadCloser, error) {
	opts := &corev1.PodLogOptions{Container: o.Container, Follow: o.Follow, Previous: o.Previous, Timestamps: false}
	if o.TailLines > 0 {
		opts.TailLines = &o.TailLines
	}
	return cs.CoreV1().Pods(ns).GetLogs(pod, opts).Stream(ctx)
}

// Exec runs an interactive TTY command in the container, preferring the
// WebSocket exec protocol and falling back to SPDY on older API servers.
func Exec(ctx context.Context, cs kubernetes.Interface, rc *rest.Config, ns, pod, container string,
	cmd []string, stdin io.Reader, stdout io.Writer, sizes remotecommand.TerminalSizeQueue) error {
	req := cs.CoreV1().RESTClient().Post().Resource("pods").Namespace(ns).Name(pod).SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{Container: container, Command: cmd,
			Stdin: true, Stdout: true, Stderr: false, TTY: true}, scheme.ParameterCodec)
	ws, err := remotecommand.NewWebSocketExecutor(rc, http.MethodGet, req.URL().String())
	if err != nil {
		return err
	}
	spdy, err := remotecommand.NewSPDYExecutor(rc, http.MethodPost, req.URL())
	if err != nil {
		return err
	}
	ex, err := remotecommand.NewFallbackExecutor(ws, spdy, func(err error) bool {
		return httpstream.IsUpgradeFailure(err) || httpstream.IsHTTPSProxyError(err)
	})
	if err != nil {
		return err
	}
	return ex.StreamWithContext(ctx, remotecommand.StreamOptions{
		Stdin: stdin, Stdout: stdout, Tty: true, TerminalSizeQueue: sizes})
}

// IsNotFound is re-exported for handlers.
func IsNotFound(err error) bool { return apierrors.IsNotFound(err) }
