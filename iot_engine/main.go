package main

import (
	api "iot_engine/api"
)

func main(){
	// Arguments Parsing
	//var systemSchemaPath string
	//var userServicesPath string
	//var userWorkloadsPath string
	//var configMapsPath string
	//var secretsPath string
	//var valuesPath string
	//
	//flag.StringVar(&systemSchemaPath, "schemas", "", "Schema folder path for local or remote.")
	//flag.StringVar(&userServicesPath, "services", "", "Services folder path for local or remote.")
	//flag.StringVar(&userWorkloadsPath, "workloads", "", "Workloads folder path for local or remote.")
	//flag.StringVar(&configMapsPath, "configmaps", "", "Workloads folder path for local or remote.")
	//flag.StringVar(&secretsPath, "secrets", "", "Workloads folder path for local or remote.")
	//flag.StringVar(&valuesPath, "values", "", "Workloads folder path for local or remote.")
	//flag.Parse()
	
	// Starting point of the Application
	// It will run the api server
	api.Start()
}
