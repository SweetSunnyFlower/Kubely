package api

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"k8s.io/client-go/kubernetes"

	"github.com/kubely/kubely/internal/build"
	gitp "github.com/kubely/kubely/internal/provider/git"
	"github.com/kubely/kubely/internal/store"
)

type BuildConfig struct {
	Namespace string `env:"KUBELY_BUILD_NAMESPACE" envDefault:"kubely-builds"`
	build.Images
}

type buildSpec struct {
	Dockerfile        string   `json:"dockerfile"`
	Context           string   `json:"context"`
	AutoBuildBranches []string `json:"autoBuildBranches"`
}

func parseBuildSpec(raw json.RawMessage) buildSpec {
	var b buildSpec
	_ = json.Unmarshal(raw, &b)
	return b
}

// startBuild resolves the commit, records the build and launches the TaskRun.
// Failures after the record exists are stored on the build rather than returned.
func (s *Server) startBuild(ctx context.Context, a store.Application, ref, trigger string, by *int64) (store.Build, error) {
	if a.GitIntegrationID == nil || a.GitRepo == "" || a.RegistryIntegrationID == nil || a.ImageRepo == "" {
		return store.Build{}, errors.New("application needs a git repo and an image repo before it can be built")
	}
	bc, err := s.store.BuildCluster(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return store.Build{}, errors.New("no build cluster configured: an admin must mark one cluster as the build cluster")
	} else if err != nil {
		return store.Build{}, err
	}
	git, err := s.integrations.Git(ctx, *a.GitIntegrationID)
	if err != nil {
		return store.Build{}, err
	}
	reg, err := s.integrations.Registry(ctx, *a.RegistryIntegrationID)
	if err != nil {
		return store.Build{}, err
	}
	repo, err := git.GetRepository(ctx, a.GitRepo)
	if err != nil {
		return store.Build{}, err
	}
	if ref == "" {
		ref = repo.DefaultBranch
	}
	commit, err := git.GetCommit(ctx, a.GitRepo, ref)
	if err != nil {
		return store.Build{}, fmt.Errorf("resolve %q: %w", ref, err)
	}
	msg, _, _ := strings.Cut(commit.Message, "\n")
	b := store.Build{
		ApplicationID: a.ID, Ref: ref, CommitSHA: commit.SHA, CommitMessage: msg, Trigger: trigger, CreatedBy: by,
		ClusterID: &bc.ID, Image: reg.ImageRef(a.ImageRepo, "b{number}-"+commit.SHA[:min(7, len(commit.SHA))]),
	}
	if err := s.store.CreateBuild(ctx, &b); err != nil {
		return b, err
	}

	fail := func(err error) (store.Build, error) {
		b.Status, b.Message = store.BuildFailed, err.Error()
		_ = s.store.FinishBuild(context.WithoutCancel(ctx), b.ID, b.Status, b.Message)
		return b, nil
	}
	gu, gp, err := git.CloneCredentials(ctx)
	if err != nil {
		return fail(err)
	}
	pc, err := reg.PushCredentials(ctx)
	if err != nil {
		return fail(err)
	}
	cs, rc, err := s.clusters.Client(ctx, bc.ID)
	if err != nil {
		return fail(err)
	}
	spec := parseBuildSpec(a.BuildSpec)
	name := fmt.Sprintf("kubely-build-%d", b.ID)
	req := build.Request{
		Namespace: s.buildCfg.Namespace, Name: name,
		Labels:   map[string]string{"kubely.io/application": a.Name, "kubely.io/build": fmt.Sprint(b.ID)},
		CloneURL: repo.CloneURL, GitUser: gu, GitPass: gp, Ref: commit.SHA,
		Dockerfile: spec.Dockerfile, Context: spec.Context, Image: b.Image,
		Registry: pc.Server, RegUser: pc.Username, RegPass: pc.Password,
	}
	sctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := build.Start(sctx, rc, cs, req, s.buildCfg.Images); err != nil {
		return fail(err)
	}
	b.PipelineRun, b.Status = s.buildCfg.Namespace+"/"+name, store.BuildRunning
	if err := s.store.SetBuildRun(ctx, b.ID, b.PipelineRun); err != nil {
		return b, err
	}
	return b, nil
}

