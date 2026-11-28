package api

import (
	"encoding/json"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kubely/kubely/internal/store"
)

const ctxProject = "project"

// projectAccess loads :project and enforces the minimum role. Platform admins pass every check.
func (s *Server) projectAccess(min store.Role) gin.HandlerFunc {
	return func(c *gin.Context) {
		cl := claimsFrom(c)
		uid, err := cl.UserID()
		if err != nil {
			abort(c, http.StatusUnauthorized, "invalid token")
			return
		}
		p, err := s.store.GetProjectForUser(c, c.Param("project"), uid)
		if s.storeErr(c, err) {
			return
		}
		if !cl.IsAdmin && !p.MyRole.AtLeast(min) {
			// Hide existence of projects the user cannot see.
			if p.MyRole == "" {
				abort(c, http.StatusNotFound, "not found")
			} else {
				abort(c, http.StatusForbidden, "requires project role "+string(min))
			}
			return
		}
		c.Set(ctxProject, p)
		c.Next()
	}
}

func projectFrom(c *gin.Context) store.Project {
	v, _ := c.Get(ctxProject)
	return v.(store.Project)
}

// ---- Projects ----

type projectReq struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
	Description string `json:"description"`
}

func (s *Server) listProjects(c *gin.Context) {
	cl := claimsFrom(c)
	uid, _ := cl.UserID()
	ps, err := s.store.ListProjects(c, uid, cl.IsAdmin)
	if s.storeErr(c, err) {
		return
	}
	c.JSON(http.StatusOK, ps)
}

func (s *Server) createProject(c *gin.Context) {
	var req projectReq
	if !bind(c, &req) {
		return
	}
	if !validName(req.Name) {
		abort(c, http.StatusBadRequest, "name must be a DNS-1123 label (lowercase letters, digits, '-')")
		return
	}
	uid, _ := claimsFrom(c).UserID()
	p := store.Project{Name: req.Name, DisplayName: req.DisplayName, Description: req.Description}
	if s.storeErr(c, s.store.CreateProject(c, &p, uid)) {
		return
	}
	c.JSON(http.StatusCreated, p)
}

func (s *Server) getProject(c *gin.Context) { c.JSON(http.StatusOK, projectFrom(c)) }

func (s *Server) updateProject(c *gin.Context) {
	var req projectReq
	if !bind(c, &req) {
		return
	}
	p := projectFrom(c)
	p.DisplayName, p.Description = req.DisplayName, req.Description
	if s.storeErr(c, s.store.UpdateProject(c, &p)) {
		return
	}
	c.JSON(http.StatusOK, p)
}

func (s *Server) deleteProject(c *gin.Context) {
	if s.storeErr(c, s.store.DeleteProject(c, projectFrom(c).ID)) {
		return
	}
	c.Status(http.StatusNoContent)
}

// ---- Members ----

type memberReq struct {
	UserID int64      `json:"userId" binding:"required"`
	Role   store.Role `json:"role" binding:"required"`
}

func (s *Server) listMembers(c *gin.Context) {
	ms, err := s.store.ListMembers(c, projectFrom(c).ID)
	if s.storeErr(c, err) {
		return
	}
	c.JSON(http.StatusOK, ms)
}

func (s *Server) putMember(c *gin.Context) {
	var req memberReq
	if !bind(c, &req) {
		return
	}
	if !req.Role.Valid() {
		abort(c, http.StatusBadRequest, "role must be owner, developer or viewer")
		return
	}
	p := projectFrom(c)
	if req.Role != store.RoleOwner && !s.keepsAnOwner(c, p.ID, req.UserID) {
		return
	}
	if s.storeErr(c, s.store.UpsertMember(c, p.ID, req.UserID, req.Role)) {
		return
	}
	c.Status(http.StatusNoContent)
}

func (s *Server) removeMember(c *gin.Context) {
	uid, ok := idParam(c, "user")
	if !ok {
		return
	}
	p := projectFrom(c)
	if !s.keepsAnOwner(c, p.ID, uid) {
		return
	}
	if s.storeErr(c, s.store.RemoveMember(c, p.ID, uid)) {
		return
	}
	c.Status(http.StatusNoContent)
}

// keepsAnOwner rejects demoting/removing userID if they are the project's last owner.
func (s *Server) keepsAnOwner(c *gin.Context, projectID, userID int64) bool {
	ms, err := s.store.ListMembers(c, projectID)
	if s.storeErr(c, err) {
		return false
	}
	owners, targetIsOwner := 0, false
	for _, m := range ms {
		if m.Role == store.RoleOwner {
			owners++
			if m.UserID == userID {
				targetIsOwner = true
			}
		}
	}
	if targetIsOwner && owners == 1 {
		abort(c, http.StatusConflict, "project must keep at least one owner")
		return false
	}
	return true
}

// ---- Environments ----

type envReq struct {
	Name      string `json:"name"`
	ClusterID int64  `json:"clusterId"`
	Namespace string `json:"namespace"`
	Protected bool   `json:"protected"`
}

