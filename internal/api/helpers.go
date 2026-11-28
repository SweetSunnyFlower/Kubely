package api

import (
	"errors"
	"net/http"
	"regexp"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/kubely/kubely/internal/store"
)

// dnsLabel matches Kubernetes DNS-1123 labels; used for project/app/env/cluster names.
var dnsLabel = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)

func validName(n string) bool { return dnsLabel.MatchString(n) }

func idParam(c *gin.Context, name string) (int64, bool) {
	id, err := strconv.ParseInt(c.Param(name), 10, 64)
	if err != nil || id <= 0 {
		abort(c, http.StatusBadRequest, "invalid "+name)
		return 0, false
	}
	return id, true
}

func bind(c *gin.Context, v any) bool {
	if err := c.ShouldBindJSON(v); err != nil {
		abort(c, http.StatusBadRequest, "invalid request body: "+err.Error())
		return false
	}
	return true
}

// storeErr maps store sentinels to HTTP responses; returns true if it handled err.
func (s *Server) storeErr(c *gin.Context, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, store.ErrNotFound):
		abort(c, http.StatusNotFound, "not found")
	case errors.Is(err, store.ErrConflict):
		abort(c, http.StatusConflict, "already exists")
	case errors.Is(err, store.ErrInvalidRef):
		abort(c, http.StatusConflict, "referenced resource missing or still in use")
	default:
		s.internal(c, err)
	}
	return true
}
