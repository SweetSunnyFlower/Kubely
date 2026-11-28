package api

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"

	"github.com/kubely/kubely/internal/observe"
	"github.com/kubely/kubely/internal/store"
)

// appEnvCluster resolves :app/:env and returns clients for the env's cluster.
func (s *Server) appEnvCluster(c *gin.Context) (store.Project, store.Application, store.Environment, kubernetes.Interface, *rest.Config, bool) {
	p, a, e, ok := s.appEnv(c)
	if !ok {
		return p, a, e, nil, nil, false
	}
	cs, rc, err := s.clusters.Client(c, e.ClusterID)
	if s.storeErr(c, err) {
		return p, a, e, nil, nil, false
	}
	return p, a, e, cs, rc, true
}

func (s *Server) listPods(c *gin.Context) {
	_, a, e, cs, rc, ok := s.appEnvCluster(c)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(c, 10*time.Second)
	defer cancel()
	pods, err := observe.Pods(ctx, cs, rc, e.Namespace, a.Name)
	if err != nil {
		abort(c, http.StatusBadGateway, err.Error())
		return
	}
	c.JSON(http.StatusOK, pods)
}

func (s *Server) listEvents(c *gin.Context) {
	_, a, e, cs, _, ok := s.appEnvCluster(c)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(c, 10*time.Second)
	defer cancel()
	evs, err := observe.Events(ctx, cs, e.Namespace, a.Name)
	if err != nil {
		abort(c, http.StatusBadGateway, err.Error())
		return
	}
	if evs == nil {
		evs = []observe.Event{}
	}
	c.JSON(http.StatusOK, evs)
}

// checkPod ensures :pod belongs to the app; writes the error response if not.
func (s *Server) checkPod(c *gin.Context, cs kubernetes.Interface, ns, app string) (*corev1.Pod, bool) {
	ctx, cancel := context.WithTimeout(c, 10*time.Second)
	defer cancel()
	p, err := observe.CheckPod(ctx, cs, ns, app, c.Param("pod"))
	switch {
	case err == nil:
		return p, true
	case observe.IsNotFound(err), errors.Is(err, observe.ErrNotOwned):
		abort(c, http.StatusNotFound, "pod not found")
	default:
		abort(c, http.StatusBadGateway, err.Error())
	}
	return nil, false
}

func pickContainer(p *corev1.Pod, want string) (string, bool) {
	for _, ct := range p.Spec.Containers {
		if ct.Name == want || (want == "" && ct.Name == "app") {
			return ct.Name, true
		}
	}
	if want == "" && len(p.Spec.Containers) > 0 {
		return p.Spec.Containers[0].Name, true
	}
	return "", false
}

// podLogs streams container logs as text. Query: container, follow, previous, tail.
func (s *Server) podLogs(c *gin.Context) {
	_, a, e, cs, _, ok := s.appEnvCluster(c)
	if !ok {
		return
	}
	pod, ok := s.checkPod(c, cs, e.Namespace, a.Name)
	if !ok {
		return
	}
	container, ok := pickContainer(pod, c.Query("container"))
	if !ok {
		abort(c, http.StatusBadRequest, "unknown container")
		return
	}
	tail, _ := strconv.ParseInt(c.DefaultQuery("tail", "500"), 10, 64)
	if tail <= 0 || tail > 10000 {
		tail = 500
	}
	rd, err := observe.Logs(c.Request.Context(), cs, e.Namespace, pod.Name, observe.LogOptions{
		Container: container, Follow: c.Query("follow") == "true", Previous: c.Query("previous") == "true", TailLines: tail})
	if err != nil {
		abort(c, http.StatusBadGateway, err.Error())
		return
	}
	defer rd.Close()
	c.Header("Content-Type", "text/plain; charset=utf-8")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	sc := bufio.NewScanner(rd)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		if _, err := c.Writer.Write(append(sc.Bytes(), '\n')); err != nil {
			return
		}
		c.Writer.Flush()
	}
}

// Browsers can't set headers on WebSocket requests, so the token is carried in
// the subprotocol list as ["kubely", "bearer.<jwt>"]; we reply with "kubely".
const wsProtocol = "kubely"

func wsToken(r *http.Request) string {
	for _, p := range websocket.Subprotocols(r) {
		if t, ok := strings.CutPrefix(p, "bearer."); ok {
			return t
		}
	}
	return ""
}

var upgrader = websocket.Upgrader{
	Subprotocols:    []string{wsProtocol},
	ReadBufferSize:  4096,
	WriteBufferSize: 16384,
	// Default CheckOrigin requires Origin to match Host (same-origin only).
}

