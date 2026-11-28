// Package gitlab implements git.Provider for gitlab.com and self-managed GitLab (API v4).
package gitlab

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	gitp "github.com/kubely/kubely/internal/provider/git"
)

func init() { gitp.Register("gitlab", New) }

type Config struct {
	URL           string `json:"url"`           // e.g. https://gitlab.com
	Token         string `json:"token"`         // PAT / project / group access token with read_api, read_repository
	WebhookSecret string `json:"webhookSecret"` // "Secret token" configured on the GitLab webhook
}

type GitLab struct {
	cfg  Config
	base string
	hc   *http.Client
}

// Nested groups are allowed: group/sub/project.
var repoName = regexp.MustCompile(`^[A-Za-z0-9_.-]+(/[A-Za-z0-9_.-]+)+$`)

func New(raw json.RawMessage) (gitp.Provider, error) {
	var c Config
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("gitlab: bad config: %w", err)
	}
	if c.URL == "" {
		c.URL = "https://gitlab.com"
	}
	u, err := url.Parse(c.URL)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, fmt.Errorf("gitlab: invalid url %q", c.URL)
	}
	if c.Token == "" {
		return nil, errors.New("gitlab: token is required")
	}
	return &GitLab{cfg: c, base: strings.TrimRight(c.URL, "/") + "/api/v4", hc: &http.Client{Timeout: 15 * time.Second}}, nil
}

func (g *GitLab) Name() string { return "gitlab" }

func (g *GitLab) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.base+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("PRIVATE-TOKEN", g.cfg.Token)
	resp, err := g.hc.Do(req)
	if err != nil {
		return fmt.Errorf("gitlab: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("gitlab: GET %s: %s", path, resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func projectPath(repo string) (string, error) {
	if !repoName.MatchString(repo) {
		return "", fmt.Errorf("gitlab: repo must be group/project, got %q", repo)
	}
	return "/projects/" + url.PathEscape(repo), nil
}

func (g *GitLab) Ping(ctx context.Context) error {
	var u struct{ Username string }
	return g.get(ctx, "/user", &u)
}

type apiProject struct {
	ID                int64  `json:"id"`
	PathWithNamespace string `json:"path_with_namespace"`
	HTTPURLToRepo     string `json:"http_url_to_repo"`
	WebURL            string `json:"web_url"`
	DefaultBranch     string `json:"default_branch"`
}

func (p apiProject) conv() gitp.Repository {
	return gitp.Repository{ID: fmt.Sprint(p.ID), FullName: p.PathWithNamespace, CloneURL: p.HTTPURLToRepo,
		WebURL: p.WebURL, DefaultBranch: p.DefaultBranch}
}

func (g *GitLab) ListRepositories(ctx context.Context, search string) ([]gitp.Repository, error) {
	q := url.Values{"membership": {"true"}, "per_page": {"100"}, "order_by": {"last_activity_at"}, "simple": {"true"}}
	if search != "" {
		q.Set("search", search)
	}
	var ps []apiProject
	if err := g.get(ctx, "/projects?"+q.Encode(), &ps); err != nil {
		return nil, err
	}
	out := make([]gitp.Repository, len(ps))
	for i, p := range ps {
		out[i] = p.conv()
	}
	return out, nil
}

func (g *GitLab) GetRepository(ctx context.Context, repo string) (*gitp.Repository, error) {
	p, err := projectPath(repo)
	if err != nil {
		return nil, err
	}
	var r apiProject
	if err := g.get(ctx, p, &r); err != nil {
		return nil, err
	}
	out := r.conv()
	return &out, nil
}

func (g *GitLab) ListBranches(ctx context.Context, repo string) ([]gitp.Branch, error) {
	p, err := projectPath(repo)
	if err != nil {
		return nil, err
	}
	var bs []struct {
		Name   string `json:"name"`
		Commit struct {
			ID string `json:"id"`
		} `json:"commit"`
	}
	if err := g.get(ctx, p+"/repository/branches?per_page=100", &bs); err != nil {
		return nil, err
	}
	out := make([]gitp.Branch, len(bs))
	for i, b := range bs {
		out[i] = gitp.Branch{Name: b.Name, CommitSHA: b.Commit.ID}
	}
	return out, nil
}

func (g *GitLab) GetCommit(ctx context.Context, repo, ref string) (*gitp.Commit, error) {
	p, err := projectPath(repo)
	if err != nil {
		return nil, err
	}
	var c struct {
		ID         string    `json:"id"`
		Message    string    `json:"message"`
		AuthorName string    `json:"author_name"`
		CreatedAt  time.Time `json:"created_at"`
	}
	if err := g.get(ctx, p+"/repository/commits/"+url.PathEscape(ref), &c); err != nil {
		return nil, err
	}
	return &gitp.Commit{SHA: c.ID, Message: c.Message, Author: c.AuthorName, Timestamp: c.CreatedAt}, nil
}

// CloneCredentials: GitLab accepts any username with a token as password.
func (g *GitLab) CloneCredentials(context.Context) (string, string, error) {
	return "oauth2", g.cfg.Token, nil
}

const zeroSHA = "0000000000000000000000000000000000000000"

// ParseWebhook verifies X-Gitlab-Token (GitLab sends the shared secret verbatim).
func (g *GitLab) ParseWebhook(r *http.Request) (*gitp.PushEvent, error) {
	if g.cfg.WebhookSecret == "" {
		return nil, errors.New("gitlab: webhookSecret not configured")
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Gitlab-Token")), []byte(g.cfg.WebhookSecret)) != 1 {
		return nil, gitp.ErrBadSignature
	}
	if ev := r.Header.Get("X-Gitlab-Event"); ev != "Push Hook" && ev != "Tag Push Hook" {
		return nil, nil
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 10<<20))
	if err != nil {
		return nil, err
	}
	var p struct {
		Ref      string `json:"ref"`
		After    string `json:"after"`
		UserName string `json:"user_username"`
		Project  struct {
			PathWithNamespace string `json:"path_with_namespace"`
		} `json:"project"`
	}
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, fmt.Errorf("gitlab: bad payload: %w", err)
	}
	if p.After == "" || p.After == zeroSHA {
		return nil, nil // branch/tag deletion
	}
	return &gitp.PushEvent{Repository: p.Project.PathWithNamespace, Ref: p.Ref, CommitSHA: p.After, Pusher: p.UserName}, nil
}
