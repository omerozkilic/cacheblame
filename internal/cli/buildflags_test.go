package cli

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/omerozkilic/cacheblame/pkg/store"
)

func TestSplitBuildArgs(t *testing.T) {
	cases := []struct {
		args       []string
		own, rest  []string
		wantErrSub string
	}{
		{args: []string{"--format", "json", "-t", "x", "."}, own: []string{"--format", "json"}, rest: []string{"-t", "x", "."}},
		{args: []string{"--fail-on", "any", "--", "--format", "x", "."}, own: []string{"--fail-on", "any"}, rest: []string{"--format", "x", "."}},
		{args: []string{"-t", "x", "--format", "json", "."}, rest: []string{"-t", "x", "--format", "json", "."}},
		{args: []string{"--format=json", "--redact", "on", "--store=none", "--no-hash-cache", "."},
			own: []string{"--format=json", "--redact", "on", "--store=none", "--no-hash-cache"}, rest: []string{"."}},
		{args: []string{"--no-hash-cache=false", "-h"}, own: []string{"--no-hash-cache=false", "-h"}},
		{args: []string{"--", "--"}, rest: []string{"--"}},
		{args: []string{"."}, rest: []string{"."}},
		{args: []string{"--format"}, wantErrSub: "flag needs an argument: --format"},
	}
	for _, c := range cases {
		t.Run(strings.Join(c.args, " "), func(t *testing.T) {
			own, rest, err := splitBuildArgs(c.args)
			if c.wantErrSub != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErrSub) {
					t.Fatalf("err = %v, want %q", err, c.wantErrSub)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(own, c.own) || !reflect.DeepEqual(rest, c.rest) {
				t.Fatalf("split = %q | %q, want %q | %q", own, rest, c.own, c.rest)
			}
		})
	}
}

func TestRedactMode(t *testing.T) {
	env := func(ci string) func(string) string {
		return func(k string) string {
			if k == "CI" {
				return ci
			}
			return ""
		}
	}
	cases := []struct {
		flag  string
		ci    string
		isTTY bool
		want  bool
	}{
		{"on", "", true, true},
		{"off", "true", false, false},
		{"auto", "true", true, true},
		{"auto", "", false, true},
		{"auto", "", true, false},
	}
	for _, c := range cases {
		if got := redactMode(c.flag, env(c.ci), c.isTTY); got != c.want {
			t.Errorf("redactMode(%q, CI=%q, tty=%t) = %t, want %t", c.flag, c.ci, c.isTTY, got, c.want)
		}
	}
}

func TestStoreLocation(t *testing.T) {
	getenv := func(v string) func(string) string {
		return func(k string) string {
			if k == "CACHEBLAME_STORE" {
				return v
			}
			return ""
		}
	}
	abs, err := filepath.Abs("rel")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		flag, env string
		want      store.Location
		err       bool
	}{
		{flag: "", env: "", want: store.Location{Kind: store.KindLocal}},
		{flag: "none", env: "rel", want: store.Location{Kind: store.KindNone}},
		{flag: "", env: "rel", want: store.Location{Kind: store.KindLocal, Path: abs}},
		{flag: "file://rel", want: store.Location{Kind: store.KindLocal, Path: abs}},
		{flag: "oci://x", err: true},
		{flag: "s3://x", err: true},
	}
	for _, c := range cases {
		got, err := storeLocation(c.flag, getenv(c.env))
		if c.err {
			if err == nil {
				t.Errorf("storeLocation(%q) = %+v, want an error", c.flag, got)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("storeLocation(%q, env %q) = %+v, %v; want %+v", c.flag, c.env, got, err, c.want)
		}
	}
}
