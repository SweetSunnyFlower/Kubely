package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kubely/kubely/internal/auth"
	"github.com/kubely/kubely/internal/store"
)

const ctxClaims = "claims"

func (s *Server) requireAuth(c *gin.Context) {
	h := c.GetHeader("Authorization")
	tok, ok := strings.CutPrefix(h, "Bearer ")
	if !ok && h == "" {
		tok = wsToken(c.Request)
		ok = tok != ""
	}
	if !ok || tok == "" {
		abort(c, http.StatusUnauthorized, "missing bearer token")
		return
	}
	claims, err := s.tokens.Parse(tok)
	if err != nil {
		abort(c, http.StatusUnauthorized, "invalid token")
		return
	}
	c.Set(ctxClaims, claims)
	c.Next()
}

func (s *Server) requireAdmin(c *gin.Context) {
	if cl := claimsFrom(c); cl == nil || !cl.IsAdmin {
		abort(c, http.StatusForbidden, "admin only")
		return
	}
	c.Next()
}

func claimsFrom(c *gin.Context) *auth.Claims {
	v, _ := c.Get(ctxClaims)
	cl, _ := v.(*auth.Claims)
	return cl
}

type loginReq struct {
	Username string `json:"username" binding:"required"`
	Password string `json:"password" binding:"required"`
}

func (s *Server) login(c *gin.Context) {
	var req loginReq
	if err := c.ShouldBindJSON(&req); err != nil {
		abort(c, http.StatusBadRequest, "username and password required")
		return
	}
	u, err := s.store.GetUserByUsername(c, req.Username)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.internal(c, err)
		return
	}
	// Directory users (and unknown names, when LDAP is on) go to LDAP; local
	// passwords are only checked for local accounts.
	if s.sso.LDAP != nil && (u == nil || u.AuthSource == "ldap") {
		s.ldapLogin(c, req)
		return
	}
	// Same response for unknown user and wrong password.
	if u == nil || u.AuthSource != "local" || !auth.CheckPassword(u.PasswordHash, req.Password) {
		s.audit(c, "auth.login_failed", "user:"+truncate(req.Username, 64), nil, http.StatusUnauthorized)
		abort(c, http.StatusUnauthorized, "invalid username or password")
		return
	}
	tok, exp, err := s.tokens.Issue(u.ID, u.Username, u.IsAdmin)
	if err != nil {
		s.internal(c, err)
		return
	}
	s.auditAs(c, u, "auth.login", gin.H{"source": "local"})
	c.JSON(http.StatusOK, gin.H{"token": tok, "expiresAt": exp.Format(time.RFC3339), "user": u})
}

func (s *Server) me(c *gin.Context) {
	id, err := claimsFrom(c).UserID()
	if err != nil {
		abort(c, http.StatusUnauthorized, "invalid token")
		return
	}
	u, err := s.store.GetUserByID(c, id)
	if errors.Is(err, store.ErrNotFound) {
		abort(c, http.StatusUnauthorized, "user no longer exists")
		return
	}
	if err != nil {
		s.internal(c, err)
		return
	}
	c.JSON(http.StatusOK, u)
}
