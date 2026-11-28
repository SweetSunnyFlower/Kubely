package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
)

// ServeWeb serves the built SPA from dir; unknown non-API paths get index.html.
func (s *Server) ServeWeb(dir string) { s.webDir = dir }

func (s *Server) mountWeb(r *gin.Engine) {
	if s.webDir == "" {
		return
	}
	fs := http.FileServer(http.Dir(s.webDir))
	index := filepath.Join(s.webDir, "index.html")
	r.NoRoute(func(c *gin.Context) {
		p := c.Request.URL.Path
		if strings.HasPrefix(p, "/api/") || (c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead) {
			abort(c, http.StatusNotFound, "not found")
			return
		}
		if st, err := os.Stat(filepath.Join(s.webDir, filepath.Clean("/"+p))); err == nil && !st.IsDir() {
			if strings.HasPrefix(p, "/assets/") {
				c.Header("Cache-Control", "public, max-age=31536000, immutable")
			}
			fs.ServeHTTP(c.Writer, c.Request)
			return
		}
		c.Header("Cache-Control", "no-cache")
		c.File(index)
	})
}
