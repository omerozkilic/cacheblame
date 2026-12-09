package render

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/omerozkilic/cacheblame/internal/testutil/golden"
	"github.com/omerozkilic/cacheblame/pkg/codes"
	"github.com/omerozkilic/cacheblame/pkg/report"
)

const reportTestdata = "../report/testdata"

// loadReport reads a report fixture from pkg/report/testdata.
func loadReport(t *testing.T, name string) *report.Report {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(reportTestdata, name))
	if err != nil {
		t.Fatal(err)
	}
	var r report.Report
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatal(err)
	}
	return &r
}

// sourceLines reads files from pkg/report/testdata, keyed by file name.
func sourceLines(t *testing.T, names ...string) map[string][]string {
	t.Helper()
	m := map[string][]string{}
	for _, n := range names {
		data, err := os.ReadFile(filepath.Join(reportTestdata, n))
		if err != nil {
			t.Fatal(err)
		}
		m[n] = strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	}
	return m
}

var sarifCases = []struct {
	name    string
	fixture string
	sources []string
}{
	{"clean", "clean.json", nil},
	{"all-codes", "all-codes.json", []string{"all-codes.Dockerfile", "all-codes.dockerignore"}},
}

func renderSARIF(t *testing.T, r *report.Report, opt Options) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := SARIF(&buf, r, opt); err != nil {
		t.Fatalf("SARIF: %v", err)
	}
	return buf.Bytes()
}

func TestSARIFGolden(t *testing.T) {
	for _, tc := range sarifCases {
		t.Run(tc.name, func(t *testing.T) {
			r := loadReport(t, tc.fixture)
			got := renderSARIF(t, r, Options{SourceLines: sourceLines(t, tc.sources...)})
			golden.Assert(t, filepath.Join("testdata", "sarif", tc.name+".golden"), got)
		})
	}
}

// sarifDoc is a loose view of a SARIF log for structural assertions.
type sarifDoc struct {
	Runs []struct {
		Tool struct {
			Driver struct {
				Rules []struct {
					ID string `json:"id"`
				} `json:"rules"`
			} `json:"driver"`
		} `json:"tool"`
		Invocations []struct {
			ExecutionSuccessful        bool `json:"executionSuccessful"`
			ToolExecutionNotifications []struct {
				Level   string `json:"level"`
				Message struct {
					Text string `json:"text"`
				} `json:"message"`
				Descriptor struct {
					ID string `json:"id"`
				} `json:"descriptor"`
			} `json:"toolExecutionNotifications"`
		} `json:"invocations"`
		Results []struct {
			RuleID              string            `json:"ruleId"`
			RuleIndex           int               `json:"ruleIndex"`
			PartialFingerprints map[string]string `json:"partialFingerprints"`
			Locations           []looseLocation   `json:"locations"`
			RelatedLocations    []looseLocation   `json:"relatedLocations"`
		} `json:"results"`
	} `json:"runs"`
}

type looseLocation struct {
	PhysicalLocation struct {
		ArtifactLocation struct {
			URI       string `json:"uri"`
			URIBaseID string `json:"uriBaseId"`
		} `json:"artifactLocation"`
		Region map[string]int `json:"region"`
	} `json:"physicalLocation"`
}

func decodeSARIF(t *testing.T, data []byte) sarifDoc {
	t.Helper()
	var d sarifDoc
	if err := json.Unmarshal(data, &d); err != nil {
		t.Fatalf("decode SARIF: %v", err)
	}
	if len(d.Runs) != 1 {
		t.Fatalf("got %d runs, want 1", len(d.Runs))
	}
	return d
}

func TestSARIFStructure(t *testing.T) {
	r := loadReport(t, "all-codes.json")
	out := renderSARIF(t, r, Options{SourceLines: sourceLines(t, "all-codes.Dockerfile", "all-codes.dockerignore")})
	if bytes.Contains(out, []byte("security-severity")) {
		t.Error("output contains security-severity")
	}
	d := decodeSARIF(t, out)
	run := d.Runs[0]
	if len(run.Results) != len(r.Findings) {
		t.Fatalf("got %d results, want %d", len(run.Results), len(r.Findings))
	}
	static := codes.Static()
	if len(run.Tool.Driver.Rules) != len(static) {
		t.Fatalf("got %d rules, want %d", len(run.Tool.Driver.Rules), len(static))
	}
	for _, res := range run.Results {
		if res.RuleIndex < 0 || res.RuleIndex >= len(run.Tool.Driver.Rules) ||
			run.Tool.Driver.Rules[res.RuleIndex].ID != res.RuleID {
			t.Errorf("result %s: ruleIndex %d does not point at its rule", res.RuleID, res.RuleIndex)
		}
		if len(res.Locations) != 1 {
			t.Errorf("result %s: got %d locations, want 1", res.RuleID, len(res.Locations))
		}
		for _, loc := range append(res.Locations, res.RelatedLocations...) {
			al := loc.PhysicalLocation.ArtifactLocation
			if al.URI == "" || strings.Contains(al.URI, ":") || strings.HasPrefix(al.URI, "/") {
				t.Errorf("result %s: uri %q is not relative", res.RuleID, al.URI)
			}
			if al.URIBaseID != "%SRCROOT%" {
				t.Errorf("result %s: uriBaseId %q", res.RuleID, al.URIBaseID)
			}
			for _, k := range []string{"startLine", "startColumn", "endLine", "endColumn"} {
				if _, ok := loc.PhysicalLocation.Region[k]; !ok {
					t.Errorf("result %s: region %v lacks %s", res.RuleID, loc.PhysicalLocation.Region, k)
				}
			}
		}
	}
}

