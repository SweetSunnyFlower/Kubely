package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	v1 "github.com/kubely/kubely/api/v1alpha1"
	"github.com/kubely/kubely/internal/deploy"
	"github.com/kubely/kubely/internal/store"
)

// imageRef is a loose OCI reference check: no whitespace, has a tag or digest.
var imageRef = regexp.MustCompile(`^[a-z0-9][a-z0-9._\-/:]*[a-z0-9]((:[\w][\w.\-]{0,127})|(@sha256:[a-f0-9]{64}))$`)

// appEnv resolves :app and :env within the current project.
func (s *Server) appEnv(c *gin.Context) (store.Project, store.Application, store.Environment, bool) {
	p := projectFrom(c)
	a, err := s.store.GetApplication(c, p.ID, c.Param("app"))
	if s.storeErr(c, err) {
		return p, a, store.Environment{}, false
	}
	envID, ok := idParam(c, "env")
	if !ok {
		return p, a, store.Environment{}, false
	}
	e, err := s.store.GetEnvironment(c, p.ID, envID)
	if s.storeErr(c, err) {
		return p, a, e, false
	}
	return p, a, e, true
}

// canRelease: developers may release, but protected environments require owner.
func (s *Server) canRelease(c *gin.Context, p store.Project, e store.Environment) bool {
	if claimsFrom(c).IsAdmin || p.MyRole.AtLeast(store.RoleOwner) || (!e.Protected && p.MyRole.AtLeast(store.RoleDeveloper)) {
		return true
	}
	abort(c, http.StatusForbidden, "protected environment: only project owners may change it")
	return false
}

func (s *Server) getAppEnvConfig(c *gin.Context) {
	_, a, e, ok := s.appEnv(c)
	if !ok {
		return
	}
	spec, err := s.store.GetAppEnvConfig(c, a.ID, e.ID)
	if s.storeErr(c, err) {
		return
	}
	c.Data(http.StatusOK, "application/json", spec)
}

func (s *Server) putAppEnvConfig(c *gin.Context) {
	p, a, e, ok := s.appEnv(c)
	if !ok || !s.canRelease(c, p, e) {
		return
	}
	var spec v1.ApplicationSpec
	if !bind(c, &spec) {
		return
	}
	// image/release are per-release, not config.
	spec.Image, spec.Release = "", 0
	if spec.Port < 0 || spec.Port > 65535 || (spec.Replicas != nil && *spec.Replicas < 0) {
		abort(c, http.StatusBadRequest, "invalid port or replicas")
		return
	}
	if err := validStrategy(spec); err != nil {
		abort(c, http.StatusBadRequest, err.Error())
		return
	}
	raw, _ := json.Marshal(spec)
	if s.storeErr(c, s.store.PutAppEnvConfig(c, a.ID, e.ID, raw)) {
		return
	}
	c.Data(http.StatusOK, "application/json", raw)
}

type releaseReq struct {
	Image string `json:"image"` // full ref; or tag only, combined with the app's registry image repo
}

func (s *Server) createRelease(c *gin.Context) {
	p, a, e, ok := s.appEnv(c)
	if !ok || !s.canRelease(c, p, e) {
		return
	}
	var req releaseReq
	if !bind(c, &req) {
		return
	}
	image, ok := s.resolveImage(c, a, req.Image)
	if !ok {
		return
	}
	cfg, err := s.store.GetAppEnvConfig(c, a.ID, e.ID)
	if s.storeErr(c, err) {
		return
	}
	spec, err := deploy.RenderSpec(cfg, image, 0)
	if err != nil {
		s.internal(c, err)
		return
	}
	s.release(c, a, e, spec, nil)
}

