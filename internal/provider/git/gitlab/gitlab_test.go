package gitlab

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newTest(t *testing.T, url string) *GitLab {
	p, err := New([]byte(`{"url":"` + url + `","token":"t","webhookSecret":"s3"}`))
	if err != nil {
		t.Fatal(err)
	}
	return p.(*GitLab)
}

func TestAPI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("PRIVATE-TOKEN") != "t" {
			w.WriteHeader(401)
			return
		}
		switch r.URL.EscapedPath() {
		case "/api/v4/user":
			w.Write([]byte(`{"username":"me"}`))
		case "/api/v4/projects/g%2Fsub%2Fp/repository/branches":
			w.Write([]byte(`[{"name":"main","commit":{"id":"abc"}}]`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	g := newTest(t, srv.URL)
	if err := g.Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
	bs, err := g.ListBranches(context.Background(), "g/sub/p")
	if err != nil || len(bs) != 1 || bs[0].CommitSHA != "abc" {
		t.Fatalf("branches = %v, %v", bs, err)
	}
	if _, err := g.ListBranches(context.Background(), "../x"); err == nil {
		t.Fatal("want invalid repo error")
	}
}

func TestWebhook(t *testing.T) {
	g := newTest(t, "https://gitlab.example.com")
	body := `{"ref":"refs/heads/main","after":"abc","user_username":"u","project":{"path_with_namespace":"g/p"}}`
	req := func(token string) *http.Request {
		r := httptest.NewRequest("POST", "/", strings.NewReader(body))
		r.Header.Set("X-Gitlab-Token", token)
		r.Header.Set("X-Gitlab-Event", "Push Hook")
		return r
	}
	ev, err := g.ParseWebhook(req("s3"))
	if err != nil || ev.Repository != "g/p" || ev.CommitSHA != "abc" {
		t.Fatalf("ev = %+v, %v", ev, err)
	}
	if _, err := g.ParseWebhook(req("bad")); err == nil {
		t.Fatal("want bad signature")
	}
}