// TestSARIFRulesAreStaticCodes checks that the rules are exactly the codes
// lint can emit, so registering build-only codes leaves lint SARIF unchanged.
func TestSARIFRulesAreStaticCodes(t *testing.T) {
	d := decodeSARIF(t, renderSARIF(t, reportWith(), Options{}))
	var got []string
	for _, r := range d.Runs[0].Tool.Driver.Rules {
		got = append(got, r.ID)
	}
	var want []string
	for _, c := range codes.Static() {
		want = append(want, c.ID)
	}
	if !slices.Equal(got, want) {
		t.Errorf("SARIF rules = %q, want the static codes %q", got, want)
	}
}

func TestSARIFRegionWithoutSourceLines(t *testing.T) {
	r := loadReport(t, "all-codes.json")
	d := decodeSARIF(t, renderSARIF(t, r, Options{}))
	region := d.Runs[0].Results[0].Locations[0].PhysicalLocation.Region
	want := map[string]int{"startLine": 4, "startColumn": 1, "endLine": 4}
	if len(region) != len(want) {
		t.Fatalf("region = %v, want %v", region, want)
	}
	for k, v := range want {
		if region[k] != v {
			t.Errorf("region = %v, want %v", region, want)
		}
	}
}

func oneFinding(file string, line int, evidence string) report.Finding {
	return report.Finding{
		Code:       "CB502",
		Title:      "Unpinned base image",
		Severity:   report.SeverityWarning,
		Confidence: report.ConfidencePossible,
		Summary:    "FROM alpine is not pinned by digest",
		Location:   report.Location{File: file, Line: line, EndLine: line},
		Evidence:   json.RawMessage(evidence),
		Docs:       codes.DocsBase + "CB502.md",
	}
}

func reportWith(fs ...report.Finding) *report.Report {
	r := report.New("lint", report.Tool{Name: "cacheblame", Version: "v0.1.0"})
	r.Inputs = report.Inputs{Context: ".", Dockerfile: "Dockerfile"}
	r.Findings = fs
	r.Finalize()
	return r
}

func TestSARIFEndColumnCountsUTF16(t *testing.T) {
	line := "COPY ü 😀 /x"
	r := reportWith(oneFinding("Dockerfile", 2, `{"reference":"alpine"}`))
	opt := Options{SourceLines: map[string][]string{"Dockerfile": {"FROM alpine", line}}}
	d := decodeSARIF(t, renderSARIF(t, r, opt))
	got := d.Runs[0].Results[0].Locations[0].PhysicalLocation.Region["endColumn"]
	want := len(utf16.Encode([]rune(line))) + 1
	if got != want {
		t.Errorf("endColumn = %d, want %d", got, want)
	}
}

func fingerprints(t *testing.T, r *report.Report) []string {
	t.Helper()
	d := decodeSARIF(t, renderSARIF(t, r, Options{}))
	var out []string
	for _, res := range d.Runs[0].Results {
		fp, ok := res.PartialFingerprints["cacheblameFingerprint/v1"]
		if !ok {
			t.Fatalf("result %s has no cacheblameFingerprint/v1", res.RuleID)
		}
		out = append(out, fp)
	}
	return out
}

func TestSARIFFingerprintStableUnderLineShift(t *testing.T) {
	before := fingerprints(t, reportWith(oneFinding("Dockerfile", 1, `{"reference":"alpine"}`)))
	after := fingerprints(t, reportWith(oneFinding("Dockerfile", 4, `{"reference":"alpine"}`)))
	if before[0] != after[0] {
		t.Errorf("fingerprint changed when the finding moved: %s != %s", before[0], after[0])
	}
	other := fingerprints(t, reportWith(oneFinding("Dockerfile", 1, `{"reference":"debian"}`)))
	if other[0] == before[0] {
		t.Error("fingerprint does not depend on the evidence")
	}
}

func TestSARIFFingerprintCountsOccurrences(t *testing.T) {
	fps := fingerprints(t, reportWith(
		oneFinding("Dockerfile", 1, `{"reference":"alpine"}`),
		oneFinding("Dockerfile", 5, `{"reference":"alpine"}`),
	))
	if fps[0] == fps[1] {
		t.Error("identical findings share a fingerprint; the occurrence index is missing")
	}
}

