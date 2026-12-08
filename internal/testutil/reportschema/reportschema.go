// Package reportschema checks report JSON against the embedded report schema
// and the Go report types. It is a test helper: only tests import it, so the
// JSON Schema validator never becomes a dependency of the cacheblame binary
// (ADR-0013).
package reportschema

import (
	"bytes"
	"encoding/json"
	"sync"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/omerozkilic/cacheblame/pkg/report"
)

var (
	compileOnce sync.Once
	compiled    *jsonschema.Schema
	compileErr  error
)

func schema() (*jsonschema.Schema, error) {
	compileOnce.Do(func() {
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(report.Schema()))
		if err != nil {
			compileErr = err
			return
		}
		c := jsonschema.NewCompiler()
		if err := c.AddResource(report.SchemaID, doc); err != nil {
			compileErr = err
			return
		}
		compiled, compileErr = c.Compile(report.SchemaID)
	})
	return compiled, compileErr
}

// Check validates data against the report schema and returns the
// validator's error, or nil when data is a valid report.
func Check(data []byte) error {
	s, err := schema()
	if err != nil {
		return err
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		return err
	}
	return s.Validate(inst)
}

// Validate fails the test when data does not validate against the report
// schema.
func Validate(t testing.TB, data []byte) {
	t.Helper()
	if err := Check(data); err != nil {
		t.Fatalf("report does not match %s:\n%v", report.SchemaID, err)
	}
}

// DecodeStrict decodes data into a report.Report and fails the test when data
// contains fields the Go types do not know.
func DecodeStrict(t testing.TB, data []byte) *report.Report {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var r report.Report
	if err := dec.Decode(&r); err != nil {
		t.Fatalf("decode report strictly: %v", err)
	}
	if dec.More() {
		t.Fatalf("decode report strictly: trailing data after the report")
	}
	return &r
}
