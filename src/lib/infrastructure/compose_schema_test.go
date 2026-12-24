package infrastructure

import (
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v5"
)

func TestComposeSchema(t *testing.T) {
	schema, err := jsonschema.Compile("schema/environment.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	project := map[string]any{"project": "demo", "files": []any{"/base.yaml", "/override.yaml"}}
	definition := map[string]any{"schema": "dockpipe.environment/v1", "name": "demo", "kind": "compose", "compose": project}
	if err := schema.Validate(definition); err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{"/a/../b", "/a//b", "/a,/b", "a", "/."} {
		project["files"] = []any{path}
		if schema.Validate(definition) == nil {
			t.Fatalf("accepted invalid path %q", path)
		}
	}
}
