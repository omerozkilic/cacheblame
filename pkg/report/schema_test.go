package report_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/omerozkilic/cacheblame/internal/testutil/reportschema"
	"github.com/omerozkilic/cacheblame/pkg/report"
)

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestSchemaID(t *testing.T) {
	var doc struct {
		Schema string `json:"$schema"`
		ID     string `json:"$id"`
	}
	if err := json.Unmarshal(report.Schema(), &doc); err != nil {
		t.Fatalf("schema is not valid JSON: %v", err)
	}
	if doc.ID != report.SchemaID {
		t.Errorf("$id = %q, want %q", doc.ID, report.SchemaID)
	}
	if want := "https://json-schema.org/draft/2020-12/schema"; doc.Schema != want {
		t.Errorf("$schema = %q, want %q", doc.Schema, want)
	}
}

func TestExamplesValidate(t *testing.T) {
	for _, name := range []string{"clean.json", "all-codes.json"} {
		t.Run(name, func(t *testing.T) {
			data := readFixture(t, name)
			reportschema.Validate(t, data)
			r := reportschema.DecodeStrict(t, data)
			if r.Kind != report.Kind || r.SchemaVersion != report.SchemaVersion {
				t.Errorf("kind, schemaVersion = %q, %d", r.Kind, r.SchemaVersion)
			}
		})
	}
}

// mutate decodes the all-codes fixture into a generic value, applies f and
// re-encodes it.
func mutate(t *testing.T, f func(doc map[string]any)) []byte {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(readFixture(t, "all-codes.json"), &doc); err != nil {
		t.Fatal(err)
	}
	f(doc)
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func firstFinding(doc map[string]any) map[string]any {
	return doc["findings"].([]any)[0].(map[string]any)
}

func findingWithCode(doc map[string]any, code string) map[string]any {
	for _, f := range doc["findings"].([]any) {
		if m := f.(map[string]any); m["code"] == code {
			return m
		}
	}
	panic("no finding " + code)
}

func TestSchemaRejects(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(doc map[string]any)
	}{
		{"kind", func(doc map[string]any) { doc["kind"] = "x" }},
		{"schemaVersion", func(doc map[string]any) { doc["schemaVersion"] = 2 }},
		{"code", func(doc map[string]any) { firstFinding(doc)["code"] = "CBX" }},
		{"severity", func(doc map[string]any) { firstFinding(doc)["severity"] = "critical" }},
		{"confidence", func(doc map[string]any) { firstFinding(doc)["confidence"] = "maybe" }},
		{"missing findings", func(doc map[string]any) { delete(doc, "findings") }},
		{"edit without replacement", func(doc map[string]any) {
			fix := firstFinding(doc)["fix"].(map[string]any)
			delete(fix["edits"].([]any)[0].(map[string]any), "replacement")
		}},
		{"CB010 evidence without class", func(doc map[string]any) {
			delete(findingWithCode(doc, "CB010")["evidence"].(map[string]any), "class")
		}},
		{"CB500 evidence without install command", func(doc map[string]any) {
			ev := findingWithCode(doc, "CB500")["evidence"].(map[string]any)
			delete(ev["install"].(map[string]any), "command")
		}},
		{"CB501 evidence candidates not an array", func(doc map[string]any) {
			findingWithCode(doc, "CB501")["evidence"].(map[string]any)["candidates"] = ".git"
		}},
		{"CB502 evidence without tagKind", func(doc map[string]any) {
			delete(findingWithCode(doc, "CB502")["evidence"].(map[string]any), "tagKind")
		}},
		{"CB503 evidence affectedRuns not an integer", func(doc map[string]any) {
			findingWithCode(doc, "CB503")["evidence"].(map[string]any)["affectedRuns"] = "1"
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := reportschema.Check(mutate(t, tt.mutate)); err == nil {
				t.Error("schema accepted an invalid report")
			}
		})
	}
}

func TestSchemaAcceptsAdditions(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(doc map[string]any)
	}{
		{"unknown top-level field", func(doc map[string]any) { doc["futureField"] = map[string]any{"a": 1} }},
		{"unknown fix kind", func(doc map[string]any) {
			firstFinding(doc)["fix"].(map[string]any)["kind"] = "future-kind"
		}},
		{"unknown status", func(doc map[string]any) { doc["status"] = "future-status" }},
		{"unknown notice kind", func(doc map[string]any) {
			doc["notices"].([]any)[0].(map[string]any)["kind"] = "future-notice"
		}},
		{"unknown code", func(doc map[string]any) { firstFinding(doc)["code"] = "CB999" }},
		{"unknown evidence field", func(doc map[string]any) {
			findingWithCode(doc, "CB502")["evidence"].(map[string]any)["future"] = true
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := reportschema.Check(mutate(t, tt.mutate)); err != nil {
				t.Errorf("schema rejected an additive change: %v", err)
			}
		})
	}
}

func TestSchemaHasNoClosedObjects(t *testing.T) {
	if strings.Contains(string(report.Schema()), "additionalProperties") {
		t.Error("schema sets additionalProperties; v1 must stay open for additive changes (D5)")
	}
}

var buildFixtures = []string{"build-miss.json", "build-first-run.json", "build-failed.json", "build-hit.json"}

func TestBuildExamplesValidate(t *testing.T) {
	for _, name := range buildFixtures {
		t.Run(name, func(t *testing.T) {
			data := readFixture(t, name)
			reportschema.Validate(t, data)
			r := reportschema.DecodeStrict(t, data)
			if r.Mode != report.ModeSimple || r.Command != "build" {
				t.Errorf("mode, command = %q, %q", r.Mode, r.Command)
			}
			again, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			reportschema.DecodeStrict(t, again)
			var want, got any
			if err := json.Unmarshal(data, &want); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(again, &got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("decode, encode, decode changed the report:\n%s", again)
			}
		})
	}
}

// TestExistingReportsStillValidate checks that every v0.1 report in the
// repository still validates and decodes strictly.
func TestExistingReportsStillValidate(t *testing.T) {
	var files []string
	for _, pattern := range []string{
		"../../testdata/scenarios/lint/*/expected.json",
		"../../testdata/corpus/*/expected.json",
		"../../internal/cli/testdata/lint_json.golden",
		"../render/testdata/json/*.golden",
	} {
		matches, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		if len(matches) == 0 {
			t.Fatalf("no files match %s", pattern)
		}
		files = append(files, matches...)
	}
	for _, file := range files {
		t.Run(filepath.ToSlash(file), func(t *testing.T) {
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			reportschema.Validate(t, data)
			reportschema.DecodeStrict(t, data)
		})
	}
}

func TestSchemaRejectsBuildShapes(t *testing.T) {
	names := []string{
		"cause-without-step",
		"cb001-without-paths",
		"cb010-build-without-class",
		"confidence-sure",
		"duration-not-iso",
		"baseline-without-kind",
		"cb900-without-reason",
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			if err := reportschema.Check(readFixture(t, filepath.Join("negative", name+".json"))); err == nil {
				t.Error("schema accepted an invalid report")
			}
		})
	}
	entries, err := os.ReadDir(filepath.Join("testdata", "negative"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(names) {
		t.Errorf("testdata/negative has %d files, the test checks %d", len(entries), len(names))
	}
}
