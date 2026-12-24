package model

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

var compiledSchemaCache sync.Map // schema JSON bytes -> *jsonschema.Schema

// ValidateAgainstSchema validates raw JSON against the same Draft 2020-12
// schema served by /api/builder/schemas/{kind}.
func ValidateAgainstSchema(kind string, c *Catalog, raw []byte) error {
	schemaBytes, err := SchemaForKind(kind, c)
	if err != nil {
		return err
	}
	var schemaDoc any
	if err := json.Unmarshal(schemaBytes, &schemaDoc); err != nil {
		return fmt.Errorf("decode generated schema: %w", err)
	}
	var doc any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		return fmt.Errorf("decode config JSON: %w", err)
	}
	cacheKey := kind + "|" + string(schemaBytes)
	compiled, ok := compiledSchemaCache.Load(cacheKey)
	var schema *jsonschema.Schema
	if ok {
		schema = compiled.(*jsonschema.Schema)
	} else {
		compiler := jsonschema.NewCompiler()
		url := fmt.Sprintf("https://phishguard.local/schemas/v4/%s.schema.json", kind)
		if err := compiler.AddResource(url, schemaDoc); err != nil {
			return err
		}
		var cerr error
		schema, cerr = compiler.Compile(url)
		if cerr != nil {
			return fmt.Errorf("compile schema: %w", cerr)
		}
		compiledSchemaCache.Store(cacheKey, schema)
	}
	if err := schema.Validate(doc); err != nil {
		return fmt.Errorf("schema validation failed: %w", err)
	}
	return nil
}
