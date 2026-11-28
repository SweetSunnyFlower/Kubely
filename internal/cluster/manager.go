// Package cluster builds and caches Kubernetes clients for registered clusters.
package cluster

import (
	"context"
	"fmt"
	"sync"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/kubely/kubely/internal/secret"
	"github.com/kubely/kubely/internal/store"
)

// ParseKubeconfig validates a kubeconfig and returns its REST config for the current context.
func ParseKubeconfig(kubeconfig []byte) (*rest.Config, error) {
	cfg, err := clientcmd.RESTConfigFromKubeConfig(kubeconfig)
	if err != nil {
		return nil, fmt.Errorf("invalid kubeconfig: %w", err)
	}
	// Exec/auth-provider plugins would run arbitrary binaries on the server.
	if cfg.ExecProvider != nil || cfg.AuthProvider != nil {
		return nil, fmt.Errorf("kubeconfig must use token or client-certificate auth; exec/auth-provider plugins are not allowed")
	}
	cfg.Timeout = 15 * time.Second
	cfg.QPS, cfg.Burst = 50, 100
	return cfg, nil
}

type entry struct {
	version time.Time
	client  kubernetes.Interface
	rest    *rest.Config
}

type Manager struct {
	store *store.Store
	box   *secret.Box
	mu    sync.Mutex
	cache map[int64]entry
}

func NewManager(st *store.Store, box *secret.Box) *Manager {
	return &Manager{store: st, box: box, cache: map[int64]entry{}}
}

// Client returns a cached clientset, rebuilding it when the cluster record changed.
func (m *Manager) Client(ctx context.Context, id int64) (kubernetes.Interface, *rest.Config, error) {
	c, err := m.store.GetCluster(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if e, ok := m.cache[id]; ok && e.version.Equal(c.UpdatedAt) {
		return e.client, e.rest, nil
	}
	kc, err := m.box.Open(c.KubeconfigEnc)
	if err != nil {
		return nil, nil, err
	}
	rc, err := ParseKubeconfig(kc)
	if err != nil {
		return nil, nil, err
	}
	cs, err := kubernetes.NewForConfig(rc)
	if err != nil {
		return nil, nil, err
	}
	m.cache[id] = entry{version: c.UpdatedAt, client: cs, rest: rc}
	return cs, rc, nil
}

func (m *Manager) Forget(id int64) {
	m.mu.Lock()
	delete(m.cache, id)
	m.mu.Unlock()
}

type Status struct {
	Reachable bool   `json:"reachable"`
	Version   string `json:"version,omitempty"`
	Nodes     int    `json:"nodes,omitempty"`
	Error     string `json:"error,omitempty"`
}

// Probe checks connectivity using a REST config.
func Probe(ctx context.Context, rc *rest.Config) Status {
	cs, err := kubernetes.NewForConfig(rc)
	if err != nil {
		return Status{Error: err.Error()}
	}
	return ProbeClient(ctx, cs)
}

func ProbeClient(ctx context.Context, cs kubernetes.Interface) Status {
	v, err := cs.Discovery().ServerVersion()
	if err != nil {
		return Status{Error: err.Error()}
	}
	st := Status{Reachable: true, Version: v.GitVersion}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if nodes, err := cs.CoreV1().Nodes().List(ctx, metav1.ListOptions{}); err == nil {
		st.Nodes = len(nodes.Items)
	}
	return st
}
