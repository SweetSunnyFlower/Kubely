// Package registry defines the provider-agnostic interface for container image
// registries (Harbor, Docker Registry v2, ACR, ECR, ...). Concrete providers
// register a Factory in their init().
package registry

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"sync"
	"time"
)

type Repository struct {
	Name string `json:"name"` // e.g. "project/app"
}

type Tag struct {
	Name     string    `json:"name"`
	Digest   string    `json:"digest"`
	PushedAt time.Time `json:"pushedAt"`
}

// PushCredentials are handed to build jobs (e.g. Kaniko) as a docker config.
type PushCredentials struct {
	Server   string `json:"server"`
	Username string `json:"username"`
	Password string `json:"password"`
}

type Provider interface {
	Name() string
	Ping(ctx context.Context) error
	// Host is the registry host used in image references, e.g. "harbor.example.com".
	Host() string
	ListRepositories(ctx context.Context, project string) ([]Repository, error)
	ListTags(ctx context.Context, repo string) ([]Tag, error)
	// ImageRef builds a full image reference for repo:tag.
	ImageRef(repo, tag string) string
	PushCredentials(ctx context.Context) (*PushCredentials, error)
}

type Factory func(config json.RawMessage) (Provider, error)

var (
	mu        sync.RWMutex
	factories = map[string]Factory{}
)

func Register(name string, f Factory) {
	mu.Lock()
	defer mu.Unlock()
	if _, dup := factories[name]; dup {
		panic("registry: provider registered twice: " + name)
	}
	factories[name] = f
}

func New(name string, config json.RawMessage) (Provider, error) {
	mu.RLock()
	f, ok := factories[name]
	mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("registry: unknown provider %q", name)
	}
	return f(config)
}

func Providers() []string {
	mu.RLock()
	defer mu.RUnlock()
	out := make([]string, 0, len(factories))
	for k := range factories {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
