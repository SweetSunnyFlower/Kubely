// Package github implements git.Provider for github.com and GitHub Enterprise.
package github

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

func init() { gitp.Register("github", New) }

type Config struct {
	// API base: https://api.github.com, or https://ghe.example.com/api/v3 for Enterprise.
	URL           string `json:"url"`
	Token         string `json:"token"`         // PAT with repo read access
	WebhookSecret string `json:"webhookSecret"` // HMAC secret configured on the GitHub webhook
}

type GitHub struct {
	cfg  Config
	base string
	hc   *http.Client
}

var repoName = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

func New(raw json.RawMessage) (gitp.Provider, error) {
	var c Config
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("github: bad config: %w", err)
	}
	if c.URL == "" {
		c.URL = "https://api.github.com"
	}
	u, err := url.Parse(c.URL)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, fmt.Errorf("github: invalid url %q", c.URL)
	}
	if c.Token == "" {
		return nil, errors.New("github: token is required")
	}
	return &GitHub{cfg: c, base: strings.TrimRight(c.URL, "/"), hc: &http.Client{Timeout: 15 * time.Second}}, nil
}

func (g *GitHub) Name() string { return "github" }

func (g *GitHub) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.base+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+g.cfg.Token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := g.hc.Do(req)
	if err != nil {
		return fmt.Errorf("github: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("github: GET %s: %s", path, resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func repoPath(repo string) (string, error) {
	if !repoName.MatchString(repo) {
		return "", fmt.Errorf("github: repo must be owner/name, got %q", repo)
	}
	return "/repos/" + repo, nil
}

func (g *GitHub) Ping(ctx context.Context) error {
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

func (g *GitHub) ListRepositories(ctx context.Context, search string) ([]gitp.Repository, error) {
	var rs []apiRepo
	if err := g.get(ctx, "/user/repos?per_page=100&sort=updated", &rs); err != nil {
		return nil, err
	}
	out := []gitp.Repository{}
	for _, r := range rs {
		if search == "" || strings.Contains(strings.ToLower(r.FullName), strings.ToLower(search)) {
			out = append(out, r.conv())
		}
	}
	return out, nil
}

func (g *GitHub) GetRepository(ctx context.Context, repo string) (*gitp.Repository, error) {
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

func (g *GitHub) ListBranches(ctx context.Context, repo string) ([]gitp.Branch, error) {
	p, err := repoPath(repo)
	if err != nil {
		return nil, err
	}
	var bs []struct {
		Name   string `json:"name"`
		Commit struct {
			SHA string `json:"sha"`
		} `json:"commit"`
	}
	if err := g.get(ctx, p+"/branches?per_page=100", &bs); err != nil {
		return nil, err
	}
	out := make([]gitp.Branch, len(bs))
	for i, b := range bs {
		out[i] = gitp.Branch{Name: b.Name, CommitSHA: b.Commit.SHA}
	}
	return out, nil
}

func (g *GitHub) GetCommit(ctx context.Context, repo, ref string) (*gitp.Commit, error) {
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
	if err := g.get(ctx, p+"/commits/"+url.PathEscape(ref), &c); err != nil {
		return nil, err
	}
	return &gitp.Commit{SHA: c.SHA, Message: c.Commit.Message, Author: c.Commit.Author.Name, Timestamp: c.Commit.Author.Date}, nil
}

func (g *GitHub) CloneCredentials(context.Context) (string, string, error) {
	return "x-access-token", g.cfg.Token, nil
}

const zeroSHA = "0000000000000000000000000000000000000000"

func (g *GitHub) ParseWebhook(r *http.Request) (*gitp.PushEvent, error) {
	if g.cfg.WebhookSecret == "" {
		return nil, errors.New("github: webhookSecret not configured")
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 10<<20))
	if err != nil {
		return nil, err
	}
	sig, ok := strings.CutPrefix(r.Header.Get("X-Hub-Signature-256"), "sha256=")
	got, err := hex.DecodeString(sig)
	if !ok || err != nil {
		return nil, gitp.ErrBadSignature
	}
	mac := hmac.New(sha256.New, []byte(g.cfg.WebhookSecret))
	mac.Write(body)
	if !hmac.Equal(got, mac.Sum(nil)) {
		return nil, gitp.ErrBadSignature
	}
	if r.Header.Get("X-GitHub-Event") != "push" {
		return nil, nil
	}
	var p struct {
		Ref        string `json:"ref"`
		After      string `json:"after"`
		Deleted    bool   `json:"deleted"`
		Repository struct {
			FullName string `json:"full_name"`
		} `json:"repository"`
		Pusher struct {
			Name string `json:"name"`
		} `json:"pusher"`
	}
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, fmt.Errorf("github: bad payload: %w", err)
	}
	if p.Deleted || p.After == zeroSHA {
		return nil, nil
	}
	return &gitp.PushEvent{Repository: p.Repository.FullName, Ref: p.Ref, CommitSHA: p.After, Pusher: p.Pusher.Name}, nil
}
