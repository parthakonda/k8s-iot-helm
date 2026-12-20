// Package api is the agent's HTTP face: the tenants' routes, and the
// operator's endpoints under /-/.
package api

import (
	"crypto/subtle"
	"embed"
	"io/fs"
	"net/http"
	"strings"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"

	"iot_engine/api/controllers"
	"iot_engine/api/middlewares"
	"iot_engine/engine"
	"iot_engine/helpers"
	"iot_engine/platform"
)

var log = helpers.Logger("API")

//go:embed ui
var uiFiles embed.FS

// NewRouter builds the HTTP handler.
//
//	/-/healthz                      liveness, open to all
//	/-/ui                           dashboard (asks for the admin token)
//	/-/status, /-/metrics           everything, for the operator (admin token)
//	/-/tenants/<t>/reload           re-read a tenant's manifests (admin token)
//	/-/tenants/<t>/simulators/<s>/start|stop
//
//	single tenant:  every other path is one of the tenant's routes
//	multi tenant:   /t/<tenant>/...        the tenant's routes (API key)
//	                /t/<tenant>/-/status   the tenant's own status (API key)
//	                /t/<tenant>/-/simulators/<s>/start|stop
func NewRouter(agent *platform.Platform, adminToken string) *gin.Engine {
	router := gin.New()
	router.Use(gin.Logger(), gin.Recovery())
	policy := cors.DefaultConfig()
	policy.AllowAllOrigins = true
	policy.AllowHeaders = append(policy.AllowHeaders, "Authorization", "X-API-Key")
	router.Use(cors.New(policy))
	router.Use(middlewares.RequestIdMiddleware())
	server := &server{agent: agent, adminToken: adminToken}

	router.GET("/-/healthz", server.health)
	assets, _ := fs.Sub(uiFiles, "ui")
	router.GET("/-/ui", func(c *gin.Context) { c.Redirect(http.StatusFound, "/-/ui/") })
	router.GET("/-/ui/*file", func(c *gin.Context) {
		// The dashboard only ever loads its own files.
		c.Header("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'")
		c.Header("X-Content-Type-Options", "nosniff")
		c.FileFromFS(c.Param("file"), http.FS(assets))
	})

	admin := router.Group("/-", server.requireAdmin)
	admin.GET("/status", func(c *gin.Context) { c.JSON(http.StatusOK, agent.Status()) })
	admin.GET("/metrics", func(c *gin.Context) {
		c.Data(http.StatusOK, "text/plain; version=0.0.4; charset=utf-8", []byte(agent.Metrics()))
	})
	admin.POST("/tenants/:tenant/reload", server.reload)
	admin.POST("/tenants/:tenant/simulators/:simulator/:action", func(c *gin.Context) {
		tenant := agent.Tenant(c.Param("tenant"))
		if tenant == nil {
			controllers.Error(c, http.StatusNotFound, "no such tenant")
			return
		}
		server.switchSimulator(c, tenant, c.Param("simulator"), c.Param("action"))
	})

	router.NoRoute(server.tenantRoute)
	return router
}

type server struct {
	agent      *platform.Platform
	adminToken string
}

// presentedKey reads the caller's key from "Authorization: Bearer ..." or
// "X-API-Key".
func presentedKey(c *gin.Context) string {
	if header := c.GetHeader("Authorization"); strings.HasPrefix(header, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
	}
	return c.GetHeader("X-API-Key")
}

func (s *server) isAdmin(c *gin.Context) bool {
	key := presentedKey(c)
	return s.adminToken != "" && key != "" && subtle.ConstantTimeCompare([]byte(key), []byte(s.adminToken)) == 1
}

func (s *server) requireAdmin(c *gin.Context) {
	if !s.isAdmin(c) {
		c.Header("WWW-Authenticate", `Bearer realm="admin"`)
		controllers.Error(c, http.StatusUnauthorized, "the admin token is required")
		c.Abort()
	}
}

