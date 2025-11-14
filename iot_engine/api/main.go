package api

import (
	"fmt"
	"github.com/robfig/cron/v3"
	"iot_engine/api/router"
	"iot_engine/configs"
	"iot_engine/helpers"
)

var log = helpers.Logger("API")

func firsthandler(name interface{}) {
	fmt.Println("From first handler", name.(string))
}

func secondhandler(description interface{}) {
	fmt.Println("From second handler", description)
}


func processJobs() {
	fmt.Println("In Processing jobs")
	mymap := make(map[string]map[string]interface{})
	mymap["f1"] = map[string]interface{}{
		"cron": "* * * * *",
		"args": "First handler",
	}
	mymap["f2"] = map[string]interface{}{
		"cron": "* * * * *",
		"args": "Second handler",
	}
	c := cron.New()
	for k, cronConfig := range mymap {
		fmt.Println(k)
		cronValue := cronConfig["cron"].(string)
		args := cronConfig["args"].(interface{})
		if k == "f1" {
			fmt.Println("In f1")
			c.AddFunc(cronValue, func(){ firsthandler(args) })
		}
		if k == "f2" {
			fmt.Println("In f2")
			c.AddFunc(cronValue, func(){ secondhandler(args) })
		}
	}
	c.Start()
}

func Start() {
	log.Info("Starting API Server...")
	go processJobs()
	router.ExtendedRouter().Run(fmt.Sprintf("%s:%s", configs.Config.AppHostIP, configs.Config.AppHostPort))
}