func TestSARIFNotices(t *testing.T) {
	r := loadReport(t, "all-codes.json")
	d := decodeSARIF(t, renderSARIF(t, r, Options{}))
	inv := d.Runs[0].Invocations
	if len(inv) != 1 || !inv[0].ExecutionSuccessful {
		t.Fatalf("invocations = %+v, want one successful invocation", inv)
	}
	ns := inv[0].ToolExecutionNotifications
	if len(ns) != len(r.Notices) {
		t.Fatalf("got %d notifications, want %d", len(ns), len(r.Notices))
	}
	for i, n := range ns {
		if n.Level != "note" || n.Message.Text != r.Notices[i].Message || n.Descriptor.ID != r.Notices[i].Kind {
			t.Errorf("notification %d = %+v, want note %q / %q", i, n, r.Notices[i].Kind, r.Notices[i].Message)
		}
	}
}

func TestSARIFSemanticVersion(t *testing.T) {
	for version, want := range map[string]string{
		"v0.1.0":              `"semanticVersion": "0.1.0"`,
		"1.2.3-rc.1":          `"semanticVersion": "1.2.3-rc.1"`,
		"(devel)":             "",
		"v0.0.0-20261208-abc": `"semanticVersion": "0.0.0-20261208-abc"`,
	} {
		r := reportWith()
		r.Tool.Version = version
		out := string(renderSARIF(t, r, Options{}))
		if want == "" {
			if strings.Contains(out, "semanticVersion") {
				t.Errorf("version %q: semanticVersion present, want omitted", version)
			}
			continue
		}
		if !strings.Contains(out, want) {
			t.Errorf("version %q: output lacks %s", version, want)
		}
	}
}

func TestSARIFUnknownCode(t *testing.T) {
	for _, code := range []string{"CB999", "CB001"} {
		f := oneFinding("Dockerfile", 1, `{}`)
		f.Code = code
		if err := SARIF(&bytes.Buffer{}, reportWith(f), Options{}); err == nil {
			t.Errorf("SARIF accepted a finding with code %s, which is not a rule", code)
		}
	}
}

// TestSARIFMatchesOASISSchema validates the goldens against the official
// SARIF 2.1.0 schema. The schema is not vendored (D17): CI downloads it at a
// pinned commit and names the file in CACHEBLAME_SARIF_SCHEMA.
func TestSARIFMatchesOASISSchema(t *testing.T) {
	path := os.Getenv("CACHEBLAME_SARIF_SCHEMA")
	if path == "" {
		t.Skip("CACHEBLAME_SARIF_SCHEMA is not set")
	}
	f, err := os.Open(path) //nolint:gosec // path is chosen by CI
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	doc, err := jsonschema.UnmarshalJSON(f)
	if err != nil {
		t.Fatal(err)
	}
	const url = "file:///sarif-schema-2.1.0.json"
	c := jsonschema.NewCompiler()
	if err := c.AddResource(url, doc); err != nil {
		t.Fatal(err)
	}
	schema, err := c.Compile(url)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range sarifCases {
		data, err := os.ReadFile(filepath.Join("testdata", "sarif", tc.name+".golden"))
		if err != nil {
			t.Fatal(err)
		}
		inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if err := schema.Validate(inst); err != nil {
			t.Errorf("%s.golden does not match the SARIF 2.1.0 schema:\n%v", tc.name, err)
		}
	}
}

func TestSARIFMessageIsSentences(t *testing.T) {
	tests := []struct {
		name, summary string
		fix           *report.Fix
		want          string
	}{
		{"no fix", "FROM alpine is not pinned by digest", nil,
			"FROM alpine is not pinned by digest."},
		{"fix", "FROM alpine is not pinned by digest", &report.Fix{Kind: report.FixManual, Description: "Pin the image by digest"},
			"FROM alpine is not pinned by digest. Fix: Pin the image by digest."},
		{"already punctuated", "Is it pinned?", &report.Fix{Kind: report.FixManual, Description: "Pin it."},
			"Is it pinned? Fix: Pin it."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := oneFinding("Dockerfile", 1, `{"reference":"alpine"}`)
			f.Summary, f.Fix = tt.summary, tt.fix
			var d struct {
				Runs []struct {
					Results []struct {
						Message struct {
							Text string `json:"text"`
						} `json:"message"`
					} `json:"results"`
				} `json:"runs"`
			}
			if err := json.Unmarshal(renderSARIF(t, reportWith(f), Options{}), &d); err != nil {
				t.Fatal(err)
			}
			if got := d.Runs[0].Results[0].Message.Text; got != tt.want {
				t.Errorf("message.text = %q, want %q", got, tt.want)
			}
		})
	}
}
