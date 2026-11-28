package github

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newTest(t *testing.T, url string) *GitHub {
	p, err := New([]byte(`{"url":"` + url + `","token":"t","webhookSecret":"s3"}`))
	if err != nil {
		t.Fatal(err)
	}
	return p.(*GitHub)
}

func TestAPI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer t" {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/user":
			w.Write([]byte(`{"login":"me"}`))
		case "/repos/o/r/branches":
			w.Write([]byte(`[{"name":"main","commit":{"sha":"abc"}}]`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	g := newTest(t, srv.URL)
	if err := g.Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
	bs, err := g.ListBranches(context.Background(), "o/r")
	if err != nil || len(bs) != 1 || bs[0].CommitSHA != "abc" {
		t.Fatalf("branches: %v %v", bs, err)
	}
	if _, err := g.ListBranches(context.Background(), "../etc"); err == nil {
		t.Fatal("bad repo accepted")
	}
}

func sign(body string) string {
	m := hmac.New(sha256.New, []byte("s3"))
	m.Write([]byte(body))
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

func TestWebhook(t *testing.T) {
	g := newTest(t, "https://api.github.com")
	body := `{"ref":"refs/heads/main","after":"abc","repository":{"full_name":"o/r"},"pusher":{"name":"me"}}`
	req := func(sig, event string) *http.Request {
		r := httptest.NewRequest("POST", "/", strings.NewReader(body))
		r.Header.Set("X-Hub-Signature-256", sig)
		r.Header.Set("X-GitHub-Event", event)
		return r
	}
	ev, err := g.ParseWebhook(req(sign(body), "push"))
	if err != nil || ev == nil || ev.Repository != "o/r" || ev.CommitSHA != "abc" {
		t.Fatalf("push: %+v %v", ev, err)
	}
	if _, err := g.ParseWebhook(req("sha256=00", "push")); err == nil {
		t.Fatal("bad signature accepted")
	}
	if ev, err := g.ParseWebhook(req(sign(body), "ping")); ev != nil || err != nil {
		t.Fatal("non-push should be ignored")
	}
}