func (s *Server) createBuild(c *gin.Context) {
	p := projectFrom(c)
	a, err := s.store.GetApplication(c, p.ID, c.Param("app"))
	if s.storeErr(c, err) {
		return
	}
	var req struct {
		Ref string `json:"ref"`
	}
	if !bind(c, &req) {
		return
	}
	uid, _ := claimsFrom(c).UserID()
	b, err := s.startBuild(c, a, strings.TrimSpace(req.Ref), "manual", &uid)
	if err != nil {
		if b.ID == 0 {
			abort(c, http.StatusBadRequest, err.Error())
		} else {
			s.internal(c, err)
		}
		return
	}
	c.JSON(http.StatusCreated, b)
}

func (s *Server) listBuilds(c *gin.Context) {
	a, err := s.store.GetApplication(c, projectFrom(c).ID, c.Param("app"))
	if s.storeErr(c, err) {
		return
	}
	bs, err := s.store.ListBuilds(c, a.ID, 50)
	if s.storeErr(c, err) {
		return
	}
	c.JSON(http.StatusOK, bs)
}

func (s *Server) appBuild(c *gin.Context) (store.Build, bool) {
	a, err := s.store.GetApplication(c, projectFrom(c).ID, c.Param("app"))
	if s.storeErr(c, err) {
		return store.Build{}, false
	}
	id, ok := idParam(c, "build")
	if !ok {
		return store.Build{}, false
	}
	b, err := s.store.GetBuild(c, a.ID, id)
	return b, !s.storeErr(c, err)
}

func (s *Server) getBuild(c *gin.Context) {
	if b, ok := s.appBuild(c); ok {
		c.JSON(http.StatusOK, b)
	}
}