func (s *Server) listEnvironments(c *gin.Context) {
	es, err := s.store.ListEnvironments(c, projectFrom(c).ID)
	if s.storeErr(c, err) {
		return
	}
	c.JSON(http.StatusOK, es)
}

func (s *Server) createEnvironment(c *gin.Context) {
	var req envReq
	if !bind(c, &req) {
		return
	}
	p := projectFrom(c)
	if req.Namespace == "" {
		req.Namespace = p.Name + "-" + req.Name
	}
	if !validName(req.Name) || !validName(req.Namespace) || req.ClusterID <= 0 {
		abort(c, http.StatusBadRequest, "valid name, namespace and clusterId are required")
		return
	}
	e := store.Environment{ProjectID: p.ID, Name: req.Name, ClusterID: req.ClusterID,
		Namespace: req.Namespace, Protected: req.Protected}
	if s.storeErr(c, s.store.CreateEnvironment(c, &e)) {
		return
	}
	c.JSON(http.StatusCreated, e)
}

func (s *Server) updateEnvironment(c *gin.Context) {
	id, ok := idParam(c, "env")
	if !ok {
		return
	}
	var req envReq
	if !bind(c, &req) {
		return
	}
	e := store.Environment{ID: id, ProjectID: projectFrom(c).ID, Protected: req.Protected}
	if s.storeErr(c, s.store.UpdateEnvironment(c, &e)) {
		return
	}
	c.Status(http.StatusNoContent)
}

func (s *Server) deleteEnvironment(c *gin.Context) {
	id, ok := idParam(c, "env")
	if !ok {
		return
	}
	if s.storeErr(c, s.store.DeleteEnvironment(c, projectFrom(c).ID, id)) {
		return
	}
	c.Status(http.StatusNoContent)
}

// ---- Applications ----

type appReq struct {
	Name                  string     `json:"name"`
	Description           string     `json:"description"`
	GitIntegrationID      *int64     `json:"gitIntegrationId"`
	GitRepo               string     `json:"gitRepo"`
	RegistryIntegrationID *int64     `json:"registryIntegrationId"`
	ImageRepo             string     `json:"imageRepo"`
	BuildSpec             *buildSpec `json:"buildSpec"`
}

func (r appReq) toApp(projectID int64) store.Application {
	return store.Application{ProjectID: projectID, Name: r.Name, Description: r.Description,
		GitIntegrationID: r.GitIntegrationID, GitRepo: r.GitRepo,
		RegistryIntegrationID: r.RegistryIntegrationID, ImageRepo: r.ImageRepo,
		BuildSpec: mustJSON(r.BuildSpec)}
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// checkAppRefs ensures referenced integrations exist and have the right kind.
func (s *Server) checkAppRefs(c *gin.Context, r appReq) bool {
	check := func(id *int64, kind string) bool {
		if id == nil {
			return true
		}
		in, err := s.store.GetIntegration(c, *id)
		if err != nil || in.Kind != kind {
			abort(c, http.StatusBadRequest, kind+" integration not found")
			return false
		}
		return true
	}
	return check(r.GitIntegrationID, "git") && check(r.RegistryIntegrationID, "registry")
}

func (s *Server) listApplications(c *gin.Context) {
	as, err := s.store.ListApplications(c, projectFrom(c).ID)
	if s.storeErr(c, err) {
		return
	}
	c.JSON(http.StatusOK, as)
}

func (s *Server) getApplication(c *gin.Context) {
	a, err := s.store.GetApplication(c, projectFrom(c).ID, c.Param("app"))
	if s.storeErr(c, err) {
		return
	}
	c.JSON(http.StatusOK, a)
}

func (s *Server) createApplication(c *gin.Context) {
	var req appReq
	if !bind(c, &req) {
		return
	}
	if !validName(req.Name) {
		abort(c, http.StatusBadRequest, "name must be a DNS-1123 label")
		return
	}
	if !s.checkAppRefs(c, req) {
		return
	}
	a := req.toApp(projectFrom(c).ID)
	if s.storeErr(c, s.store.CreateApplication(c, &a)) {
		return
	}
	c.JSON(http.StatusCreated, a)
}

func (s *Server) updateApplication(c *gin.Context) {
	var req appReq
	if !bind(c, &req) || !s.checkAppRefs(c, req) {
		return
	}
	p := projectFrom(c)
	cur, err := s.store.GetApplication(c, p.ID, c.Param("app"))
	if s.storeErr(c, err) {
		return
	}
	a := req.toApp(p.ID)
	a.ID, a.Name, a.CreatedAt = cur.ID, cur.Name, cur.CreatedAt
	if s.storeErr(c, s.store.UpdateApplication(c, &a)) {
		return
	}
	c.JSON(http.StatusOK, a)
}

func (s *Server) deleteApplication(c *gin.Context) {
	p := projectFrom(c)
	cur, err := s.store.GetApplication(c, p.ID, c.Param("app"))
	if s.storeErr(c, err) {
		return
	}
	if s.storeErr(c, s.store.DeleteApplication(c, p.ID, cur.ID)) {
		return
	}
	c.Status(http.StatusNoContent)
}
