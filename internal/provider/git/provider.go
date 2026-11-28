// Package git defines the provider-agnostic interface for source code hosts
// (GitLab, GitHub, Gitea, iCode, ...). Concrete providers register a Factory
// in their init() and are instantiated from an integration's stored config.
package git

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"sync"
	"time"
)

type Repository struct {
	ID            string `json:"id"`
	FullName      string `json:"fullName"` // e.g. "group/sub/project"
	CloneURL      string `json:"cloneUrl"`
	WebURL        string `json:"webUrl"`
	DefaultBranch string `json:"defaultBranch"`
}

type Branch struct {
	Name      string `json:"name"`
	CommitSHA string `json:"commitSha"`
}

type Commit struct {
	SHA       string    `json:"sha"`
	Message   string    `json:"message"`
	Author    string    `json:"author"`
	Timestamp time.Time `json:"timestamp"`
}

// PushEvent is the normalized form of a provider webhook push payload.
type PushEvent struct {
	Repository string `json:"repository"` // FullName
	Ref        string `json:"ref"`        // e.g. refs/heads/main
	CommitSHA  string `json:"commitSha"`
	Pusher     string `json:"pusher"`
}

// ErrBadSignature is returned by ParseWebhook when verification fails.
var ErrBadSignature = errors.New("webhook signature verification failed")

// Provider is implemented by every git host integration.
type Provider interface {
	// Name returns the provider type, e.g. "gitlab".
	Name() string
	// Ping validates connectivity and credentials.
	Ping(ctx context.Context) error
	ListRepositories(ctx context.Context, search string) ([]Repository, error)
	GetRepository(ctx context.Context, repo string) (*Repository, error)
	ListBranches(ctx context.Context, repo string) ([]Branch, error)
	GetCommit(ctx context.Context, repo, ref string) (*Commit, error)
	// CloneCredentials returns HTTP basic credentials for cloning over HTTPS.
	CloneCredentials(ctx context.Context) (username, password string, err error)
	// ParseWebhook verifies the request signature/token and normalizes the payload.
	// It returns (nil, nil) for events that are not pushes.
	ParseWebhook(r *http.Request) (*PushEvent, error)
}

// Factory builds a Provider from provider-specific JSON config.
type Factory func(config json.RawMessage) (Provider, error)

var (
	mu        sync.RWMutex
	factories = map[string]Factory{}
)

func Register(name string, f Factory) {
	mu.Lock()
	defer mu.Unlock()
	if _, dup := factories[name]; dup {
		panic("git: provider registered twice: " + name)
	}
	factories[name] = f
}

func New(name string, config json.RawMessage) (Provider, error) {
	mu.RLock()
	f, ok := factories[name]
	mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("git: unknown provider %q", name)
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
