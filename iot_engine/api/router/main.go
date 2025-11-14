package router

import "github.com/gin-gonic/gin"


func ExtendedRouter() *gin.Engine {
	// Add &/ Modify the routes
	// Ex: router.GET('/custom-route', <controller>)
	var router = DynamicRouter()
	return router
}