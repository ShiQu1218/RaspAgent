package api

import (
	"context"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
)

func TestContractIsValid(t *testing.T) {
	ctx := context.Background()
	loader := openapi3.NewLoader()
	loader.Context = ctx
	doc, err := loader.LoadFromFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.Validate(ctx); err != nil {
		t.Fatal(err)
	}
	for path, item := range doc.Paths.Map() {
		for method, operation := range item.Operations() {
			class, ok := operation.Extensions["x-op-class"].(string)
			switch class {
			case "read", "control", "high-risk", "engine-config", "permission-admin":
			default:
				t.Errorf("%s %s: invalid x-op-class: %v (string: %t)", method, path, operation.Extensions["x-op-class"], ok)
			}
		}
	}
}
