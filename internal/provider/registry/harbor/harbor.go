// Package harbor implements registry.Provider against the Harbor v2.0 API.
package harbor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/kubely/kubely/internal/provider/registry"
)

func init() { registry.Register("harbor", New) }

type Config struct {
	URL      string `json:"url"` // e.g. https://harbor.example.com
	Username string `json:"username"`
	Password string `json:"password"` // robot account secret recommended
	Insecure bool   `json:"insecure,omitempty"`
}

type Harbor struct {
	cfg  Config
	base *url.URL
	hc   *http.Client
}

func New(raw json.RawMessage) (registry.Provider, error) {
	var c Config
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("harbor: bad config: %w", err)
	}
	if c.URL == "" {
		return nil, errors.New("harbor: url is required")
	}
	u, err := url.Parse(strings.TrimRight(c.URL, "/"))
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("harbor: invalid url %q", c.URL)
	}
	return &Harbor{cfg: c, base: u, hc: &http.Client{Timeout: 15 * time.Second}}, nil
}

func (h *Harbor) Name() string { return "harbor" }
func (h *Harbor) Host() string { return h.base.Host }

func (h *Harbor) ImageRef(repo, tag string) string {
	return fmt.Sprintf("%s/%s:%s", h.base.Host, repo, tag)
}

func (h *Harbor) PushCredentials(context.Context) (*registry.PushCredentials, error) {
	return &registry.PushCredentials{Server: h.base.Host, Username: h.cfg.Username, Password: h.cfg.Password}, nil
}

func (h *Harbor) get(ctx context.Context, path string, q url.Values, out any) error {
	u := *h.base
	u.Path += "/api/v2.0" + path
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return err
	}
	if h.cfg.Username != "" {
		req.SetBasicAuth(h.cfg.Username, h.cfg.Password)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := h.hc.Do(req)
	if err != nil {
		return fmt.Errorf("harbor: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("harbor: GET %s: %s", path, resp.Status)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (h *Harbor) Ping(ctx context.Context) error {
	// /users/current verifies credentials; fall back to /ping for anonymous.
	if h.cfg.Username != "" {
		return h.get(ctx, "/users/current", nil, nil)
	}
	return h.get(ctx, "/ping", nil, nil)
}

func (h *Harbor) ListRepositories(ctx context.Context, project string) ([]registry.Repository, error) {
	var items []struct {
		Name string `json:"name"`
	}
	q := url.Values{"page_size": {"100"}}
	if err := h.get(ctx, "/projects/"+url.PathEscape(project)+"/repositories", q, &items); err != nil {
		return nil, err
	}
	out := make([]registry.Repository, len(items))
	for i, it := range items {
		out[i] = registry.Repository{Name: it.Name}
	}
	return out, nil
}

// ListTags expects repo as "project/name[/more]".
func (h *Harbor) ListTags(ctx context.Context, repo string) ([]registry.Tag, error) {
	project, name, ok := strings.Cut(repo, "/")
	if !ok {
		return nil, fmt.Errorf("harbor: repo must be project/name, got %q", repo)
	}
	// Harbor requires nested repo names to be double URL-encoded.
	path := fmt.Sprintf("/projects/%s/repositories/%s/artifacts",
		url.PathEscape(project), url.PathEscape(url.PathEscape(name)))
	var arts []struct {
		Digest   string    `json:"digest"`
		PushTime time.Time `json:"push_time"`
		Tags     []struct {
			Name string `json:"name"`
		} `json:"tags"`
	}
	q := url.Values{"page_size": {"100"}, "with_tag": {"true"}, "sort": {"-push_time"}}
	if err := h.get(ctx, path, q, &arts); err != nil {
		return nil, err
	}
	var out []registry.Tag
	for _, a := range arts {
		for _, t := range a.Tags {
			out = append(out, registry.Tag{Name: t.Name, Digest: a.Digest, PushedAt: a.PushTime})
		}
	}
	return out, nil
}
