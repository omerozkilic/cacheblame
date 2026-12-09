package trace

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// stepVertexName matches BuildKit's numbered step vertices, such as
// "[base 2/4] COPY a.txt ./".
var stepVertexName = regexp.MustCompile(`^\[\S+ \d+/\d+\] (\S+)`)

func decodeProvenanceFixture(t *testing.T, path string) *Provenance {
	t.Helper()
	p, err := DecodeProvenance(readFixture(t, path))
	if err != nil {
		t.Fatalf("DecodeProvenance(%s): %v", path, err)
	}
	return p
}

// checkProvenanceMapsSteps asserts that every numbered step vertex of the live
// stream has a digestMapping entry and that the source lines of its step start
// with the vertex's instruction keyword.
func checkProvenanceMapsSteps(t *testing.T, c string, p *Provenance) {
	t.Helper()
	if p.Frontend != "dockerfile.v0" {
		t.Errorf("Frontend = %q, want dockerfile.v0", p.Frontend)
	}
	if want := readFixture(t, "contexts/mstage/Dockerfile"); !bytes.Equal(p.DockerfileBytes, want) {
		t.Errorf("DockerfileBytes differ from contexts/mstage/Dockerfile:\n%s", p.DockerfileBytes)
	}
	lines := strings.Split(string(p.DockerfileBytes), "\n")
	tr := parseFixture(t, c+"/b2.rawjson", SourceRawJSON)
	steps := 0
	for _, d := range tr.Order {
		m := stepVertexName.FindStringSubmatch(tr.Vertices[d].Name())
		if m == nil {
			continue
		}
		steps++
		step, ok := p.DigestMapping[d]
		if !ok {
			t.Errorf("step vertex %q has no digestMapping entry", tr.Vertices[d].Name())
			continue
		}
		locs := p.StepLocations[step]
		if len(locs) == 0 && m[1] != "FROM" {
			t.Errorf("%s (%q) has no source location", step, tr.Vertices[d].Name())
		}
		for _, r := range locs {
			if r.StartLine < 1 || r.EndLine < r.StartLine || r.EndLine > len(lines) {
				t.Errorf("%s: range %+v outside the Dockerfile", step, r)
				continue
			}
			if !strings.HasPrefix(lines[r.StartLine-1], m[1]+" ") {
				t.Errorf("%s (%q) located at line %d %q", step, tr.Vertices[d].Name(), r.StartLine, lines[r.StartLine-1])
			}
		}
	}
	if steps < 9 {
		t.Errorf("found %d step vertices, want the recorded multi-stage build", steps)
	}
}

func TestDecodeProvenanceV1(t *testing.T) {
	for _, c := range []string{"mstage-docker", "mstage-dc"} {
		t.Run(c, func(t *testing.T) {
			p := decodeProvenanceFixture(t, c+"/b2.provenance.json")
			checkProvenanceMapsSteps(t, c, p)
			// The shared FROM of stages base and deps is one LLB step at lines 1 and 6.
			var from []int
			for _, locs := range p.StepLocations {
				if len(locs) == 2 {
					from = []int{locs[0].StartLine, locs[1].StartLine}
				}
			}
			if fmt.Sprint(from) != "[1 6]" {
				t.Errorf("shared FROM lines = %v, want [1 6]", from)
			}
			want := "sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec"
			if got := p.Materials["busybox:1.37"]; got != want || len(p.Materials) != 1 {
				t.Errorf("Materials = %v, want busybox:1.37 → %s", p.Materials, want)
			}
		})
	}
}

func TestDecodeProvenanceV02(t *testing.T) {
	p := decodeProvenanceFixture(t, "mstage-bk0270/b2.provenance.json")
	checkProvenanceMapsSteps(t, "mstage-bk0270", p)
	want := "sha256:66a6306db78bf2dbf3487f293aa8d6990d8e506fdffab9cc43fe422becf886e4"
	if got := p.Materials["localhost:5000/cb/busybox:1.37"]; got != want || len(p.Materials) != 1 {
		t.Errorf("Materials = %v, want localhost:5000/cb/busybox:1.37 → %s", p.Materials, want)
	}
}

func TestDecodeProvenanceGateway(t *testing.T) {
	for _, b := range []string{"b1", "b2"} {
		p := decodeProvenanceFixture(t, "syntax110-docker/"+b+".provenance.json")
		if p.Frontend != "gateway.v0" {
			t.Errorf("%s: Frontend = %q, want gateway.v0", b, p.Frontend)
		}
		if len(p.DigestMapping) == 0 {
			t.Errorf("%s: empty digestMapping", b)
		}
		tr := parseFixture(t, "syntax110-docker/"+b+".rawjson", SourceRawJSON)
		hits := 0
		for _, d := range tr.Order {
			if _, ok := p.DigestMapping[d]; ok {
				hits++
			}
		}
		if hits != 0 {
			t.Errorf("%s: %d digestMapping hits against the live digests, want 0", b, hits)
		}
		if !bytes.HasPrefix(p.DockerfileBytes, []byte("# syntax=docker/dockerfile:1.10\n")) {
			t.Errorf("%s: DockerfileBytes = %q…", b, p.DockerfileBytes[:min(len(p.DockerfileBytes), 40)])
		}
		if p.Materials["docker/dockerfile:1.10"] == "" || p.Materials["busybox:1.37"] == "" {
			t.Errorf("%s: Materials = %v", b, p.Materials)
		}
	}
}

func TestDecodeProvenanceInTotoStatement(t *testing.T) {
	pred := readFixture(t, "mstage-docker/b2.provenance.json")
	stmt := []byte(`{"_type":"https://in-toto.io/Statement/v0.1","predicateType":"https://slsa.dev/provenance/v1","predicate":` + string(pred) + `}`)
	p, err := DecodeProvenance(stmt)
	if err != nil {
		t.Fatal(err)
	}
	if p.Frontend != "dockerfile.v0" || len(p.DigestMapping) != 12 {
		t.Errorf("Frontend %q, %d mappings", p.Frontend, len(p.DigestMapping))
	}
}

func TestDecodeProvenanceErrors(t *testing.T) {
	for _, in := range []string{``, `[]`, `{}`, `{"predicate":{}}`, `{"buildDefinition":`} {
		if _, err := DecodeProvenance([]byte(in)); err == nil {
			t.Errorf("DecodeProvenance(%q) = nil error", in)
		}
	}
}

func TestProvenanceFormatHidesDockerfile(t *testing.T) {
	p := decodeProvenanceFixture(t, "mstage-docker/b2.provenance.json")
	s := fmt.Sprintf("%v %+v %#v %s", p, p, *p, *p)
	if strings.Contains(s, "synthetic-default") || strings.Contains(s, "FROM") {
		t.Errorf("formatted provenance contains the Dockerfile: %s", s)
	}
}
