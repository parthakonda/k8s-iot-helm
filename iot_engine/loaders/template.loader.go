package loaders

import (
	// "fmt"
	"github.com/gobuffalo/packr"
)


// Loads the protocols template blocks
// So that it can be used
func LoadTemplates(path string) string {
	systemSchema := packr.NewBox(path)
	totalString := ""
	for _, item := range systemSchema.List() {
		data, _ := systemSchema.FindString(item)
		totalString = totalString + data
	}
	return totalString
}