// buildLogs streams plain-text logs of each step, following while the build runs.
func (s *Server) buildLogs(c *gin.Context) {
	b, ok := s.appBuild(c)
	if !ok {
		return
	}
	if b.ClusterID == nil || b.PipelineRun == "" {
		c.String(http.StatusOK, b.Message+"\n")
		return
	}
	ns, name, _ := strings.Cut(b.PipelineRun, "/")
	cs, rc, err := s.clusters.Client(c, *b.ClusterID)
	if s.storeErr(c, err) {
		return
	}
	// Wait (bounded) for the pod to be scheduled.
	var st build.State
	for i := 0; i < 30; i++ {
		var gone bool
		if st, gone, err = build.Get(c, rc, ns, name); err != nil || gone {
			c.String(http.StatusOK, "build run no longer available\n")
			return
		}
		if st.PodName != "" || st.Done {
			break
		}
		select {
		case <-c.Request.Context().Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
	c.Header("Content-Type", "text/plain; charset=utf-8")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	w := c.Writer
	for _, step := range build.Steps {
		fmt.Fprintf(w, "===== %s =====\n", strings.TrimPrefix(step, "step-"))
		w.Flush()
		if st.PodName == "" {
			break
		}
		rd, err := s.waitLogs(c, cs, ns, st.PodName, step, !st.Done)
		if err != nil {
			fmt.Fprintf(w, "(no logs: %v)\n", err)
			continue
		}
		sc := bufio.NewScanner(rd)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			w.Write(append(sc.Bytes(), '\n'))
			w.Flush()
		}
		rd.Close()
	}
	if st, _, err := build.Get(c, rc, ns, name); err == nil && st.Done {
		fmt.Fprintf(w, "===== %s =====\n", map[bool]string{true: "SUCCEEDED", false: "FAILED: " + st.Message}[st.Succeeded])
	}
}

// waitLogs retries while the step container is still waiting to start.
func (s *Server) waitLogs(c *gin.Context, cs kubernetes.Interface, ns, pod, step string, follow bool) (r io.ReadCloser, err error) {
	for i := 0; i < 150; i++ {
		r, err = build.Logs(c.Request.Context(), cs, ns, pod, step, follow)
		if err == nil || !strings.Contains(err.Error(), "waiting to start") {
			return r, err
		}
		select {
		case <-c.Request.Context().Done():
			return nil, c.Request.Context().Err()
		case <-time.After(2 * time.Second):
		}
	}
	return nil, err
}

// ---- Webhooks ----

// gitWebhook: POST /api/v1/webhooks/git/:id. Unauthenticated; the provider verifies the signature.
func (s *Server) gitWebhook(c *gin.Context) {
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	prov, err := s.integrations.Git(c, id)
	if err != nil {
		abort(c, http.StatusNotFound, "not found")
		return
	}
	ev, err := prov.ParseWebhook(c.Request)
	if errors.Is(err, gitp.ErrBadSignature) {
		abort(c, http.StatusUnauthorized, "bad signature")
		return
	}
	if err != nil {
		abort(c, http.StatusBadRequest, err.Error())
		return
	}
	if ev == nil {
		c.JSON(http.StatusOK, gin.H{"ignored": true})
		return
	}
	branch, isBranch := strings.CutPrefix(ev.Ref, "refs/heads/")
	apps, err := s.store.AppsByRepo(c, id, ev.Repository)
	if s.storeErr(c, err) {
		return
	}
	var started []int64
	for _, a := range apps {
		if !isBranch || !slices.Contains(parseBuildSpec(a.BuildSpec).AutoBuildBranches, branch) {
			continue
		}
		b, err := s.startBuild(context.WithoutCancel(c), a, ev.CommitSHA, "webhook", nil)
		if err != nil {
			s.log.Warn("webhook build", "app", a.ID, "err", err)
			continue
		}
		started = append(started, b.ID)
	}
	c.JSON(http.StatusOK, gin.H{"builds": started})
}

// ---- Status sync ----

// WatchBuilds polls running builds and records terminal states. Run in a goroutine.
func (s *Server) WatchBuilds(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		bs, err := s.store.ActiveBuilds(ctx)
		if err != nil {
			s.log.Error("list active builds", "err", err)
			continue
		}
		for _, b := range bs {
			s.syncBuild(ctx, b)
		}
	}
}

func (s *Server) syncBuild(ctx context.Context, b store.Build) {
	if b.PipelineRun == "" || b.ClusterID == nil {
		if time.Since(b.CreatedAt) > 10*time.Minute {
			_ = s.store.FinishBuild(ctx, b.ID, store.BuildFailed, "build never started")
		}
		return
	}
	_, rc, err := s.clusters.Client(ctx, *b.ClusterID)
	if err != nil {
		return
	}
	ns, name, _ := strings.Cut(b.PipelineRun, "/")
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	st, gone, err := build.Get(cctx, rc, ns, name)
	switch {
	case err != nil:
		return
	case gone:
		_ = s.store.FinishBuild(ctx, b.ID, store.BuildFailed, "TaskRun was deleted")
	case st.Done && st.Succeeded:
		_ = s.store.FinishBuild(ctx, b.ID, store.BuildSucceeded, "")
	case st.Done:
		_ = s.store.FinishBuild(ctx, b.ID, store.BuildFailed, st.Message)
	}
}

// setBuildCluster: PUT /clusters/:id/build {"enabled": bool}
func (s *Server) setBuildCluster(c *gin.Context) {
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if !bind(c, &req) {
		return
	}
	if !req.Enabled {
		cur, err := s.store.BuildCluster(c)
		if err == nil && cur.ID == id {
			id = 0
		} else {
			c.Status(http.StatusNoContent)
			return
		}
	}
	if s.storeErr(c, s.store.SetBuildCluster(c, id)) {
		return
	}
	c.Status(http.StatusNoContent)
}
