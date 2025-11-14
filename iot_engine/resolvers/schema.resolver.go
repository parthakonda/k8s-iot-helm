package resolvers

import (
	"fmt"

	"github.com/Jeffail/gabs/v2"
	"github.com/gobuffalo/packr"
	"github.com/patrickmn/go-cache"

	configs "iot_engine/configs"
)

type Schema struct {
	SchemaPath  string // path of the schema's
	SystemCache *cache.Cache
	loaded      bool
}

// Loads the system schema into cache
// So that it can be used
func (schema *Schema) Load() {
	systemSchema := packr.NewBox(schema.SchemaPath)
	var allSchemas []string
	for _, item := range systemSchema.List() {
		data, _ := systemSchema.FindString(item)
		jsonParsed, _ := gabs.ParseJSON([]byte(data))
		id := jsonParsed.Path("$id").Data().(string)
		// Storing the schema in cache
		// Format
		// Ex: `schema_iot.k8s.api.database.v1.createapi`
		// Ex: `schema_iot.k8s.api.telnet.v1.read`
		schemaName := fmt.Sprintf("%s_%s", "schema", id)
		allSchemas = append(allSchemas, id)
		schema.SystemCache.Set(schemaName, data, cache.NoExpiration)
	}
	schema.SystemCache.Set(configs.ALL_SCHEMAS, allSchemas, cache.NoExpiration)
}

func (schema *Schema) isLoaded() bool {
	return schema.loaded
}
