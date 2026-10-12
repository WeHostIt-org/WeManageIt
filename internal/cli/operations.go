package cli

import (
	_ "embed"
	"encoding/json"
)

// operations.json is generated from the API catalog by go run ./cmd/clients
// (TestClientsFresh keeps it current). Embedding it instead of importing the
// catalog keeps the server's modules out of the wmi binary.
//
//go:embed operations.json
var operationsJSON []byte

type operation struct {
	Name, Method, Path, Title, Note, Access, Input, Output string
	Params                                                 []string
	Status                                                 int
}

var operations = func() []operation {
	var out []operation
	if err := json.Unmarshal(operationsJSON, &out); err != nil {
		panic("operations.json: " + err.Error())
	}
	return out
}()
