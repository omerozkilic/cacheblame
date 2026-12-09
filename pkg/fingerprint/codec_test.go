package fingerprint

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// gzipFixture reads testdata/name and returns it gzip-compressed, the way
// fingerprints are stored.
func gzipFixture(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func decodeFixture(t *testing.T, name string) *Fingerprint {
	t.Helper()
	f, err := Decode(bytes.NewReader(gzipFixture(t, name)))
	if err != nil {
		t.Fatalf("Decode(%s): %v", name, err)
	}
	return f
}

func encode(t *testing.T, f *Fingerprint) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := Encode(&buf, f); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func gunzip(t *testing.T, b []byte) []byte {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestEncodeDecodeRoundTrip(t *testing.T) {
	f := decodeFixture(t, "v1-miss.json")
	if f.Kind != Kind || f.SchemaVersion != SchemaVersion || f.ID != "20261208T102001Z-b71e04d2" {
		t.Fatalf("header = %q %d %q", f.Kind, f.SchemaVersion, f.ID)
	}
	if got := len(f.Context.Dirs["src/"].Files); got != 3 {
		t.Fatalf("src/ has %d rows, want 3", got)
	}
	main := f.Context.Dirs["src/"].Files[1]
	want := Node{Name: "main.go", Type: NodeFile, Mode: 0o644, Size: 1234, Hash: "3fa1c2d4e5f60718", Xattrs: "1a2b3c4d5e6f7081"}
	if main != want {
		t.Fatalf("row = %+v, want %+v", main, want)
	}

	g, err := Decode(bytes.NewReader(encode(t, f)))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f, g) {
		t.Fatalf("round trip changed the fingerprint:\n got %+v\nwant %+v", g, f)
	}

	// The fixture is written in canonical field order, so the encoded JSON
	// equals it byte for byte once whitespace is removed.
	raw, err := os.ReadFile(filepath.Join("testdata", "v1-miss.json"))
	if err != nil {
		t.Fatal(err)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		t.Fatal(err)
	}
	if got := gunzip(t, encode(t, f)); !bytes.Equal(bytes.TrimSpace(got), compact.Bytes()) {
		t.Fatalf("encoded JSON differs from the fixture:\n got %s\nwant %s", got, compact.Bytes())
	}
}

func TestEncodeDeterministic(t *testing.T) {
	f := decodeFixture(t, "v1-miss.json")
	a, b := encode(t, f), encode(t, f)
	if !bytes.Equal(a, b) {
		t.Fatal("two encodes of the same fingerprint differ")
	}
	zr, err := gzip.NewReader(bytes.NewReader(a))
	if err != nil {
		t.Fatal(err)
	}
	if zr.Name != "" || zr.Comment != "" || !zr.ModTime.IsZero() || zr.Extra != nil {
		t.Fatalf("gzip header carries name %q, comment %q, mtime %v, extra %v", zr.Name, zr.Comment, zr.ModTime, zr.Extra)
	}
	// MTIME bytes 4..7 of the member header are zero.
	if !bytes.Equal(a[4:8], []byte{0, 0, 0, 0}) {
		t.Fatalf("gzip MTIME = % x, want zero", a[4:8])
	}
}

func TestEncodeRejectsWrongHeader(t *testing.T) {
	for _, f := range []*Fingerprint{
		{Kind: "other", SchemaVersion: SchemaVersion},
		{Kind: Kind, SchemaVersion: 2},
		nil,
	} {
		if err := Encode(io.Discard, f); err == nil {
			t.Errorf("Encode(%+v) = nil error", f)
		}
	}
}

func TestDecodeRejectsNewerVersion(t *testing.T) {
	_, err := Decode(bytes.NewReader(gzipFixture(t, "v1-newer.json")))
	if !errors.Is(err, ErrNewerVersion) {
		t.Fatalf("err = %v, want ErrNewerVersion", err)
	}
}

func TestDecodeRejectsWrongKind(t *testing.T) {
	_, err := Decode(bytes.NewReader(gzipFixture(t, "v1-wrong-kind.json")))
	if !errors.Is(err, ErrWrongKind) {
		t.Fatalf("err = %v, want ErrWrongKind", err)
	}
}

func TestDecodeIgnoresUnknownFields(t *testing.T) {
	f := decodeFixture(t, "v1-unknown-fields.json")
	if f.Tool.Version != "v0.2.9" {
		t.Fatalf("tool = %+v", f.Tool)
	}
	rows := f.Context.Dirs[""].Files
	if len(rows) != 2 || rows[1].Name != "b.txt" || rows[1].Xattrs != "1a2b3c4d5e6f7081" {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestDecodeRejectsGarbage(t *testing.T) {
	for name, in := range map[string][]byte{
		"not gzip":       []byte(`{"kind":"cacheblame.fingerprint"}`),
		"empty":          nil,
		"truncated gzip": gzipFixture(t, "v1-miss.json")[:40],
	} {
		if _, err := Decode(bytes.NewReader(in)); err == nil {
			t.Errorf("%s: Decode = nil error", name)
		}
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = io.WriteString(zw, `{"kind":"cacheblame.fingerprint","schemaVersion":1,"context":{"dirs":{"":{"f":[["x","?"]]}}}}`)
	_ = zw.Close()
	if _, err := Decode(&buf); err == nil || !strings.Contains(err.Error(), "row") {
		t.Errorf("unknown row type: err = %v", err)
	}
}
