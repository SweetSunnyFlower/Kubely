package registryv2

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Simulates the Docker token flow: 401 challenge -> token endpoint -> retry.
func TestBearerFlow(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			if u, p, _ := r.BasicAuth(); u != "u" || p != "p" || r.URL.Query().Get("scope") != "repository:team/app:pull" {
				w.WriteHeader(401)
				return
			}
			w.Write([]byte(`{"token":"tok"}`))
		case "/v2/team/app/tags/list":
			if r.Header.Get("Authorization") != "Bearer tok" {
				w.Header().Set("WWW-Authenticate", `Bearer realm="`+srv.URL+`/token",service="reg"`)
				w.WriteHeader(401)
				return
			}
			w.Write([]byte(`{"tags":["1.0","2.0"]}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	p, err := New([]byte(`{"url":"` + srv.URL + `","username":"u","password":"p"}`))
	if err != nil {
		t.Fatal(err)
	}
	tags, err := p.ListTags(context.Background(), "team/app")
	if err != nil || len(tags) != 2 {
		t.Fatalf("tags = %v, %v", tags, err)
	}
	if _, err := p.ListTags(context.Background(), "../etc"); err == nil {
		t.Fatal("want invalid repo")
	}
}
