package dockerfile

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func FuzzParse(f *testing.F) {
	seeds, err := filepath.Glob(filepath.Join("testdata", "*.Dockerfile"))
	if err != nil {
		f.Fatal(err)
	}
	for _, s := range seeds {
		src, err := os.ReadFile(s)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(src)
	}

	f.Fuzz(func(t *testing.T, src []byte) {
		file, err := Parse("Dockerfile", src)
		if err != nil {
			var pe *ParseError
			if !errors.As(err, &pe) {
				t.Fatalf("err = %T (%v), want *ParseError", err, err)
			}
			if pe.Line < 1 {
				t.Fatalf("ParseError.Line = %d, want >= 1", pe.Line)
			}
			return
		}
		n := len(file.Lines)
		check := func(what string, r Range) {
			if r.StartLine < 1 || r.StartLine > r.EndLine || r.EndLine > n {
				t.Fatalf("%s Location %v outside 1..%d", what, r, n)
			}
		}
		for _, a := range file.MetaArgs {
			check("meta ARG", a.Location)
		}
		for _, s := range file.Stages {
			check("FROM", s.Location)
			for _, in := range s.Instructions {
				check(in.Kind, in.Location)
			}
		}
	})
}
