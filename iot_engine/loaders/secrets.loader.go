package loaders

import (
	"encoding/base64"
	"fmt"
	"github.com/Jeffail/gabs/v2"
	"github.com/gobuffalo/packr"
	"sigs.k8s.io/yaml"
)

func DecodeMap(obj map[string]interface{}) map[string]interface{}{
	for k, v := range obj {
		//// if the value is a map, search recursively
		if nestedObj, ok := v.(map[string]interface{}); ok {
			obj[k] = DecodeMap(nestedObj)
		}
		if stringVal, ok := v.(string); ok {
			decoded, _ := base64.StdEncoding.DecodeString(stringVal)
			obj[k] = string(decoded)
		}
		////// if the value is an array, search recursively
		////// from each element
		//if va, ok := v.([]interface{}); ok {
		//	for _, a := range va {
		//  TODO
		//	}
		////}
	}
	return obj
}

// LoadConfigMaps - Loads the configMaps
func LoadSecrets(path string) interface{} {
	fmt.Println(path, "==========")
	configMapsDefinitions := packr.NewBox(path)
	payload := make(map[string]map[string]interface{})
	for _, item := range configMapsDefinitions.List() {
		configMapDefinition, _ := configMapsDefinitions.FindString(item)
		// TODO: Compile the template for taking dynamic values, env, etc...
		// Parse the template into json container
		configMapDefinitionAsJsonString, jsonErr := yaml.YAMLToJSON([]byte(configMapDefinition))
		if jsonErr != nil {
			fmt.Println(jsonErr)
		}
		// fmt.Printf("%s", workloadDefinitionAsJsonString)
		configMapJson, configMapJsonErr := gabs.ParseJSON(configMapDefinitionAsJsonString)
		if configMapJsonErr != nil {
			panic(configMapJsonErr)
		}
		input := configMapJson.Data().(map[string]interface{})
		metadata := input["metadata"].(map[string]interface{})
		name := metadata["name"].(string)
		encodedData := input["data"].(map[string]interface{})
		DecodeMap(encodedData)
		payload[name] = encodedData
	}

	// Temporary: TODO: Cleanup once documented
	//sampleTemplateDefinition := "Hi {{ .ConfigMap.databaseprod.nested.sample }}. Welcome {{ .ConfigMap.lasair.host }}"
	//sampleTemplate, err := template.New("sampleTemplate").Option("missingkey=error").Parse(sampleTemplateDefinition)
	//if err != nil {
	//	panic(err)
	//}
	//var templateBuffer bytes.Buffer
	//executionErr := sampleTemplate.Execute(&templateBuffer, &binder)
	//if executionErr != nil {
	//	fmt.Println(executionErr)
	//}
	//fmt.Println(templateBuffer.String())
	fmt.Println("---------------------------")
	fmt.Println(payload)
	return payload
}
