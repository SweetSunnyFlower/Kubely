package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kubely/kubely/internal/store"
)

// auditActions names the mutating routes. Anything mutating that isn't listed
// is still recorded under "<method> <route>" so nothing is silently skipped.
var auditActions = map[string]string{
	"POST /api/v1/clusters":                     "cluster.create",
	"PUT /api/v1/clusters/:id":                  "cluster.update",
	"DELETE /api/v1/clusters/:id":               "cluster.delete",
	"PUT /api/v1/clusters/:id/build":            "cluster.set_build",
	"POST /api/v1/integrations":                 "integration.create",
	"PUT /api/v1/integrations/:id":              "integration.update",
	"DELETE /api/v1/integrations/:id":           "integration.delete",
	"POST /api/v1/integrations/:id/test":        "integration.test",
	"POST /api/v1/projects":                     "project.create",
	"PUT /api/v1/projects/:project":             "project.update",
	"DELETE /api/v1/projects/:project":          "project.delete",
	"PUT /api/v1/projects/:project/members":     "member.put",
	"DELETE /api/v1/projects/:project/members/:user":             "member.remove",
	"POST /api/v1/projects/:project/environments":                "environment.create",
	"PUT /api/v1/projects/:project/environments/:env":             "environment.update",
	"DELETE /api/v1/projects/:project/environments/:env":          "environment.delete",
	"POST /api/v1/projects/:project/apps":                         "app.create",
	"PUT /api/v1/projects/:project/apps/:app":                     "app.update",
	"DELETE /api/v1/projects/:project/apps/:app":                  "app.delete",
	"POST /api/v1/projects/:project/apps/:app/builds":             "build.create",
	"PUT /api/v1/projects/:project/apps/:app/environments/:env/config":                    "config.update",
	"POST /api/v1/projects/:project/apps/:app/environments/:env/releases":                 "release.create",
	"POST /api/v1/projects/:project/apps/:app/environments/:env/releases/:release/rollback": "release.rollback",
	"POST /api/v1/projects/:project/apps/:app/environments/:env/rollout/:action":          "rollout.",
}

// Path params copied into audit detail (never request bodies: they may hold secrets).
var auditParams = []string{"id", "project", "app", "env", "release", "action", "user", "pod", "build"}

func isMutating(m string) bool {
	return m == http.MethodPost || m == http.MethodPut || m == http.MethodPatch || m == http.MethodDelete
}

// auditMiddleware records every authenticated mutating request after it runs.
func (s *Server) auditMiddleware(c *gin.Context) {
	c.Next()
	if !isMutating(c.Request.Method) || c.FullPath() == "" {
		return
	}
	key := c.Request.Method + " " + c.FullPath()
	action, ok := auditActions[key]
	if !ok {
		action = key
	} else if strings.HasSuffix(action, ".") {
		action += c.Param("action")
	}
	detail := map[string]string{}
	for _, p := range auditParams {
		if v := c.Param(p); v != "" {
			detail[p] = v
		}
	}
	if q := c.Query("container"); q != "" {
		detail["container"] = q
	}
	s.audit(c, action, auditTarget(c), detail, c.Writer.Status())
}

func auditTarget(c *gin.Context) string {
	var parts []string
	for _, p := range []string{"project", "app", "env", "pod"} {
		if v := c.Param(p); v != "" {
			parts = append(parts, p+":"+v)
		}
	}
	return strings.Join(parts, " ")
}

// audit writes one record. It uses a fresh context so the write survives a
// cancelled request (e.g. a closed terminal socket) and never blocks the caller long.
func (s *Server) audit(c *gin.Context, action, target string, detail any, status int) {
	a := store.AuditLog{Action: action, Target: target, Status: status, IP: c.ClientIP()}
	if cl := claimsFrom(c); cl != nil {
		a.Username = cl.Username
		if id, err := cl.UserID(); err == nil {
			a.UserID = &id
		}
	}
	s.writeAudit(c, a, detail)
}

// auditAs records an action for a user who isn't authenticated yet (logins).
func (s *Server) auditAs(c *gin.Context, u *store.User, action string, detail any) {
	s.writeAudit(c, store.AuditLog{Action: action, Target: "user:" + u.Username, Status: http.StatusOK,
		IP: c.ClientIP(), UserID: &u.ID, Username: u.Username}, detail)
}

func (s *Server) writeAudit(c *gin.Context, a store.AuditLog, detail any) {
	action := a.Action
	if v, ok := c.Get(ctxProject); ok {
		if p, ok := v.(store.Project); ok {
			a.ProjectID = &p.ID
		}
	}
	if detail != nil {
		a.Detail, _ = json.Marshal(detail)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.store.InsertAudit(ctx, &a); err != nil {
		s.log.Error("audit write failed", "action", action, "err", err)
	}
}

// listAudit: admins see everything; project owners see their project via
// /projects/:project/audit.
func (s *Server) listAudit(c *gin.Context) {
	f := store.AuditFilter{Action: c.Query("action")}
	if v, ok := c.Get(ctxProject); ok {
		p := v.(store.Project)
		f.ProjectID = &p.ID
	} else if q := c.Query("project"); q != "" {
		p, err := s.store.GetProjectForUser(c, q, 0)
		if s.storeErr(c, err) {
			return
		}
		f.ProjectID = &p.ID
	}
	if q := c.Query("user"); q != "" {
		u, err := s.store.GetUserByUsername(c, q)
		if s.storeErr(c, err) {
			return
		}
		f.UserID = &u.ID
	}
	f.Before, _ = strconv.ParseInt(c.Query("before"), 10, 64)
	f.Limit, _ = strconv.Atoi(c.Query("limit"))
	if d, err := time.ParseDuration(c.Query("since")); err == nil && d > 0 {
		f.Since = time.Now().Add(-d)
	}
	logs, err := s.store.ListAudit(c, f)
	if s.storeErr(c, err) {
		return
	}
	c.JSON(http.StatusOK, logs)
}
