package router

import (
	"github.com/gin-gonic/gin"

	"iot_engine/engine"
)

// ExtendedRouter is the place to add or change routes by hand, on top of
// the ones generated from the spec.
func ExtendedRouter(agent *engine.Engine) *gin.Engine {
	// Add &/ Modify the routes
	// Ex: router.GET('/custom-route', <controller>)
	var router = DynamicRouter(agent)
	return router
}
