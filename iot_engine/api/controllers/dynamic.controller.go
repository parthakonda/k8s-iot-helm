package controllers

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"io/ioutil"
	"net/url"
	"os"
	"strings"
	"text/template"
	"time"

	"github.com/Jeffail/gabs/v2"
	"github.com/gin-gonic/gin"
	"sigs.k8s.io/yaml"

	"iot_engine/configs"
	"iot_engine/contrib"
	"iot_engine/helpers"
	"iot_engine/pistons"
	"iot_engine/resolvers"
)

type AgentResponse struct {
	Input   interface{} `json:"input"`
	Output  interface{} `json:"output"`
	Results interface{} `json:"results"`
	Error   interface{} `json:"error"`
}

type UserInput struct {
	Params interface{}
	Data   map[string]interface{}
	ConfigMap map[string]map[string]interface {}
	Secret map[string]map[string]interface {}
	Values map[string]interface{}
}

func getTelnetAgent() (agent *pistons.TelnetAgent) {
	telnetAgent := pistons.TelnetAgent{
		Host: configs.Config.TelnetIP,
		Port: configs.Config.TelnetPort,
	}
	telnetAgent.Connect()
	telnetAgent.Write("@")
	telnetAgent.Flush()
	return &telnetAgent
}

func getModbusAgent() (agent *pistons.ModbusAgent) {
	modbusAgent := pistons.ModbusAgent{
		DeviceIP: configs.Config.ModbusIP,
		Port:     configs.Config.ModbusPort,
	}
	modbusAgent.Connect()
	return &modbusAgent
}

func getDatabase() (db *sql.DB) {
	psqlInfo := fmt.Sprintf("host=%s port=%s user=%s password=%s dbname=%s", configs.Config.DBHost, configs.Config.DBPort, configs.Config.DBUser, configs.Config.DBPassword, configs.Config.DBName)
	// TODO: Support multiple databases (opendb)
	database, err := sql.Open("postgres", psqlInfo)
	if err == nil {
		return nil
	}
	return database
}

