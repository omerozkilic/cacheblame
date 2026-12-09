package store

import (
	"strings"
	"testing"
)

func TestParseLocation(t *testing.T) {
	tests := []struct {
		in      string
		want    Location
		wantErr string
	}{
		{in: "none", want: Location{Kind: KindNone}},
		{in: "/var/lib/cb", want: Location{Kind: KindLocal, Path: "/var/lib/cb"}},
		{in: "rel/dir", want: Location{Kind: KindLocal, Path: "rel/dir"}},
		{in: `C:\state\cb`, want: Location{Kind: KindLocal, Path: `C:\state\cb`}},
		{in: "file:///var/lib/cb", want: Location{Kind: KindLocal, Path: "/var/lib/cb"}},
		{in: "file://rel/dir", want: Location{Kind: KindLocal, Path: "rel/dir"}},
		{in: "file:///C:/state/cb", want: Location{Kind: KindLocal, Path: "C:/state/cb"}},
		{in: "FILE:///x", want: Location{Kind: KindLocal, Path: "/x"}},
		{in: "", wantErr: "empty"},
		{in: "file://", wantErr: "empty"},
		{in: "gha://main", wantErr: "not supported until v0.3"},
		{in: "oci://registry.example/cache", wantErr: "not supported until v0.6"},
		{in: "s3://bucket/x", wantErr: "unknown store scheme"},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := ParseLocation(tt.in)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("ParseLocation(%q) = %+v, %v; want error containing %q", tt.in, got, err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("ParseLocation(%q) = %+v, want %+v", tt.in, got, tt.want)
			}
		})
	}
}
