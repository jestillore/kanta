// Package api builds the HTTP engine and mounts every route.
package api

import (
	"io/fs"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"kanta/internal/admin"
	"kanta/internal/catalog"
	"kanta/internal/httpx"
	"kanta/internal/session"
)

// Deps are the services the router mounts.
type Deps struct {
	Catalog  *catalog.Service
	Sessions *session.Handlers
	// Admin is nil when the admin panel is off.
	Admin          *admin.Handlers
	Web            fs.FS
	DevProxy       string
	TrustedProxies []string
}

// NewEngine builds the Gin engine, the same way in production and tests.
func NewEngine(d Deps) (*gin.Engine, error) {
	r := gin.New()
	r.Use(gin.Recovery(), httpx.AccessLog())
	// Only the configured proxies may set the client address; nil trusts none.
	var proxies []string
	if len(d.TrustedProxies) > 0 {
		proxies = d.TrustedProxies
	}
	if err := r.SetTrustedProxies(proxies); err != nil {
		return nil, err
	}

	r.GET("/healthz", func(c *gin.Context) { c.String(http.StatusOK, "ok") })

	api := r.Group("/api", httpx.NoStore(), httpx.LimitBody(httpx.MaxBody))
	d.Catalog.Mount(api)
	d.Sessions.Mount(api)
	if d.Admin != nil {
		// Its own group: uploads need a bigger body limit than the rest of /api.
		d.Admin.Mount(r.Group("/api/admin", httpx.NoStore()))
	}

	var web gin.HandlerFunc
	if d.DevProxy != "" {
		h, err := devProxy(d.DevProxy)
		if err != nil {
			return nil, err
		}
		web = h
	} else {
		web = newSPAHandler(d.Web).serve
	}
	r.NoRoute(func(c *gin.Context) {
		if strings.HasPrefix(c.Request.URL.Path, "/api/") {
			c.Header("Cache-Control", "no-store")
			httpx.Error(c, http.StatusNotFound, "not found")
			return
		}
		web(c)
	})
	return r, nil
}