// DynamicController - Which multplexes the routes to desired functionality
func DynamicController(ResolvedServiceA *resolvers.MultiplexerPayload, AgentA *resolvers.MultiplexerAgent) func(c *gin.Context) {
	// To preseve the closure contexts
	ResolvedService := ResolvedServiceA
	WorkLoadDefinition := ResolvedService.WorkLoadDefinition
	Agent := AgentA
	bindingsDefinitions, _ := Agent.SystemCache.Get("templates")
	ConfigMap, _ := Agent.SystemCache.Get("configmaps")
	Secret, _ := Agent.SystemCache.Get("secrets")
	Value, _ := Agent.SystemCache.Get("values")

	return func(c *gin.Context) {
		// Read the request params from url
		userInput := UserInput{}
		userInput.ConfigMap = ConfigMap.(map[string]map[string]interface {})
		userInput.Secret = Secret.(map[string]map[string]interface {})
		userInput.Values = Value.(map[string]interface{})

		userInput.Params = c.Request.URL.Query()
		formattedParams := make(map[string]interface{})
		for k, v := range userInput.Params.(url.Values) {
			formattedParams[k] = v[0]
		}
		userInput.Params = formattedParams
		c.Bind(&userInput.Data)
		WorkLoadDefinitionBlock := bindingsDefinitions.(string) + WorkLoadDefinition
		startTime := time.Now()
		//if configs.EnableDatabase {
		//	Agent.Database = getDatabase()
		//}
		//if configs.EnableTelnet {
		//	Agent.TelnetAgent = getTelnetAgent()
		//}
		//if configs.EnableModbus {
		//	Agent.ModbusAgent = getModbusAgent()
		//}
		elapsedTime := time.Since(startTime)
		fmt.Printf("elapsedTimeConn %s", elapsedTime)
		// Parse the user workload definition template with params
		workloadDefinitionTemplate := template.New("workloadDefinition").Option("missingkey=error").Funcs(contrib.FuncMap)
		var cfuncMap template.FuncMap = map[string]interface{}{}
		// FYI: copied from: https://github.com/helm/helm/blob/8648ccf5d35d682dcd5f7a9c2082f0aaf071e817/pkg/engine/engine.go#L147-L154
		cfuncMap["include"] = func(name string, data interface{}) (string, error) {
			buf := bytes.NewBuffer(nil)
			if err := workloadDefinitionTemplate.ExecuteTemplate(buf, name, data); err != nil {
				return "", err
			}
			return buf.String(), nil
		}

		cfuncMap["render"] = func(name string, data interface{}) interface{} {
			buf := bytes.NewBuffer(nil)
			if err := workloadDefinitionTemplate.ExecuteTemplate(buf, name, data); err != nil {
				return ""
			}
			compiledTemplate := buf.String()
			workloadDefinitionAsJsonString, _ := yaml.YAMLToJSON([]byte(compiledTemplate))
			step, _ := gabs.ParseJSON([]byte(workloadDefinitionAsJsonString))
			childKind := strings.ToLower(step.Path("Kind").Data().(string))
			var response interface{}
			switch childKind {
			case configs.READ_COIL_KIND:
				start := int(step.Path("spec.start").Data().(float64))
				quantity := int(step.Path("spec.quantity").Data().(float64))
				temp := Agent.ModbusAgent.ReadCoils(uint16(start), uint16(quantity))
				response = temp
			case configs.READ_INPUT_REGISTER_KIND:
				start := int(step.Path("spec.start").Data().(float64))
				quantity := int(step.Path("spec.quantity").Data().(float64))
				rtype := step.Path("spec.type").Data().(string)
				temp := Agent.ModbusAgent.ReadInputRegisters(uint16(start), uint16(quantity), rtype)
				response = temp
			case configs.READ_HOLDING_REGISTER_KIND:
				start := int(step.Path("spec.start").Data().(float64))
				quantity := int(step.Path("spec.quantity").Data().(float64))
				returnType := step.Path("spec.type").Data().(string)
				temp := Agent.ModbusAgent.ReadHoldingRegisters(uint16(start), uint16(quantity), returnType)
				response = temp
			case configs.WRITE_COIL_KIND:
				start := int(step.Path("spec.start").Data().(float64))
				data := int(step.Path("spec.data").Data().(float64))
				temp := Agent.ModbusAgent.WriteCoil(uint16(start), uint16(data))
				response = temp
			case configs.WRITE_HOLDING_REGISTER_KIND:
				start := int(step.Path("spec.start").Data().(float64))
				data := int(step.Path("spec.data").Data().(float64))
				temp := Agent.ModbusAgent.WriteRegister(uint16(start), uint16(data))
				response = temp
			}
			return response
		}

		var err error
		workloadDefinitionTemplate, err = workloadDefinitionTemplate.Funcs(cfuncMap).Parse(WorkLoadDefinitionBlock)
		if err != nil {
			fmt.Println(err)
		}
		var templateBuffer bytes.Buffer
		executionErr := workloadDefinitionTemplate.Execute(&templateBuffer, &userInput)
		if executionErr != nil {
			fmt.Println(executionErr)
		}
		compiledTemplate := templateBuffer.String()
		// fmt.Printf("%s\n", compiledTemplate)
		workloadDefinitionAsJsonString, jsonerr := yaml.YAMLToJSON([]byte(compiledTemplate))
		if jsonerr != nil {
			fmt.Println(jsonerr)
		}
		// fmt.Printf("%s", workloadDefinitionAsJsonString)
		jsonParsed, err := gabs.ParseJSON([]byte(workloadDefinitionAsJsonString))
		// TODO: Validate against schema
		if err != nil {
			fmt.Println(err)
		}
		// fmt.Printf("%s", jsonParsed)
		protocol := strings.ToLower(jsonParsed.Path("protocol").Data().(string))
		kind := strings.ToLower(jsonParsed.Path("Kind").Data().(string))
		response := AgentResponse{}
		// FYI: UnComment this to see how the input interpreted
		// response.Input = jsonParsed
		switch protocol {
		// TODO: fmt need to be changed to zap log
		case configs.DATABASE_PROTOCOL:
			switch kind {
			case configs.CREATE_API_KIND:
				// TODO: Once required params comes then move this
				// to seperate files for better readablity (engine code)
				userPayload, _ := ioutil.ReadAll(c.Request.Body)
				gabs.ParseJSON(userPayload)
				instance := make(map[string]interface{})
				err := json.Unmarshal(userPayload, &instance)
				if err != nil {
					fmt.Printf("%v", err)
				}
				isError, validationError := helpers.Validate(ResolvedService.Schema, string(userPayload))
				if isError {
					errors := make(map[string]interface{})
					for _, desc := range validationError.Errors {
						errors[desc.Field()] = fmt.Sprintf("%s", desc.Description())
					}
					response.Error = errors
				} else {
					columns := make([]string, 0)
					values := make([]interface{}, 0)
					for key, value := range instance {
						columns = append(columns, key)
						values = append(values, value)
					}
					tableToQuery := jsonParsed.Path("spec.table").Data().(string)
					service := pistons.Database{
						TableName:   tableToQuery,
						SystemCache: Agent.SystemCache,
					}
					response.Results = service.Insert(&columns, &values)
				}
			case configs.READ_API_KIND:
				var paramsFromApi = c.Request.URL.Query()
				c.BindQuery(&paramsFromApi)
				// TODO: Apply with go template, pass the paramsfromapi
				tableToQuery := jsonParsed.Path("spec.table").Data().(string)
				service := pistons.Database{
					TableName:   tableToQuery,
					SystemCache: Agent.SystemCache,
				}
				// TODO: get page, limit and orderby from params
				dbresponse := service.Select(1, 10, "id")
				response.Results, _ = gabs.ParseJSON(dbresponse)
				// TODO: jsonb columns need to be dehashed
			case configs.UPDATE_API_KIND:
				fmt.Printf("Executing update api operation")
			case configs.DELETE_API_KIND:
				fmt.Printf("Executing delete api operation")
			case configs.CRUD_API_KIND:
				if strings.ToLower(ResolvedService.Method) == configs.GET {
					// TODO: Need to remove the duplicate code
					// Just temporary
					userPayload, _ := ioutil.ReadAll(c.Request.Body)
					gabs.ParseJSON(userPayload)
					instance := make(map[string]interface{})
					err := json.Unmarshal(userPayload, &instance)
					if err != nil {
						fmt.Printf("%v", err)
					}
					isError, validationError := helpers.Validate(ResolvedService.Schema, string(userPayload))
					if isError {
						errors := make(map[string]interface{})
						for _, desc := range validationError.Errors {
							errors[desc.Field()] = fmt.Sprintf("%s", desc.Description())
						}
						response.Error = errors
					} else {
						columns := make([]string, 0)
						values := make([]interface{}, 0)
						for key, value := range instance {
							columns = append(columns, key)
							values = append(values, value)
						}
						tableToQuery := jsonParsed.Path("spec.table").Data().(string)
						service := pistons.Database{
							TableName:   tableToQuery,
							SystemCache: Agent.SystemCache,
						}
						response.Results = service.Insert(&columns, &values)
					}
				}
				if strings.ToLower(ResolvedService.Method) == configs.POST {
					var paramsFromApi = c.Request.URL.Query()
					c.BindQuery(&paramsFromApi)
					// TODO: Apply with go template, pass the paramsfromapi
					tableToQuery := jsonParsed.Path("spec.table").Data().(string)
					service := pistons.Database{
						TableName:   tableToQuery,
						SystemCache: Agent.SystemCache,
					}
					// TODO: get page, limit and orderby from params
					dbresponse := service.Select(1, 10, "id")
					response.Results, _ = gabs.ParseJSON(dbresponse)
				}
			default:
				fmt.Printf("Invalid kind %s provided for the protocol %s", kind, protocol)
			}
		case configs.MODBUS_PROTOCOL:
			// Connecting to device everytime
			switch kind {
			// TODO: Move this logic to its own methods(compact)
			case configs.READ_COIL_KIND:
				start := int(jsonParsed.Path("spec.start").Data().(float64))
				quantity := int(jsonParsed.Path("spec.quantity").Data().(float64))
				temp := Agent.ModbusAgent.ReadCoils(uint16(start), uint16(quantity))
				response.Output = temp
			case configs.READ_INPUT_REGISTER_KIND:
				start := int(jsonParsed.Path("spec.start").Data().(float64))
				quantity := int(jsonParsed.Path("spec.quantity").Data().(float64))
				returnType := jsonParsed.Path("spec.type").Data().(string)
				startTime := time.Now()
				temp := Agent.ModbusAgent.ReadInputRegisters(uint16(start), uint16(quantity), returnType)
				elapsedTime := time.Since(startTime)
				fmt.Printf("-----Elapsed Time: %s\n\n", elapsedTime)
				response.Output = temp
			case configs.READ_HOLDING_REGISTER_KIND:
				start := int(jsonParsed.Path("spec.start").Data().(float64))
				quantity := int(jsonParsed.Path("spec.quantity").Data().(float64))
				returnType := jsonParsed.Path("spec.type").Data().(string)
				startTime := time.Now()
				temp := Agent.ModbusAgent.ReadHoldingRegisters(uint16(start), uint16(quantity), returnType)
				elapsedTime := time.Since(startTime)
				fmt.Printf("-----Elapsed Time: %s\n\n", elapsedTime)
				response.Output = temp
			case configs.WRITE_COIL_KIND:
				start := int(jsonParsed.Path("spec.start").Data().(float64))
				data := int(jsonParsed.Path("spec.data").Data().(float64))
				temp := Agent.ModbusAgent.WriteCoil(uint16(start), uint16(data))
				response.Output = temp
			case configs.WRITE_HOLDING_REGISTER_KIND:
				start := int(jsonParsed.Path("spec.start").Data().(float64))
				data := int(jsonParsed.Path("spec.data").Data().(float64))
				temp := Agent.ModbusAgent.WriteRegister(uint16(start), uint16(data))
				response.Output = temp
			case configs.MODBUS_ACTION:
				// TODO: This need to be recursive func for better code (DRY)
				allSteps := jsonParsed.Path("spec.steps")
				for _, step := range allSteps.Children() {
					childKind := step.Path("spec.Kind").Data().(string)
					childKind = strings.ToLower(childKind)
					switch childKind {
					case configs.READ_COIL_KIND:
						start := int(step.Path("spec.spec.start").Data().(float64))
						quantity := int(step.Path("spec.spec.quantity").Data().(float64))
						temp := Agent.ModbusAgent.ReadCoils(uint16(start), uint16(quantity))
						response.Output = temp
					case configs.READ_INPUT_REGISTER_KIND:
						start := int(step.Path("spec.spec.start").Data().(float64))
						quantity := int(step.Path("spec.spec.quantity").Data().(float64))
						rtype := step.Path("spec.spec.quantity").Data().(string)
						temp := Agent.ModbusAgent.ReadInputRegisters(uint16(start), uint16(quantity), rtype)
						response.Output = temp
					case configs.READ_HOLDING_REGISTER_KIND:
						start := int(step.Path("spec.spec.start").Data().(float64))
						quantity := int(step.Path("spec.spec.quantity").Data().(float64))
						returnType := step.Path("spec.type").Data().(string)
						temp := Agent.ModbusAgent.ReadHoldingRegisters(uint16(start), uint16(quantity), returnType)
						response.Output = temp
					case configs.WRITE_COIL_KIND:
						start := int(step.Path("spec.spec.start").Data().(float64))
						data := int(step.Path("spec.spec.data").Data().(float64))
						temp := Agent.ModbusAgent.WriteCoil(uint16(start), uint16(data))
						response.Output = temp
					case configs.WRITE_HOLDING_REGISTER_KIND:
						start := int(step.Path("spec.spec.start").Data().(float64))
						data := int(step.Path("spec.spec.data").Data().(float64))
						temp := Agent.ModbusAgent.WriteRegister(uint16(start), uint16(data))
						response.Output = temp
					}
				}
				responseNeedToBeSent := jsonParsed.Path("spec.Return").Data()
				response.Output = responseNeedToBeSent
			default:
				response.Output = fmt.Sprintf("Invalid kind %s provided for the protocol %s", kind, protocol)
			}
		case configs.TELNET_PROTOCOL:
			switch kind {
			case configs.READ_KIND:
				var paramsFromApi = c.Request.URL.Query()
				c.BindQuery(&paramsFromApi)
				tmpl, _ := template.New("payload").Parse(WorkLoadDefinition)
				tmpl.Execute(os.Stdout, paramsFromApi)
				command := jsonParsed.Path("spec.command.value").Data().(string)
				Agent.TelnetAgent.Write(command)
				temp, _ := Agent.TelnetAgent.Read()
				response.Output = temp
			case configs.WRITE_KIND:
				command := jsonParsed.Path("spec.command.value").Data().(string)
				Agent.TelnetAgent.Write(command)
			default:
				fmt.Printf("Invalid kind %s provided for the protocol %s", kind, protocol)
			}
		default:
			fmt.Printf("Protocol %s is not supported yet", protocol)
		}

		// Closing the connections
		//if configs.EnableModbus {
		//	Agent.ModbusAgent.Close()
		//}
		c.JSON(200, response)
	}
}
