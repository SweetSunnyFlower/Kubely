package api

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kubely/kubely/internal/sso"
	"github.com/kubely/kubely/internal/store"
)

// SSO holds the optional external identity providers.
type SSO struct {
	OIDC *sso.OIDC
	LDAP *sso.LDAP
	// When true, IdP group membership also revokes admin (otherwise it only grants).
	ManageAdmin bool
}

func (s *Server) SetSSO(x SSO) { s.sso = x }

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// authMethods tells the login page which options to render.
func (s *Server) authMethods(c *gin.Context) {
	m := gin.H{"local": true, "ldap": s.sso.LDAP != nil}
	if s.sso.OIDC != nil {
		m["oidc"] = gin.H{"name": s.sso.OIDC.Name()}
	}
	c.JSON(http.StatusOK, m)
}

// issueSession provisions the external identity and returns a platform JWT.
func (s *Server) provision(c *gin.Context, id *sso.Identity) (*store.User, string, time.Time, bool) {
	u, err := s.store.UpsertExternalUser(c, id.Source, id.Username, id.DisplayName, id.Email, id.IsAdmin, s.sso.ManageAdmin)
	if errors.Is(err, store.ErrConflict) {
		s.audit(c, "auth.login_failed", "user:"+id.Username, gin.H{"source": id.Source, "reason": "username taken by another auth source"}, http.StatusConflict)
		abort(c, http.StatusConflict, "username already exists with a different sign-in method")
		return nil, "", time.Time{}, false
	}
	if err != nil {
		s.internal(c, err)
		return nil, "", time.Time{}, false
	}
	tok, exp, err := s.tokens.Issue(u.ID, u.Username, u.IsAdmin)
	if err != nil {
		s.internal(c, err)
		return nil, "", time.Time{}, false
	}
	s.auditAs(c, u, "auth.login", gin.H{"source": id.Source})
	return u, tok, exp, true
}

// ldapLogin authenticates against the directory; called from login.
func (s *Server) ldapLogin(c *gin.Context, req loginReq) {
	id, err := s.sso.LDAP.Authenticate(req.Username, req.Password)
	if errors.Is(err, sso.ErrInvalidCredentials) {
		s.audit(c, "auth.login_failed", "user:"+truncate(req.Username, 64), gin.H{"source": "ldap"}, http.StatusUnauthorized)
		abort(c, http.StatusUnauthorized, "invalid username or password")
		return
	}
	if err != nil {
		s.log.Error("ldap auth", "err", err)
		abort(c, http.StatusBadGateway, "directory unavailable")
		return
	}
	u, tok, exp, ok := s.provision(c, id)
	if !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"token": tok, "expiresAt": exp.Format(time.RFC3339), "user": u})
}

// OIDC login state travels in an HMAC-signed, short-lived HttpOnly cookie.
const oidcCookie = "kubely_oidc"

func randString() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (s *Server) sign(v string) string {
	return v + "." + base64.RawURLEncoding.EncodeToString(s.tokens.MAC("oidc-state", []byte(v)))
}

func (s *Server) unsign(signed string) (string, bool) {
	i := strings.LastIndexByte(signed, '.')
	if i < 0 {
		return "", false
	}
	v := signed[:i]
	return v, hmac.Equal([]byte(s.sign(v)), []byte(signed))
}

func (s *Server) oidcLogin(c *gin.Context) {
	if s.sso.OIDC == nil {
		abort(c, http.StatusNotFound, "oidc not enabled")
		return
	}
	state, nonce, verifier := randString(), randString(), randString()
	exp := time.Now().Add(10 * time.Minute).Unix()
	val := url.Values{"s": {state}, "n": {nonce}, "v": {verifier}, "e": {time.Unix(exp, 0).UTC().Format(time.RFC3339)}}
	http.SetCookie(c.Writer, &http.Cookie{Name: oidcCookie, Value: s.sign(base64.RawURLEncoding.EncodeToString([]byte(val.Encode()))),
		Path: "/api/v1/auth/oidc", MaxAge: 600, HttpOnly: true, Secure: c.Request.TLS != nil || c.GetHeader("X-Forwarded-Proto") == "https",
		SameSite: http.SameSiteLaxMode})
	c.Redirect(http.StatusFound, s.sso.OIDC.AuthURL(state, nonce, verifier))
}

// oidcCallback finishes the code flow, then hands the JWT to the SPA in the URL
// fragment (never sent to servers or written to access logs).
func (s *Server) oidcCallback(c *gin.Context) {
	fail := func(msg string) {
		s.audit(c, "auth.login_failed", "", gin.H{"source": "oidc", "reason": msg}, http.StatusUnauthorized)
		c.Redirect(http.StatusFound, "/login#error="+url.QueryEscape(msg))
	}
	if s.sso.OIDC == nil {
		abort(c, http.StatusNotFound, "oidc not enabled")
		return
	}
	ck, err := c.Cookie(oidcCookie)
	http.SetCookie(c.Writer, &http.Cookie{Name: oidcCookie, Path: "/api/v1/auth/oidc", MaxAge: -1})
	if err != nil {
		fail("login session expired, try again")
		return
	}
	enc, ok := s.unsign(ck)
	raw, derr := base64.RawURLEncoding.DecodeString(enc)
	vals, perr := url.ParseQuery(string(raw))
	if !ok || derr != nil || perr != nil {
		fail("invalid login session")
		return
	}
	if exp, err := time.Parse(time.RFC3339, vals.Get("e")); err != nil || time.Now().After(exp) {
		fail("login session expired, try again")
		return
	}
	if e := c.Query("error"); e != "" {
		fail("identity provider: " + truncate(e, 100))
		return
	}
	if !hmac.Equal([]byte(c.Query("state")), []byte(vals.Get("s"))) {
		fail("state mismatch")
		return
	}
	ctx, cancel := context.WithTimeout(c, 15*time.Second)
	defer cancel()
	id, err := s.sso.OIDC.Exchange(ctx, c.Query("code"), vals.Get("n"), vals.Get("v"))
	if err != nil {
		s.log.Error("oidc exchange", "err", err)
		fail("sign-in failed")
		return
	}
	_, tok, _, ok := s.provision(c, id)
	if !ok {
		c.Writer.WriteHeaderNow()
		return
	}
	c.Redirect(http.StatusFound, "/login#token="+url.QueryEscape(tok))
}
