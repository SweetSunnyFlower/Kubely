package observe

import (
	"context"
	"errors"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestOwnedBy(t *testing.T) {
	for name, want := range map[string]bool{"web": true, "web-preview": true, "web-5d9f-abcde": true, "webx": false, "api": false} {
		if ownedBy(name, "web") != want {
			t.Errorf("ownedBy(%q) != %v", name, want)
		}
	}
}

func TestToPodAndCheckPod(t *testing.T) {
	p := corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "web-1", Namespace: "prod",
			Labels:      map[string]string{InstanceLabel: "web", "rollouts-pod-template-hash": "abc"},
			Annotations: map[string]string{"kubely.io/release": "7"}},
		Status: corev1.PodStatus{Phase: corev1.PodRunning,
			Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
			ContainerStatuses: []corev1.ContainerStatus{{Name: "app", RestartCount: 2,
				State:                corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
				LastTerminationState: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Reason: "OOMKilled"}}}}},
	}
	got := toPod(p)
	if !got.Ready || got.Revision != "abc" || got.Release != "7" || got.Containers[0].Reason != "last: OOMKilled" {
		t.Fatalf("toPod = %+v", got)
	}
	other := corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "db-1", Namespace: "prod", Labels: map[string]string{InstanceLabel: "db"}}}
	cs := fake.NewClientset(&p, &other)
	if _, err := CheckPod(context.Background(), cs, "prod", "web", "web-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := CheckPod(context.Background(), cs, "prod", "web", "db-1"); !errors.Is(err, ErrNotOwned) {
		t.Fatalf("want ErrNotOwned, got %v", err)
	}
}
