package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kubely/kubely/internal/cluster"
	"github.com/kubely/kubely/internal/store"
)

type clusterReq struct {
	Name        string `json:"name" binding:"required"`
	Description string `json:"description"`
	Kubeconfig  string `json:"kubeconfig"` // required on create; optional on update
	// PrometheusURL is reached from kubely-server, e.g. http://prometheus.example.com
	PrometheusURL string `json:"prometheusUrl"`
}

func validPromURL(c *gin.Context, raw string) bool {
	if raw == "" {
		return true
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		abort(c, http.StatusBadRequest, "prometheusUrl must be an http(s) URL without credentials")
		return false
	}
	return true
}

func (s *Server) listClusters(c *gin.Context) {
	cs, err := s.store.ListClusters(c)
	if s.storeErr(c, err) {
		return
	}
	c.JSON(http.StatusOK, cs)
}

// sealKubeconfig validates connectivity before persisting, so bad configs never get stored.
func (s *Server) sealKubeconfig(c *gin.Context, kc string) (enc []byte, apiServer string, ok bool) {
	rc, err := cluster.ParseKubeconfig([]byte(kc))
	if err != nil {
		abort(c, http.StatusBadRequest, err.Error())
		return nil, "", false
	}
	ctx, cancel := context.WithTimeout(c, 15*time.Second)
	defer cancel()
	if st := cluster.Probe(ctx, rc); !st.Reachable {
		abort(c, http.StatusBadRequest, "cluster unreachable: "+st.Error)
		return nil, "", false
	}
	enc, err = s.box.Seal([]byte(kc))
	if err != nil {
		s.internal(c, err)
		return nil, "", false
	}
	return enc, rc.Host, true
}

func (s *Server) createCluster(c *gin.Context) {
	var req clusterReq
	if !bind(c, &req) {
		return
	}
	if !validName(req.Name) || req.Kubeconfig == "" {
		abort(c, http.StatusBadRequest, "valid name and kubeconfig are required")
		return
	}
	if !validPromURL(c, req.PrometheusURL) {
		return
	}
	enc, host, ok := s.sealKubeconfig(c, req.Kubeconfig)
	if !ok {
		return
	}
	cl := store.Cluster{Name: req.Name, Description: req.Description, APIServer: host, KubeconfigEnc: enc,
		PrometheusURL: req.PrometheusURL}
	if s.storeErr(c, s.store.CreateCluster(c, &cl)) {
		return
	}
	c.JSON(http.StatusCreated, cl)
}

func (s *Server) updateCluster(c *gin.Context) {
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var req clusterReq
	if !bind(c, &req) {
		return
	}
	if !validName(req.Name) {
		abort(c, http.StatusBadRequest, "invalid name")
		return
	}
	if !validPromURL(c, req.PrometheusURL) {
		return
	}
	cl := store.Cluster{ID: id, Name: req.Name, Description: req.Description, PrometheusURL: req.PrometheusURL}
	if req.Kubeconfig != "" {
		if cl.KubeconfigEnc, cl.APIServer, ok = s.sealKubeconfig(c, req.Kubeconfig); !ok {
			return
		}
	}
	if s.storeErr(c, s.store.UpdateCluster(c, &cl)) {
		return
	}
	s.clusters.Forget(id)
	c.Status(http.StatusNoContent)
}

func (s *Server) deleteCluster(c *gin.Context) {
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	if s.storeErr(c, s.store.DeleteCluster(c, id)) {
		return
	}
	s.clusters.Forget(id)
	c.Status(http.StatusNoContent)
}

func (s *Server) clusterStatus(c *gin.Context) {
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	cs, _, err := s.clusters.Client(c, id)
	if s.storeErr(c, err) {
		return
	}
	ctx, cancel := context.WithTimeout(c, 15*time.Second)
	defer cancel()
	c.JSON(http.StatusOK, cluster.ProbeClient(ctx, cs))
}

// ---- Integrations ----

type integrationReq struct {
	Name     string          `json:"name" binding:"required"`
	Kind     string          `json:"kind"`     // create only
	Provider string          `json:"provider"` // create only
	Config   json.RawMessage `json:"config" binding:"required"`
}

func (s *Server) listIntegrations(c *gin.Context) {
	is, err := s.store.ListIntegrations(c, c.Query("kind"))
	if s.storeErr(c, err) {
		return
	}
	c.JSON(http.StatusOK, is)
}

func (s *Server) createIntegration(c *gin.Context) {
	var req integrationReq
	if !bind(c, &req) {
		return
	}
	if !validName(req.Name) {
		abort(c, http.StatusBadRequest, "invalid name")
		return
	}
	if err := s.integrations.Validate(c, req.Kind, req.Provider, req.Config); err != nil {
		abort(c, http.StatusBadRequest, err.Error())
		return
	}
	enc, err := s.box.Seal(req.Config)
	if err != nil {
		s.internal(c, err)
		return
	}
	in := store.Integration{Name: req.Name, Kind: req.Kind, Provider: req.Provider, ConfigEnc: enc}
	if s.storeErr(c, s.store.CreateIntegration(c, &in)) {
		return
	}
	c.JSON(http.StatusCreated, in)
}

func (s *Server) updateIntegration(c *gin.Context) {
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var req integrationReq
	if !bind(c, &req) {
		return
	}
	cur, err := s.store.GetIntegration(c, id)
	if s.storeErr(c, err) {
		return
	}
	if err := s.integrations.Validate(c, cur.Kind, cur.Provider, req.Config); err != nil {
		abort(c, http.StatusBadRequest, err.Error())
		return
	}
	enc, err := s.box.Seal(req.Config)
	if err != nil {
		s.internal(c, err)
		return
	}
	cur.Name, cur.ConfigEnc = req.Name, enc
	if s.storeErr(c, s.store.UpdateIntegration(c, &cur)) {
		return
	}
	c.Status(http.StatusNoContent)
}

func (s *Server) deleteIntegration(c *gin.Context) {
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	if s.storeErr(c, s.store.DeleteIntegration(c, id)) {
		return
	}
	c.Status(http.StatusNoContent)
}

func (s *Server) testIntegration(c *gin.Context) {
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	in, err := s.store.GetIntegration(c, id)
	if s.storeErr(c, err) {
		return
	}
	if err := s.integrations.Ping(c, in); err != nil {
		c.JSON(http.StatusOK, gin.H{"ok": false, "error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) listUsers(c *gin.Context) {
	us, err := s.store.ListUsers(c)
	if s.storeErr(c, err) {
		return
	}
	c.JSON(http.StatusOK, us)
}
