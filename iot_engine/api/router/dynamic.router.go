package router

import (
	"flag"
	"fmt"
	"iot_engine/api/controllers"
	"iot_engine/api/middlewares"
	"iot_engine/loaders"
	"os"
	"strings"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"github.com/patrickmn/go-cache"

	"iot_engine/configs"
	"iot_engine/resolvers"
)

func getSystemCache() (systemCache *cache.Cache) {
	systemCache = cache.New(cache.NoExpiration, 10*time.Minute)
	return systemCache
}

// DynamicRouter - For building routes from user given spec
func DynamicRouter() *gin.Engine {
	systemCache := getSystemCache()

	// Arguments Parsing
	var systemSchemaPath string
	var bindingsPath string
	var userServicesPath string
	var userWorkloadsPath string
	var configMapsPath string
	var secretsPath string
	var valuesPath string

	// TODO: These all should go away with auto detection
	flag.StringVar(&systemSchemaPath, "schema", "", "System schema definition for the validations..")
	flag.StringVar(&bindingsPath, "bindings", "", "System reusabled binding")
	flag.StringVar(&userServicesPath, "services", "", "Services folder path for local or remote.")
	flag.StringVar(&userWorkloadsPath, "workloads", "", "Workloads folder path for local or remote.")
	flag.StringVar(&configMapsPath, "configmaps", "", "Loading confirmaps")
	flag.StringVar(&secretsPath, "secrets", "", "Loading configuration for the secrets")
	flag.StringVar(&valuesPath, "values", "", "Loading configurations for the values")
	flag.Parse()

	fmt.Println(systemSchemaPath)
	fmt.Println(bindingsPath)
	fmt.Println(userServicesPath)
	fmt.Println(userWorkloadsPath)
	fmt.Println(configMapsPath)
	fmt.Println(secretsPath)
	fmt.Println(valuesPath)
	// Loading extra bindings
	templateDefinitions := loaders.LoadTemplates(bindingsPath)
	configMapDefinitions := loaders.LoadConfigMaps("../userspec/configmap")
	secretDefinitions := loaders.LoadSecrets("../userspec/secrets")
	valuesDefinitions := loaders.LoadValues("../userspec/values")

	systemCache.Set("templates", templateDefinitions, cache.NoExpiration)
	systemCache.Set("configmaps", configMapDefinitions, cache.NoExpiration)
	systemCache.Set("secrets", secretDefinitions, cache.NoExpiration)
	systemCache.Set("values", valuesDefinitions, cache.NoExpiration)

	// Read all in-built schema rules
	schemaResolver := resolvers.Schema{
		SchemaPath:  systemSchemaPath,
		SystemCache: systemCache,
	}
	// Load - will load the all the system schemas into cache
	// to get referred later for validation
	schemaResolver.Load()

	// Read the user provided services
	userServices := resolvers.DynamicUserServicesResolver{}
	userServices.Resolve(userServicesPath)
	userServices.SetSystemCache(systemCache)

	// Read the user workloads
	userWorkloads := resolvers.Workload{
		WorkloadPath: userWorkloadsPath,
		SystemCache:  systemCache,
	}
	userWorkloads.Load()
	// TODO: Depends on flag we can make it strict or not
	// --skip-validation (like helm/k8 takes)
	// userWorkloads.Validate()

	router := gin.Default()
	// Cors Configuration to allow from *
	router.Use(cors.Default())
	// Configure middlewares
	router.Use(middlewares.RequestIdMiddleware())

	for _, everyService := range userServices.ResolvedService {
		workloadDefinition, workloadDefinitionFound := userWorkloads.GetWorkloadDefinition(everyService.WorkloadName)
		if !workloadDefinitionFound {
			fmt.Fprintf(os.Stderr, "error: Invalid operation provided '%v' for the service/path '%v'\n", everyService.WorkloadName, everyService.Path)
			os.Exit(1) // Exit on invalid operations provided
		}
		// Set workload definition for every service
		everyService.WorkLoadDefinition = workloadDefinition
		switch method := strings.ToLower(everyService.Method); method {
		case configs.GET:
			router.GET(everyService.Path, controllers.DynamicController(&everyService, &userServices.Agent))
		case configs.POST:
			router.POST(everyService.Path, controllers.DynamicController(&everyService, &userServices.Agent))
		case configs.PATCH:
			router.PATCH(everyService.Path, controllers.DynamicController(&everyService, &userServices.Agent))
		case configs.PUT:
			router.PUT(everyService.Path, controllers.DynamicController(&everyService, &userServices.Agent))
		case configs.DELETE:
			router.DELETE(everyService.Path, controllers.DynamicController(&everyService, &userServices.Agent))
		}
	}
	return router
}
