package api

import (
	"fmt"

	"iot_engine/api/router"
	"iot_engine/configs"
	"iot_engine/engine"
	"iot_engine/helpers"
)

var log = helpers.Logger("API")

// Start serves the agent's routes until the process is stopped.
func Start(agent *engine.Engine) error {
	settings := configs.Configuration()
	address := fmt.Sprintf("%s:%s", settings.AppHostIP, settings.AppHostPort)
	for _, service := range agent.Services {
		log.Infow("route", "method", service.Method, "path", service.Path, "workload", service.Workload.Metadata.Name)
	}
	log.Infow("Starting API Server...", "address", address,
		"devices", len(agent.Devices), "workloads", len(agent.Workloads), "routes", len(agent.Services))
	return router.ExtendedRouter(agent).Run(address)
}
