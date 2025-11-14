package loaders

import (
	"fmt"

	"github.com/Jeffail/gabs/v2"
	"github.com/gobuffalo/packr"
	"sigs.k8s.io/yaml"
)

// LoadConfigMaps - Loads the configMaps
func LoadConfigMaps(path string) interface{} {
	configMapsDefinitions := packr.NewBox(path)
	payload := make(map[string]map[string]interface{})
	for _, item := range configMapsDefinitions.List() {
		configMapDefinition, _ := configMapsDefinitions.FindString(item)
		// Compile the template for taking values from env or values.yaml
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
		userData := input["data"].(map[string]interface{})
		payload[name] = userData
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
	return payload
}
