// Package api wires HTTP routes for kubely-server.
package api

import (
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kubely/kubely/internal/auth"
	"github.com/kubely/kubely/internal/cluster"
	"github.com/kubely/kubely/internal/integration"
	gitp "github.com/kubely/kubely/internal/provider/git"
	"github.com/kubely/kubely/internal/provider/registry"
	"github.com/kubely/kubely/internal/secret"
	"github.com/kubely/kubely/internal/store"
)

type Server struct {
	store        *store.Store
	tokens       *auth.TokenManager
	box          *secret.Box
	clusters     *cluster.Manager
	integrations *integration.Service
	buildCfg     BuildConfig
	sso          SSO
	webDir       string
	log          *slog.Logger
}

func New(st *store.Store, tm *auth.TokenManager, box *secret.Box, bc BuildConfig, log *slog.Logger) *Server {
	return &Server{
		store: st, tokens: tm, box: box, log: log, buildCfg: bc,
		clusters:     cluster.NewManager(st, box),
		integrations: integration.NewService(st, box),
	}
}

func (s *Server) Handler() http.Handler {
	r := gin.New()
	r.Use(gin.Recovery(), s.accessLog)

	s.mountWeb(r)
	r.GET("/healthz", func(c *gin.Context) { c.String(http.StatusOK, "ok") })
	r.GET("/readyz", func(c *gin.Context) {
		if err := s.store.Pool.Ping(c); err != nil {
			c.String(http.StatusServiceUnavailable, "db unavailable")
			return
		}
		c.String(http.StatusOK, "ok")
	})

	v1 := r.Group("/api/v1")
	v1.POST("/auth/login", s.login)
	v1.GET("/auth/methods", s.authMethods)
	v1.GET("/auth/oidc/login", s.oidcLogin)
	v1.GET("/auth/oidc/callback", s.oidcCallback)
	v1.POST("/webhooks/git/:id", s.gitWebhook)

	authed := v1.Group("", s.requireAuth, s.auditMiddleware)
	authed.GET("/auth/me", s.me)
	authed.GET("/providers", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"git": gitp.Providers(), "registry": registry.Providers()})
	})

	authed.GET("/users", s.listUsers)

	// Platform-level resources: readable by all, writable by admins.
	authed.GET("/clusters", s.listClusters)
	authed.GET("/integrations", s.listIntegrations)
	admin := authed.Group("", s.requireAdmin)
	admin.POST("/clusters", s.createCluster)
	admin.PUT("/clusters/:id", s.updateCluster)
	admin.DELETE("/clusters/:id", s.deleteCluster)
	admin.GET("/clusters/:id/status", s.clusterStatus)
	admin.PUT("/clusters/:id/build", s.setBuildCluster)
	admin.POST("/integrations", s.createIntegration)
	admin.PUT("/integrations/:id", s.updateIntegration)
	admin.DELETE("/integrations/:id", s.deleteIntegration)
	admin.POST("/integrations/:id/test", s.testIntegration)
	admin.GET("/audit", s.listAudit)

	// Projects, scoped by membership role.
	authed.GET("/projects", s.listProjects)
	authed.POST("/projects", s.createProject)
	view := authed.Group("/projects/:project", s.projectAccess(store.RoleViewer))
	dev := authed.Group("/projects/:project", s.projectAccess(store.RoleDeveloper))
	own := authed.Group("/projects/:project", s.projectAccess(store.RoleOwner))

	view.GET("", s.getProject)
	own.PUT("", s.updateProject)
	own.DELETE("", s.deleteProject)

	view.GET("/members", s.listMembers)
	own.PUT("/members", s.putMember)
	own.DELETE("/members/:user", s.removeMember)
	own.GET("/audit", s.listAudit)

	view.GET("/environments", s.listEnvironments)
	own.POST("/environments", s.createEnvironment)
	own.PUT("/environments/:env", s.updateEnvironment)
	own.DELETE("/environments/:env", s.deleteEnvironment)

	view.GET("/apps", s.listApplications)
	view.GET("/apps/:app", s.getApplication)
	dev.POST("/apps", s.createApplication)
	dev.PUT("/apps/:app", s.updateApplication)
	own.DELETE("/apps/:app", s.deleteApplication)

	// Builds.
	view.GET("/apps/:app/builds", s.listBuilds)
	view.GET("/apps/:app/builds/:build", s.getBuild)
	view.GET("/apps/:app/builds/:build/logs", s.buildLogs)
	dev.POST("/apps/:app/builds", s.createBuild)

	// Deployment. Write handlers additionally enforce protected-environment rules.
	view.GET("/apps/:app/releases", s.listReleases)
	view.GET("/apps/:app/environments/:env/config", s.getAppEnvConfig)
	view.GET("/apps/:app/environments/:env/status", s.appEnvStatus)
	dev.PUT("/apps/:app/environments/:env/config", s.putAppEnvConfig)
	dev.POST("/apps/:app/environments/:env/releases", s.createRelease)
	dev.POST("/apps/:app/environments/:env/releases/:release/rollback", s.rollbackRelease)
	dev.POST("/apps/:app/environments/:env/rollout/:action", s.controlRollout)

	// Observability.
	view.GET("/apps/:app/environments/:env/pods", s.listPods)
	view.GET("/apps/:app/environments/:env/events", s.listEvents)
	view.GET("/apps/:app/environments/:env/metrics", s.appMetrics)
	view.GET("/apps/:app/environments/:env/pods/:pod/logs", s.podLogs)
	dev.GET("/apps/:app/environments/:env/pods/:pod/exec", s.podExec)

	return r
}

func (s *Server) accessLog(c *gin.Context) {
	c.Next()
	s.log.Info("http", "method", c.Request.Method, "path", c.FullPath(),
		"status", c.Writer.Status(), "ip", c.ClientIP())
}

type errBody struct {
	Error string `json:"error"`
}

func abort(c *gin.Context, code int, msg string) {
	c.AbortWithStatusJSON(code, errBody{Error: msg})
}

func (s *Server) internal(c *gin.Context, err error) {
	s.log.Error("internal error", "path", c.FullPath(), "err", err)
	abort(c, http.StatusInternalServerError, "internal error")
}
