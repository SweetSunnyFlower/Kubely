package observe

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestQueryRange(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query().Get("query")
		w.Write([]byte(`{"status":"success","data":{"result":[{"metric":{"pod":"web-abc-1"},"values":[[1700000000,"0.5"],[1700000015,"0.25"]]}]}}`))
	}))
	defer srv.Close()
	s, err := QueryRange(context.Background(), srv.URL, "cpu", "prod", "web", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gotQuery, `namespace="prod"`) || !strings.Contains(gotQuery, `pod=~"web-[a-z0-9]+-[a-z0-9]+"`) {
		t.Fatalf("query = %s", gotQuery)
	}
	if len(s) != 1 || len(s[0].Points) != 2 || s[0].Points[1].V != 0.25 {
		t.Fatalf("series = %+v", s)
	}
	if _, err := QueryRange(context.Background(), srv.URL, "up", "prod", "web", time.Hour); err == nil {
		t.Fatal("unknown metric accepted")
	}
	if _, err := QueryRange(context.Background(), srv.URL, "cpu", `prod"}`, "web", time.Hour); err == nil {
		t.Fatal("bad namespace accepted")
	}
}
