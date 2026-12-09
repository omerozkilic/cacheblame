package trace

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func FuzzParserLine(f *testing.F) {
	for _, path := range []string{"fail-docker/b1.rawjson", "cacheimport/missing-local.rawjson", "mstage-docker/b2.historylogs.rawjson"} {
		b, err := os.ReadFile(filepath.Join("testdata", filepath.FromSlash(path)))
		if err != nil {
			f.Fatal(err)
		}
		sc := bufio.NewScanner(bytes.NewReader(b))
		sc.Buffer(nil, maxLineBytes)
		for sc.Scan() {
			f.Add(append([]byte(nil), sc.Bytes()...))
		}
	}
	f.Add([]byte(`{"vertexes":[{"digest":"sha256:a","inputs":["sha256:a"],"started":"bad"}]}`))
	f.Add([]byte("null"))

	f.Fuzz(func(t *testing.T, line []byte) {
		p := NewParser("rawjson")
		ev := p.Line(line)
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 && !json.Valid(trimmed) && ev.Warning == "" {
			t.Fatalf("non-JSON line %q produced no warning", line)
		}
		if ev.Warning != "" && (len(ev.Vertexes) > 0 || len(ev.Statuses) > 0 || len(ev.Logs) > 0) {
			t.Fatalf("line %q is both a warning and an event", line)
		}
		tr := p.Trace()
		if len(tr.Order) != len(tr.Vertices) {
			t.Fatalf("Order has %d digests, Vertices %d", len(tr.Order), len(tr.Vertices))
		}
		for _, v := range ev.Vertexes {
			if tr.Vertices[v.Digest] != v {
				t.Fatalf("event vertex %s is not the merged vertex", v.Digest)
			}
		}
	})
}
