package model

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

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
	compiler := jsonschema.NewCompiler()
	url := fmt.Sprintf("https://phishguard.local/schemas/v4/%s.schema.json", kind)
	if err := compiler.AddResource(url, schemaDoc); err != nil {
		return err
	}
	schema, err := compiler.Compile(url)
	if err != nil {
		return fmt.Errorf("compile schema: %w", err)
	}
	if err := schema.Validate(doc); err != nil {
		return fmt.Errorf("schema validation failed: %w", err)
	}
	return nil
}
