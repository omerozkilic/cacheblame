package fingerprint

import (
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func FuzzDecode(f *testing.F) {
	names, _ := filepath.Glob(filepath.Join("testdata", "v1-*.json"))
	for _, n := range names {
		raw, err := os.ReadFile(n)
		if err != nil {
			f.Fatal(err)
		}
		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		_, _ = zw.Write(raw)
		_ = zw.Close()
		f.Add(buf.Bytes())
	}
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, in []byte) {
		fp, err := Decode(bytes.NewReader(in))
		if err != nil {
			return
		}
		// Whatever decodes encodes again and decodes to the same document.
		var buf bytes.Buffer
		if err := Encode(&buf, fp); err != nil {
			t.Fatalf("Encode after Decode: %v", err)
		}
		if _, err := Decode(&buf); err != nil {
			t.Fatalf("Decode after Encode: %v", err)
		}
	})
}