func (s *server) health(c *gin.Context) {
	state := "ok"
	for _, tenant := range s.agent.Tenants() {
		if tenant.Engine() == nil {
			state = "degraded"
		}
	}
	c.JSON(http.StatusOK, gin.H{"status": state})
}

func (s *server) reload(c *gin.Context) {
	tenant := s.agent.Tenant(c.Param("tenant"))
	if tenant == nil {
		controllers.Error(c, http.StatusNotFound, "no such tenant")
		return
	}
	if err := tenant.Reload(); err != nil {
		controllers.Error(c, http.StatusUnprocessableEntity, "the tenant's manifests are not valid; it keeps running as it was", err.Error())
		return
	}
	c.JSON(http.StatusOK, tenant.Status())
}

func (s *server) switchSimulator(c *gin.Context, tenant *platform.Tenant, name, action string) int {
	status := http.StatusOK
	usable := tenant.Use(func(agent *engine.Engine) {
		simulator := agent.Simulator(name)
		switch {
		case simulator == nil:
			status = controllers.Error(c, http.StatusNotFound, "no such simulator")
		case action == "start":
			if err := simulator.Start(); err != nil {
				status = controllers.Error(c, http.StatusConflict, err.Error())
				return
			}
			c.JSON(http.StatusOK, simulator.Status())
		case action == "stop":
			simulator.Stop()
			c.JSON(http.StatusOK, simulator.Status())
		default:
			status = controllers.Error(c, http.StatusNotFound, "the action must be start or stop")
		}
	})
	if !usable {
		return controllers.Error(c, http.StatusServiceUnavailable, "the tenant is not loaded")
	}
	return status
}

// tenantRoute serves everything that is not an operator endpoint.
func (s *server) tenantRoute(c *gin.Context) {
	path := c.Request.URL.Path
	if strings.HasPrefix(path, "/-/") {
		controllers.Error(c, http.StatusNotFound, "no such endpoint")
		return
	}
	var tenant *platform.Tenant
	if s.agent.MultiTenant() {
		rest, isTenantPath := strings.CutPrefix(path, "/t/")
		name, remainder, _ := strings.Cut(rest, "/")
		if !isTenantPath || name == "" {
			controllers.Error(c, http.StatusNotFound, "routes live under /t/<tenant>/")
			return
		}
		tenant = s.agent.Tenant(name)
		// An unknown tenant and a wrong key look the same from outside, so
		// that tenant names cannot be guessed.
		if tenant == nil || !(tenant.Authorized(presentedKey(c)) || s.isAdmin(c)) {
			c.Header("WWW-Authenticate", `Bearer realm="tenant"`)
			controllers.Error(c, http.StatusUnauthorized, "a valid API key for this tenant is required")
			return
		}
		path = "/" + remainder
	} else {
		tenant = s.agent.Tenant(platform.DefaultTenant)
	}

	// The tenant's own corner of the operator endpoints.
	if s.agent.MultiTenant() && strings.HasPrefix(path, "/-/") {
		parts := strings.Split(strings.Trim(path, "/"), "/")
		switch {
		case c.Request.Method == http.MethodGet && len(parts) == 2 && parts[1] == "status":
			c.JSON(http.StatusOK, tenant.Status())
		case c.Request.Method == http.MethodPost && len(parts) == 4 && parts[1] == "simulators":
			s.switchSimulator(c, tenant, parts[2], parts[3])
		default:
			controllers.Error(c, http.StatusNotFound, "no such endpoint")
		}
		return
	}

	status := http.StatusOK
	usable := tenant.Use(func(agent *engine.Engine) {
		service, params := tenant.Route(agent, c.Request.Method, path)
		if service == nil {
			status = controllers.Error(c, http.StatusNotFound, "no such route")
			return
		}
		status = controllers.Serve(c, agent, service, params)
	})
	if !usable {
		status = controllers.Error(c, http.StatusServiceUnavailable, "the tenant is not loaded; its manifests need fixing")
	}
	tenant.Count(status)
}
