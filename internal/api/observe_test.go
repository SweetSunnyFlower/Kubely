package api

import (
	"net/http/httptest"
	"testing"

	corev1 "k8s.io/api/core/v1"
)

func TestWSToken(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Sec-WebSocket-Protocol", "kubely, bearer.abc.def")
	if got := wsToken(r); got != "abc.def" {
		t.Fatalf("wsToken = %q", got)
	}
}

func TestPickContainer(t *testing.T) {
	p := &corev1.Pod{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "sidecar"}, {Name: "app"}}}}
	if n, _ := pickContainer(p, ""); n != "app" {
		t.Fatalf("default = %s", n)
	}
	if n, ok := pickContainer(p, "sidecar"); !ok || n != "sidecar" {
		t.Fatal("explicit")
	}
	if _, ok := pickContainer(p, "nope"); ok {
		t.Fatal("unknown accepted")
	}
}
