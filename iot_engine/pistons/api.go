package pistons

import (
	"encoding/json"
	"strconv"

	"github.com/gin-gonic/gin"
	_ "github.com/lib/pq" // dialect for postgres
	"github.com/patrickmn/go-cache"
)

// RESTApi - Reusable API
type RESTApi struct {
	TableName  string
	Schema     string
	LookupName string
}

// Returns the specified key from request,
// if not found then returns the default value
func (api *RESTApi) getStr(c *gin.Context, key string, defaultValue string) string {
	// need to read the payload
	return defaultValue
}

func (api *RESTApi) getInt(c *gin.Context, key string, defaultValue int) int {
	// need to read the payload
	keyValue := ""
	if keyValue != "" {
		newKeyValue, err := strconv.Atoi(keyValue)
		if err != nil {
			panic(err)
		}
		return int(newKeyValue)
	}
	return defaultValue
}

func (api *RESTApi) getSchema(SystemCache *cache.Cache) []byte {
	_schema, _ := SystemCache.Get("schema")
	payloadSchema, _ := _schema.(map[string]interface{})
	components, _ := payloadSchema["components"].(map[string]interface{})
	schemas, _ := components["schemas"].(map[string]interface{})
	desiredSchema, _ := schemas[api.Schema].(map[string]interface{})
	desiredSchema["additionalProperties"] = false
	schema, _ := json.Marshal(desiredSchema)
	return schema
}

// List - `GET` method
func (api *RESTApi) List(SystemCache *cache.Cache) func(c *gin.Context) {
	return func(c *gin.Context) {
		page := api.getInt(c, "page", 1)
		limit := api.getInt(c, "limit", 20) // TODO: can be taken from config
		orderBy := api.getStr(c, "orderBy", "")
		database := Database{
			TableName:   api.TableName,
			SystemCache: SystemCache,
		}
		response := database.Select(page, limit, orderBy)
		c.JSON(200, response)
	}
}
