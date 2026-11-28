// Package gitea implements git.Provider for Gitea and Forgejo (API v1).
package gitea

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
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

func init() { gitp.Register("gitea", New) }

type Config struct {
	URL           string `json:"url"` // e.g. https://gitea.example.com
	Username      string `json:"username"`
	Token         string `json:"token"`         // access token with read:repository
	WebhookSecret string `json:"webhookSecret"` // HMAC secret on the Gitea webhook
}

type Gitea struct {
	cfg  Config
	base string
	hc   *http.Client
}

var repoName = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

func New(raw json.RawMessage) (gitp.Provider, error) {
	var c Config
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("gitea: bad config: %w", err)
	}
	u, err := url.Parse(c.URL)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, fmt.Errorf("gitea: invalid url %q", c.URL)
	}
	if c.Token == "" {
		return nil, errors.New("gitea: token is required")
	}
	return &Gitea{cfg: c, base: strings.TrimRight(c.URL, "/") + "/api/v1", hc: &http.Client{Timeout: 15 * time.Second}}, nil
}

func (g *Gitea) Name() string { return "gitea" }

func (g *Gitea) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.base+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "token "+g.cfg.Token)
	req.Header.Set("Accept", "application/json")
	resp, err := g.hc.Do(req)
	if err != nil {
		return fmt.Errorf("gitea: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("gitea: GET %s: %s", path, resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func repoPath(repo string) (string, error) {
	if !repoName.MatchString(repo) {
		return "", fmt.Errorf("gitea: repo must be owner/name, got %q", repo)
	}
	return "/repos/" + repo, nil
}

func (g *Gitea) Ping(ctx context.Context) error {
	var u struct{ Login string }
	return g.get(ctx, "/user", &u)
}

type apiRepo struct {
	ID            int64  `json:"id"`
	FullName      string `json:"full_name"`
	CloneURL      string `json:"clone_url"`
	HTMLURL       string `json:"html_url"`
	DefaultBranch string `json:"default_branch"`
}

func (r apiRepo) conv() gitp.Repository {
	return gitp.Repository{ID: fmt.Sprint(r.ID), FullName: r.FullName, CloneURL: r.CloneURL,
		WebURL: r.HTMLURL, DefaultBranch: r.DefaultBranch}
}

func (g *Gitea) ListRepositories(ctx context.Context, search string) ([]gitp.Repository, error) {
	q := url.Values{"limit": {"50"}}
	if search != "" {
		q.Set("q", search)
	}
	var res struct {
		Data []apiRepo `json:"data"`
	}
	if err := g.get(ctx, "/repos/search?"+q.Encode(), &res); err != nil {
		return nil, err
	}
	out := make([]gitp.Repository, len(res.Data))
	for i, r := range res.Data {
		out[i] = r.conv()
	}
	return out, nil
}

func (g *Gitea) GetRepository(ctx context.Context, repo string) (*gitp.Repository, error) {
	p, err := repoPath(repo)
	if err != nil {
		return nil, err
	}
	var r apiRepo
	if err := g.get(ctx, p, &r); err != nil {
		return nil, err
	}
	out := r.conv()
	return &out, nil
}

func (g *Gitea) ListBranches(ctx context.Context, repo string) ([]gitp.Branch, error) {
	p, err := repoPath(repo)
	if err != nil {
		return nil, err
	}
	var bs []struct {
		Name   string `json:"name"`
		Commit struct {
			ID string `json:"id"`
		} `json:"commit"`
	}
	if err := g.get(ctx, p+"/branches?limit=100", &bs); err != nil {
		return nil, err
	}
	out := make([]gitp.Branch, len(bs))
	for i, b := range bs {
		out[i] = gitp.Branch{Name: b.Name, CommitSHA: b.Commit.ID}
	}
	return out, nil
}

func (g *Gitea) GetCommit(ctx context.Context, repo, ref string) (*gitp.Commit, error) {
	p, err := repoPath(repo)
	if err != nil {
		return nil, err
	}
	var c struct {
		SHA    string `json:"sha"`
		Commit struct {
			Message string `json:"message"`
			Author  struct {
				Name string    `json:"name"`
				Date time.Time `json:"date"`
			} `json:"author"`
		} `json:"commit"`
	}
	if err := g.get(ctx, p+"/git/commits/"+url.PathEscape(ref), &c); err != nil {
		return nil, err
	}
	return &gitp.Commit{SHA: c.SHA, Message: c.Commit.Message, Author: c.Commit.Author.Name, Timestamp: c.Commit.Author.Date}, nil
}

func (g *Gitea) CloneCredentials(context.Context) (string, string, error) {
	user := g.cfg.Username
	if user == "" {
		user = "kubely"
	}
	return user, g.cfg.Token, nil
}

const zeroSHA = "0000000000000000000000000000000000000000"

// ParseWebhook verifies X-Gitea-Signature (hex HMAC-SHA256 of the body).
func (g *Gitea) ParseWebhook(r *http.Request) (*gitp.PushEvent, error) {
	if g.cfg.WebhookSecret == "" {
		return nil, errors.New("gitea: webhookSecret not configured")
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 10<<20))
	if err != nil {
		return nil, err
	}
	sig := r.Header.Get("X-Gitea-Signature")
	if sig == "" {
		sig = r.Header.Get("X-Forgejo-Signature")
	}
	got, err := hex.DecodeString(sig)
	if err != nil {
		return nil, gitp.ErrBadSignature
	}
	mac := hmac.New(sha256.New, []byte(g.cfg.WebhookSecret))
	mac.Write(body)
	if !hmac.Equal(got, mac.Sum(nil)) {
		return nil, gitp.ErrBadSignature
	}
	ev := r.Header.Get("X-Gitea-Event")
	if ev == "" {
		ev = r.Header.Get("X-Forgejo-Event")
	}
	if ev != "push" {
		return nil, nil
	}
	var p struct {
		Ref        string `json:"ref"`
		After      string `json:"after"`
		Repository struct {
			FullName string `json:"full_name"`
		} `json:"repository"`
		Pusher struct {
			Login string `json:"login"`
		} `json:"pusher"`
	}
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, fmt.Errorf("gitea: bad payload: %w", err)
	}
	if p.After == "" || p.After == zeroSHA {
		return nil, nil
	}
	return &gitp.PushEvent{Repository: p.Repository.FullName, Ref: p.Ref, CommitSHA: p.After, Pusher: p.Pusher.Login}, nil
}
