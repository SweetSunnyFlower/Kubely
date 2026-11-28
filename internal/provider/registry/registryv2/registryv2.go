// Package registryv2 implements registry.Provider against the OCI Distribution
// (Docker Registry HTTP API v2). It works with Docker Registry, Distribution,
// Azure Container Registry, GHCR, Quay, Nexus, and is reused by the ECR provider.
package registryv2

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/kubely/kubely/internal/provider/registry"
)

func init() {
	registry.Register("registry", New)
	// ACR speaks plain v2 with basic or token auth (admin user, service principal, or token).
	registry.Register("acr", func(raw json.RawMessage) (registry.Provider, error) {
		p, err := New(raw)
		if err != nil {
			return nil, err
		}
		p.(*Client).name = "acr"
		return p, nil
	})
}

type Config struct {
	URL      string `json:"url"` // e.g. https://registry.example.com or https://myreg.azurecr.io
	Username string `json:"username"`
	Password string `json:"password"`
}

// CredentialFunc supplies basic-auth credentials per request, allowing
// providers with short-lived tokens (ECR) to refresh them.
type CredentialFunc func(ctx context.Context) (username, password string, err error)

type Client struct {
	name  string
	base  *url.URL
	creds CredentialFunc
	hc    *http.Client

	mu     sync.Mutex
	tokens map[string]string // scope -> bearer token
}

func New(raw json.RawMessage) (registry.Provider, error) {
	var c Config
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("registry: bad config: %w", err)
	}
	return NewClient("registry", c.URL, func(context.Context) (string, string, error) {
		return c.Username, c.Password, nil
	})
}

func NewClient(name, rawURL string, creds CredentialFunc) (*Client, error) {
	if !strings.Contains(rawURL, "://") {
		rawURL = "https://" + rawURL
	}
	u, err := url.Parse(strings.TrimRight(rawURL, "/"))
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("%s: invalid url %q", name, rawURL)
	}
	return &Client{name: name, base: u, creds: creds, hc: &http.Client{Timeout: 15 * time.Second},
		tokens: map[string]string{}}, nil
}

func (c *Client) Name() string { return c.name }
func (c *Client) Host() string { return c.base.Host }

func (c *Client) ImageRef(repo, tag string) string { return fmt.Sprintf("%s/%s:%s", c.base.Host, repo, tag) }

func (c *Client) PushCredentials(ctx context.Context) (*registry.PushCredentials, error) {
	u, p, err := c.creds(ctx)
	if err != nil {
		return nil, err
	}
	return &registry.PushCredentials{Server: c.base.Host, Username: u, Password: p}, nil
}

var challengeParam = regexp.MustCompile(`(\w+)="([^"]*)"`)

// do performs a GET, handling the Bearer token challenge flow.
func (c *Client) do(ctx context.Context, path string, out any) (*http.Response, error) {
	u := *c.base
	u.Path += path
	if i := strings.IndexByte(path, '?'); i >= 0 {
		u.Path, u.RawQuery = c.base.Path+path[:i], path[i+1:]
	}
	send := func(auth string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		return c.hc.Do(req)
	}
	scope := scopeFor(path)
	c.mu.Lock()
	tok := c.tokens[scope]
	c.mu.Unlock()
	auth := ""
	if tok != "" {
		auth = "Bearer " + tok
	}
	resp, err := send(auth)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", c.name, err)
	}
	if resp.StatusCode == http.StatusUnauthorized {
		ch := resp.Header.Get("WWW-Authenticate")
		resp.Body.Close()
		auth, err = c.authorize(ctx, ch, scope)
		if err != nil {
			return nil, err
		}
		if resp, err = send(auth); err != nil {
			return nil, fmt.Errorf("%s: %w", c.name, err)
		}
	}
	if resp.StatusCode >= 300 {
		resp.Body.Close()
		return nil, fmt.Errorf("%s: GET %s: %s", c.name, path, resp.Status)
	}
	if out != nil {
		defer resp.Body.Close()
		return resp, json.NewDecoder(resp.Body).Decode(out)
	}
	resp.Body.Close()
	return resp, nil
}

