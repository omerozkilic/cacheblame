package report

import _ "embed"

//go:embed schema/report-v1.schema.json
var schema []byte

// Schema returns the JSON Schema (draft 2020-12) of the report, identified by
// SchemaID. The caller must not modify the returned slice.
func Schema() []byte {
	return schema
}