func (s *Server) rollbackRelease(c *gin.Context) {
	p, a, e, ok := s.appEnv(c)
	if !ok || !s.canRelease(c, p, e) {
		return
	}
	id, ok := idParam(c, "release")
	if !ok {
		return
	}
	old, err := s.store.GetRelease(c, a.ID, id)
	if s.storeErr(c, err) {
		return
	}
	if old.EnvironmentID != e.ID {
		abort(c, http.StatusBadRequest, "release belongs to another environment")
		return
	}
	var spec v1.ApplicationSpec
	if err := json.Unmarshal(old.Spec, &spec); err != nil {
		s.internal(c, err)
		return
	}
	s.release(c, a, e, spec, &old.ID)
}

// release records a new release, applies it, and records the outcome.
func (s *Server) release(c *gin.Context, a store.Application, e store.Environment, spec v1.ApplicationSpec, rollbackOf *int64) {
	uid, _ := claimsFrom(c).UserID()
	spec.Release = 0
	raw, _ := json.Marshal(spec)
	r := store.Release{ApplicationID: a.ID, EnvironmentID: e.ID, Image: spec.Image, Spec: raw, RollbackOf: rollbackOf, CreatedBy: &uid}
	if s.storeErr(c, s.store.CreateRelease(c, &r)) {
		return
	}
	spec.Release = r.ID

	err := func() error {
		cs, rc, err := s.clusters.Client(c, e.ClusterID)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(c, 30*time.Second)
		defer cancel()
		return deploy.Apply(ctx, rc, cs, e.Namespace, a.Name, spec)
	}()
	r.Status, r.Message = "applied", ""
	if err != nil {
		r.Status, r.Message = "failed", err.Error()
	}
	// Record outcome even if the client went away.
	if uerr := s.store.SetReleaseStatus(context.WithoutCancel(c), r.ID, r.Status, r.Message); uerr != nil {
		s.log.Error("set release status", "release", r.ID, "err", uerr)
	}
	code := http.StatusCreated
	if err != nil {
		code = http.StatusBadGateway
	}
	c.JSON(code, r)
}

// resolveImage accepts a full image reference, or a bare tag expanded via the app's registry.
func (s *Server) resolveImage(c *gin.Context, a store.Application, in string) (string, bool) {
	if in != "" && !containsAny(in, "/:@") {
		if a.RegistryIntegrationID == nil || a.ImageRepo == "" {
			abort(c, http.StatusBadRequest, "bare tag given but application has no registry/image repo configured")
			return "", false
		}
		reg, err := s.integrations.Registry(c, *a.RegistryIntegrationID)
		if err != nil {
			s.internal(c, err)
			return "", false
		}
		in = reg.ImageRef(a.ImageRepo, in)
	}
	if !imageRef.MatchString(in) {
		abort(c, http.StatusBadRequest, "image must be a full reference with tag or digest, e.g. harbor.example.com/proj/app:1.0")
		return "", false
	}
	return in, true
}

func containsAny(s, chars string) bool {
	for _, r := range s {
		for _, c := range chars {
			if r == c {
				return true
			}
		}
	}
	return false
}

func (s *Server) listReleases(c *gin.Context) {
	p := projectFrom(c)
	a, err := s.store.GetApplication(c, p.ID, c.Param("app"))
	if s.storeErr(c, err) {
		return
	}
	envID, _ := strconv.ParseInt(c.Query("env"), 10, 64)
	rs, err := s.store.ListReleases(c, a.ID, envID, 50)
	if s.storeErr(c, err) {
		return
	}
	c.JSON(http.StatusOK, rs)
}

// appEnvStatus reports the live CR status from the cluster.
func (s *Server) appEnvStatus(c *gin.Context) {
	_, a, e, ok := s.appEnv(c)
	if !ok {
		return
	}
	_, rc, err := s.clusters.Client(c, e.ClusterID)
	if s.storeErr(c, err) {
		return
	}
	ctx, cancel := context.WithTimeout(c, 10*time.Second)
	defer cancel()
	live, err := deploy.Get(ctx, rc, e.Namespace, a.Name)
	if err != nil {
		abort(c, http.StatusBadGateway, err.Error())
		return
	}
	if live == nil {
		c.JSON(http.StatusOK, gin.H{"deployed": false})
		return
	}
	c.JSON(http.StatusOK, gin.H{"deployed": true, "image": live.Spec.Image, "status": live.Status})
}

