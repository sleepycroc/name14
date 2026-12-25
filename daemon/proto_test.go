package daemon_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

const (
	schemaDir    = "../proto/v1"
	fixtureDir   = "../proto/fixtures"
	schemaSuffix = ".schema.json"
	// commonSchema only holds definitions, so no fixture is an instance of it.
	commonSchema = "common"
)

func TestFixturesMatchTheirSchemas(t *testing.T) {
	compiler := jsonschema.NewCompiler()
	compiler.AssertFormat()
	compiler.AssertContent()

	unused := map[string]*jsonschema.Schema{}
	schemas := map[string]*jsonschema.Schema{}
	for _, path := range glob(t, filepath.Join(schemaDir, "*"+schemaSuffix)) {
		schema, err := compiler.Compile(path)
		if err != nil {
			t.Fatalf("compile %s: %v", path, err)
		}
		name := strings.TrimSuffix(filepath.Base(path), schemaSuffix)
		if name != commonSchema {
			schemas[name] = schema
			unused[name] = schema
		}
	}

	for _, path := range glob(t, filepath.Join(fixtureDir, "*.json")) {
		name, _, _ := strings.Cut(filepath.Base(path), ".")
		delete(unused, name)
		t.Run(filepath.Base(path), func(t *testing.T) {
			schema, ok := schemas[name]
			if !ok {
				t.Fatalf("no schema %s%s", name, schemaSuffix)
			}
			if err := schema.Validate(readInstance(t, path)); err != nil {
				t.Error(err)
			}
		})
	}
	for name := range unused {
		t.Errorf("schema %s has no fixture", name)
	}
}

func glob(t *testing.T, pattern string) []string {
	t.Helper()
	paths, err := filepath.Glob(pattern)
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatalf("no files match %s", pattern)
	}
	return paths
}

func readInstance(t *testing.T, path string) any {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	instance, err := jsonschema.UnmarshalJSON(file)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return instance
}