func scopeFor(path string) string {
	if rest, ok := strings.CutPrefix(path, "/v2/"); ok {
		if i := strings.Index(rest, "/tags/"); i > 0 {
			return "repository:" + rest[:i] + ":pull"
		}
		if strings.HasPrefix(rest, "_catalog") {
			return "registry:catalog:*"
		}
	}
	return ""
}

func (c *Client) authorize(ctx context.Context, challenge, scope string) (string, error) {
	user, pass, err := c.creds(ctx)
	if err != nil {
		return "", err
	}
	scheme, params, _ := strings.Cut(challenge, " ")
	switch strings.ToLower(scheme) {
	case "basic":
		req, _ := http.NewRequest("GET", "/", nil)
		req.SetBasicAuth(user, pass)
		return req.Header.Get("Authorization"), nil
	case "bearer":
	default:
		return "", fmt.Errorf("%s: unsupported auth challenge %q", c.name, challenge)
	}
	p := map[string]string{}
	for _, m := range challengeParam.FindAllStringSubmatch(params, -1) {
		p[m[1]] = m[2]
	}
	realm, err := url.Parse(p["realm"])
	if err != nil || (realm.Scheme != "https" && realm.Scheme != "http") {
		return "", fmt.Errorf("%s: bad token realm %q", c.name, p["realm"])
	}
	q := realm.Query()
	if p["service"] != "" {
		q.Set("service", p["service"])
	}
	if scope != "" {
		q.Set("scope", scope)
	} else if p["scope"] != "" {
		q.Set("scope", p["scope"])
	}
	realm.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, realm.String(), nil)
	if err != nil {
		return "", err
	}
	if user != "" {
		req.SetBasicAuth(user, pass)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return "", fmt.Errorf("%s: token: %w", c.name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("%s: token: %s", c.name, resp.Status)
	}
	var t struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&t); err != nil {
		return "", err
	}
	tok := t.Token
	if tok == "" {
		tok = t.AccessToken
	}
	if tok == "" {
		return "", errors.New(c.name + ": empty token")
	}
	c.mu.Lock()
	c.tokens[scope] = tok
	c.mu.Unlock()
	return "Bearer " + tok, nil
}

func (c *Client) Ping(ctx context.Context) error {
	_, err := c.do(ctx, "/v2/", nil)
	return err
}

// ListRepositories uses the catalog API (not all registries allow it) and
// filters by the project prefix.
func (c *Client) ListRepositories(ctx context.Context, project string) ([]registry.Repository, error) {
	var res struct {
		Repositories []string `json:"repositories"`
	}
	if _, err := c.do(ctx, "/v2/_catalog?n=1000", &res); err != nil {
		return nil, err
	}
	out := []registry.Repository{}
	for _, r := range res.Repositories {
		if project == "" || strings.HasPrefix(r, project+"/") {
			out = append(out, registry.Repository{Name: r})
		}
	}
	return out, nil
}

var repoName = regexp.MustCompile(`^[a-z0-9]+([._-][a-z0-9]+)*(/[a-z0-9]+([._-][a-z0-9]+)*)*$`)

// ListTags returns tag names; the v2 API has no digest/push time in the tag list.
func (c *Client) ListTags(ctx context.Context, repo string) ([]registry.Tag, error) {
	if !repoName.MatchString(repo) {
		return nil, fmt.Errorf("%s: invalid repository %q", c.name, repo)
	}
	var res struct {
		Tags []string `json:"tags"`
	}
	if _, err := c.do(ctx, "/v2/"+repo+"/tags/list?n=1000", &res); err != nil {
		return nil, err
	}
	out := make([]registry.Tag, len(res.Tags))
	for i, t := range res.Tags {
		out[i] = registry.Tag{Name: t}
	}
	return out, nil
}
