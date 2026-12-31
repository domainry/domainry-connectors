// Command development_matrix emits a release inventory. Parameter names are
// the wire contract, not a promise that every filter is simulated.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"

	"github.com/domainry/domainry-connectors/catalog"
	dev "github.com/domainry/domainry-connectors/development"
)

type parameter struct {
	Key      string `json:"key"`
	Type     string `json:"type"`
	Required *bool  `json:"required"`
}
type operation struct {
	catalog.OperationEntry
	dev.Capability
	Source string      `json:"input_source"`
	Inputs []parameter `json:"contract_inputs"`
}
type provider struct {
	Pair       string                `json:"pair"`
	Operations []operation           `json:"operations"`
	Events     []dev.EventCapability `json:"events"`
}

func inventory() ([]provider, error) {
	doc, e := catalog.Load()
	if e != nil {
		return nil, e
	}
	schemas, e := catalog.DefinitionDocuments()
	if e != nil {
		return nil, e
	}
	definitions := map[string]catalog.ConnectorOperationSchema{}
	for _, schema := range schemas {
		for _, op := range schema.Operations {
			definitions[schema.Key+"/"+op.Key] = op
		}
	}
	var result []provider
	for _, entry := range doc.Providers {
		pair := entry.ConnectorKey + "/" + entry.ProviderKey
		p := provider{Pair: pair, Events: dev.Events(pair)}
		for _, op := range entry.Operations {
			schema, ok := definitions[entry.ConnectorKey+"/"+op.Key]
			dto := sharedInput(pair, op.Key)
			if !ok && dto == nil && op.Key != "test_connection" {
				return nil, fmt.Errorf("missing contract %s/%s", pair, op.Key)
			}
			row := operation{OperationEntry: op, Capability: dev.Describe(pair, op.Key), Source: "catalog", Inputs: []parameter{}}
			for _, field := range schema.Input {
				row.Inputs = append(row.Inputs, parameter{field.Key, field.Type, &field.Required})
			}
			if len(schema.Input) == 0 && dto != nil {
				row.Source = "request_dto"
				row.Inputs = dtoParameters(reflect.TypeOf(dto))
			}
			p.Operations = append(p.Operations, row)
		}
		result = append(result, p)
	}
	return result, nil
}
func main() {
	data, e := inventory()
	if e != nil {
		panic(e)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if e = enc.Encode(data); e != nil {
		panic(e)
	}
}
