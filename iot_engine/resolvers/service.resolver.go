package resolvers

import (
	"github.com/patrickmn/go-cache"
	// "github.com/gin-gonic/gin"
	"database/sql"
	"fmt"
	"github.com/Jeffail/gabs/v2"
	"github.com/gobuffalo/packr"

	protocols "iot_engine/pistons"
)

type MultiplexerPayload struct {
	Path string // Url
	Method string // Request Method
	WorkloadName string // Name of the workload (metadata.name)
	Schema string // OpenAPI requestBody format from the user
	WorkLoadDefinition string // Workload definitino from the user specified yaml
}

type MultiplexerAgent struct {
	SystemCache *cache.Cache // Central cache instance
	Database *sql.DB // Db Connection Object
	TelnetAgent *protocols.TelnetAgent // Telnet all device connections
	ModbusAgent *protocols.ModbusAgent // modbus agent (TODO: need to replace with actual type)
}

type DynamicUserServicesResolver struct {
	ServiceJsonFile string // location of the services.json (where all the openapi configured)
	ResolvedService []MultiplexerPayload
	Agent MultiplexerAgent
}

// This should resolve the following
// Path - path from openapi
// Method - request method for every path
// WorkloadName - name of the workload target (metadata.name)
// Schema - JsonSchema of the given url
// @path - service/openapi spec location
func (payload *DynamicUserServicesResolver) Resolve(path string) {
	// Read user provided services / openapi spec all files inside the path
	userProvidedOpenAPISpecFiles := packr.NewBox(path)
	for _, everyOpenApiSpecFile := range userProvidedOpenAPISpecFiles.List() {
		openApiSpecContentAsString, _ := userProvidedOpenAPISpecFiles.FindString(everyOpenApiSpecFile)
		openApiSpecContentAsJson, _ := gabs.ParseJSON([]byte(openApiSpecContentAsString))
		for url, _ := range openApiSpecContentAsJson.Path("paths").ChildrenMap() {
			urlPath := fmt.Sprintf("paths.%s", url)
			for method, _ := range openApiSpecContentAsJson.Path(urlPath).ChildrenMap() {
				multiplexerPayload := MultiplexerPayload{}
				multiplexerPayload.Path = url
				multiplexerPayload.Method = method
				matchLabel := fmt.Sprintf("%s.%s.spec.matchLabel", urlPath, method)
				multiplexerPayload.WorkloadName = openApiSpecContentAsJson.Path(matchLabel).Data().(string)
				requestBodySchemaPath := openApiSpecContentAsJson.Path(urlPath + "." + method).Search("requestBody", "content", "application/json", "schema", "$ref")
				if requestBodySchemaPath != nil {
					requestBodySchema, _ := openApiSpecContentAsJson.JSONPointer(requestBodySchemaPath.Data().(string)[1:])
					multiplexerPayload.Schema = fmt.Sprintf("%s", requestBodySchema)
				}
				payload.ResolvedService = append(payload.ResolvedService, multiplexerPayload)
			}
		}
	}
}

func (payload *DynamicUserServicesResolver) SetSystemCache(systemCache *cache.Cache) {
	payload.Agent.SystemCache = systemCache
}

func (payload *DynamicUserServicesResolver) SetDatabase(database *sql.DB) {
	payload.Agent.Database = database
}

func (payload *DynamicUserServicesResolver) SetTelnetAgent(telnetAgent *protocols.TelnetAgent) {
	payload.Agent.TelnetAgent = telnetAgent
}

func (payload *DynamicUserServicesResolver) SetModbusAgent(modbusAgent *protocols.ModbusAgent) {
	payload.Agent.ModbusAgent = modbusAgent
}