// termMsg is a client->server frame.
type termMsg struct {
	Type string `json:"type"` // stdin | resize
	Data string `json:"data,omitempty"`
	Cols uint16 `json:"cols,omitempty"`
	Rows uint16 `json:"rows,omitempty"`
}

type sizeQueue chan remotecommand.TerminalSize

func (q sizeQueue) Next() *remotecommand.TerminalSize {
	sz, ok := <-q
	if !ok {
		return nil
	}
	return &sz
}

// wsWriter serializes stdout frames onto the socket.
type wsWriter struct {
	mu   sync.Mutex
	conn *websocket.Conn
}

func (w *wsWriter) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	_ = w.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if err := w.conn.WriteMessage(websocket.BinaryMessage, b); err != nil {
		return 0, err
	}
	return len(b), nil
}

const termIdleTimeout = 30 * time.Minute

// podExec opens an interactive shell. Same permission as releasing: developers,
// or owners only for protected environments. Every session is logged.
func (s *Server) podExec(c *gin.Context) {
	p, a, e, cs, rc, ok := s.appEnvCluster(c)
	if !ok || !s.canRelease(c, p, e) {
		return
	}
	pod, ok := s.checkPod(c, cs, e.Namespace, a.Name)
	if !ok {
		return
	}
	container, ok := pickContainer(pod, c.Query("container"))
	if !ok {
		abort(c, http.StatusBadRequest, "unknown container")
		return
	}
	conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return // upgrader already wrote the response
	}
	defer conn.Close()
	target := "project:" + p.Name + " app:" + a.Name + " env:" + e.Name + " pod:" + pod.Name
	s.audit(c, "terminal.open", target, gin.H{"container": container}, http.StatusSwitchingProtocols)
	started := time.Now()
	defer func() {
		s.audit(c, "terminal.close", target, gin.H{"container": container,
			"durationSeconds": int(time.Since(started).Seconds())}, 0)
	}()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stdinR, stdinW := io.Pipe()
	sizes := make(sizeQueue, 4)
	out := &wsWriter{conn: conn}

	go func() { // socket -> stdin / resize
		defer cancel()
		defer stdinW.Close()
		defer close(sizes)
		conn.SetReadLimit(64 * 1024)
		for {
			_ = conn.SetReadDeadline(time.Now().Add(termIdleTimeout))
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var m termMsg
			if json.Unmarshal(data, &m) != nil {
				continue
			}
			switch m.Type {
			case "stdin":
				if _, err := stdinW.Write([]byte(m.Data)); err != nil {
					return
				}
			case "resize":
				if m.Cols > 0 && m.Rows > 0 {
					select {
					case sizes <- remotecommand.TerminalSize{Width: m.Cols, Height: m.Rows}:
					default:
					}
				}
			}
		}
	}()

	// Prefer bash, fall back to sh.
	cmd := []string{"/bin/sh", "-c", "command -v bash >/dev/null && exec bash || exec sh"}
	err = observe.Exec(ctx, cs, rc, e.Namespace, pod.Name, container, cmd, stdinR, out, sizes)
	msg := "\r\n[session closed]\r\n"
	if err != nil && ctx.Err() == nil {
		msg = "\r\n[error: " + err.Error() + "]\r\n"
	}
	_, _ = out.Write([]byte(msg))
	out.mu.Lock()
	_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""),
		time.Now().Add(time.Second))
	out.mu.Unlock()
}

// appMetrics proxies a whitelisted Prometheus range query for the app's pods.
// ?metric=cpu|memory|restarts&range=1h (max 7d).
func (s *Server) appMetrics(c *gin.Context) {
	_, a, e, ok := s.appEnv(c)
	if !ok {
		return
	}
	cl, err := s.store.GetCluster(c, e.ClusterID)
	if s.storeErr(c, err) {
		return
	}
	if cl.PrometheusURL == "" {
		abort(c, http.StatusNotFound, "no Prometheus URL configured for this cluster")
		return
	}
	rng, err := time.ParseDuration(c.DefaultQuery("range", "1h"))
	if err != nil || rng < 5*time.Minute || rng > 7*24*time.Hour {
		abort(c, http.StatusBadRequest, "range must be between 5m and 168h")
		return
	}
	ctx, cancel := context.WithTimeout(c, 25*time.Second)
	defer cancel()
	series, err := observe.QueryRange(ctx, cl.PrometheusURL, c.DefaultQuery("metric", "cpu"), e.Namespace, a.Name, rng)
	if err != nil {
		abort(c, http.StatusBadGateway, err.Error())
		return
	}
	c.JSON(http.StatusOK, series)
}