func validStrategy(spec v1.ApplicationSpec) error {
	st := spec.Strategy
	if st == nil {
		return nil
	}
	if st.TrafficRouting != nil && st.Type != v1.StrategyCanary {
		return errors.New("strategy: trafficRouting only applies to Canary")
	}
	switch st.Type {
	case "", v1.StrategyRolling:
		if len(st.Steps) > 0 || st.AutoPromote {
			return errors.New("strategy: steps/autoPromote only apply to BlueGreen/Canary")
		}
	case v1.StrategyBlueGreen:
		if spec.Port == 0 {
			return errors.New("strategy: BlueGreen requires port")
		}
		if len(st.Steps) > 0 {
			return errors.New("strategy: steps only apply to Canary")
		}
	case v1.StrategyCanary:
		if len(st.Steps) > 20 {
			return errors.New("strategy: at most 20 steps")
		}
		for i, step := range st.Steps {
			switch {
			case step.SetWeight != nil && step.Pause == nil:
				if *step.SetWeight < 0 || *step.SetWeight > 100 {
					return fmt.Errorf("strategy: step %d: setWeight must be 0-100", i)
				}
			case step.Pause != nil && step.SetWeight == nil:
				if d := step.Pause.Duration; d != "" {
					if v, err := time.ParseDuration(d); err != nil || v <= 0 {
						return fmt.Errorf("strategy: step %d: invalid pause duration %q", i, d)
					}
				}
			default:
				return fmt.Errorf("strategy: step %d: set exactly one of setWeight or pause", i)
			}
		}
		if tr := st.TrafficRouting; tr != nil {
			if spec.Port == 0 {
				return errors.New("strategy: trafficRouting requires port")
			}
			switch tr.Provider {
			case v1.TrafficNginx:
				if spec.Ingress == nil || spec.Ingress.Host == "" {
					return errors.New("strategy: nginx trafficRouting requires ingress.host")
				}
				if len(tr.Gateways)+len(tr.Hosts) > 0 {
					return errors.New("strategy: gateways/hosts only apply to istio")
				}
			case v1.TrafficIstio:
				if len(tr.Gateways) > 10 || len(tr.Hosts) > 10 {
					return errors.New("strategy: at most 10 gateways and 10 hosts")
				}
			default:
				return fmt.Errorf("strategy: trafficRouting.provider must be nginx or istio, got %q", tr.Provider)
			}
		}
	default:
		return fmt.Errorf("strategy: unknown type %q", st.Type)
	}
	return nil
}

// controlRollout promotes or aborts a BlueGreen/Canary rollout in progress.
func (s *Server) controlRollout(c *gin.Context) {
	p, a, e, ok := s.appEnv(c)
	if !ok || !s.canRelease(c, p, e) {
		return
	}
	action := deploy.RolloutAction(c.Param("action"))
	switch action {
	case deploy.ActionPromote, deploy.ActionPromoteFull, deploy.ActionAbort, deploy.ActionRetry:
	default:
		abort(c, http.StatusBadRequest, "action must be promote, promote-full, abort or retry")
		return
	}
	_, rc, err := s.clusters.Client(c, e.ClusterID)
	if s.storeErr(c, err) {
		return
	}
	ctx, cancel := context.WithTimeout(c, 10*time.Second)
	defer cancel()
	live, err := deploy.Get(ctx, rc, e.Namespace, a.Name)
	if err != nil {
		abort(c, http.StatusBadGateway, err.Error())
		return
	}
	if live == nil || !live.Spec.Strategy.Progressive() {
		abort(c, http.StatusConflict, "app is not deployed with a BlueGreen/Canary strategy")
		return
	}
	if err := deploy.ControlRollout(ctx, rc, e.Namespace, a.Name, action); err != nil {
		abort(c, http.StatusBadGateway, err.Error())
		return
	}
	c.Status(http.StatusNoContent)
}
