package router

import (
	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"

	"iot_engine/api/controllers"
	"iot_engine/api/middlewares"
	"iot_engine/engine"
)

// DynamicRouter builds one route per service found in the user's spec.
func DynamicRouter(agent *engine.Engine) *gin.Engine {
	router := gin.New()
	router.Use(gin.Logger(), gin.Recovery())
	// Cors Configuration to allow from *
	router.Use(cors.Default())
	// Configure middlewares
	router.Use(middlewares.RequestIdMiddleware())

	for _, service := range agent.Services {
		router.Handle(service.Method, service.RoutePath, controllers.DynamicController(agent, service))
	}
	return router
}
