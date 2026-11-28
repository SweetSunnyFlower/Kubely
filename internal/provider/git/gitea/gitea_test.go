package gitea

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWebhook(t *testing.T) {
	p, err := New([]byte(`{"url":"https://gitea.example.com","token":"t","webhookSecret":"s3"}`))
	if err != nil {
		t.Fatal(err)
	}
	body := `{"ref":"refs/heads/main","after":"abc","repository":{"full_name":"o/r"},"pusher":{"login":"u"}}`
	req := func(secret string) *http.Request {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(body))
		r := httptest.NewRequest("POST", "/", strings.NewReader(body))
		r.Header.Set("X-Gitea-Signature", hex.EncodeToString(mac.Sum(nil)))
		r.Header.Set("X-Gitea-Event", "push")
		return r
	}
	ev, err := p.ParseWebhook(req("s3"))
	if err != nil || ev.Repository != "o/r" || ev.Pusher != "u" {
		t.Fatalf("ev = %+v, %v", ev, err)
	}
	if _, err := p.ParseWebhook(req("wrong")); err == nil {
		t.Fatal("want bad signature")
	}
}
