package resolvers

import (
	"fmt"
	"strings"

	"github.com/Jeffail/gabs/v2"
	"github.com/ghodss/yaml"
	"github.com/gobuffalo/packr"
	"github.com/patrickmn/go-cache"

	configs "iot_engine/configs"
	helpers "iot_engine/helpers"
)

type Workload struct {
	WorkloadPath string // path of the schema's
	SystemCache  *cache.Cache
	loaded       bool
}

// Loads the system schema into cache
// So that it can be used
func (workload *Workload) Load() {
	userWorkloadDefinitionFiles := packr.NewBox(workload.WorkloadPath)
	// allWorkLoads := make(map[string]string)
	for _, everyDefinitionFile := range userWorkloadDefinitionFiles.List() {
		workloadDefinitionAsYamlString, _ := userWorkloadDefinitionFiles.FindString(everyDefinitionFile)
		workload.SystemCache.Set(everyDefinitionFile, workloadDefinitionAsYamlString, cache.NoExpiration)
	}
}

// Old func for ref
// Deprecated
func (workload *Workload) LoadMore() {
	userWorkloadDefinitionFiles := packr.NewBox(workload.WorkloadPath)
	allWorkLoads := make(map[string]string)
	for _, everyDefinitionFile := range userWorkloadDefinitionFiles.List() {
		workloadDefinitionAsYamlString, _ := userWorkloadDefinitionFiles.FindString(everyDefinitionFile)
		workloadDefinitionAsJsonString, _ := yaml.YAMLToJSON([]byte(workloadDefinitionAsYamlString))
		workloadDefinitionAsJson, _ := gabs.ParseJSON(workloadDefinitionAsJsonString)
		resourceName := workloadDefinitionAsJson.Path("metadata.name").Data().(string)
		workloadCacheKey := fmt.Sprintf("workload_%s", resourceName)
		// Get schemaName
		protocol := strings.ToLower(workloadDefinitionAsJson.Path("protocol").Data().(string))
		version := workloadDefinitionAsJson.Path("apiVersion").Data().(string)
		kind := workloadDefinitionAsJson.Path("Kind").Data().(string)
		schemaName := fmt.Sprintf("%s_%s.%s.%s.%s", "schema", "iot.k8s.api", protocol, version, kind)
		allWorkLoads[resourceName] = schemaName
		workload.SystemCache.Set(workloadCacheKey, workloadDefinitionAsJsonString, cache.NoExpiration)
	}
	workload.SystemCache.Set(configs.ALL_WORKLOADS, allWorkLoads, cache.NoExpiration)
}

// Which will validates all the user workloads against system schema
func (workload *Workload) Validate() bool {
	allWorkLoads, workloadsFound := workload.SystemCache.Get(configs.ALL_WORKLOADS)
	if !workloadsFound {
		fmt.Printf("Workloads not found")
		return false
	}
	workloadError := false
	for workloadName, schema := range allWorkLoads.(map[string]string) {
		// Get workload definition
		fmt.Println("► Validating workload", workloadName)
		isError := false
		var definitionError helpers.ValidationError
		workloadDefinition, workloadDefinitionFound := workload.SystemCache.Get("workload_" + workloadName)
		if !workloadDefinitionFound {
			error := helpers.ValidationError{
				Message: []string{
					"Workload definition not found",
				},
			}
			fmt.Printf("Workload definition not found")
			isError = true
			definitionError = error
		}
		workloadDefinition = fmt.Sprintf("%s", workloadDefinition)
		// Get schema definition
		schemaDefinition, schemaDefinitionFound := workload.SystemCache.Get(schema)
		if !schemaDefinitionFound {
			error := helpers.ValidationError{
				Message: []string{
					"Schema definition not found",
				},
			}
			fmt.Printf("Schema definition not found")
			isError = true
			definitionError = error
		}
		// Validate workload definition and schemadefinition
		isError, definitionError = helpers.Validate(schemaDefinition.(string), workloadDefinition.(string))
		if !workloadError {
			workloadError = isError
		}
		if isError {
			for _, desc := range definitionError.Errors {
				fmt.Println("╠ •", desc.Field(), " - ", desc.Description())
			}
		} else {
			fmt.Println("╠ • No Errors Found")
		}
	}
	return workloadError
}

func (workload *Workload) GetWorkloadDefinition(workloadName string) (string, bool) {
	workloadDefinition, workloadDefinitionFound := workload.SystemCache.Get(workloadName)
	workloadDefinition = fmt.Sprintf("%s", workloadDefinition)
	return workloadDefinition.(string), workloadDefinitionFound
}
