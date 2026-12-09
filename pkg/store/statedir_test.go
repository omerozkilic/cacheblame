package store

import (
	"strings"
	"testing"
)

func TestStateDir(t *testing.T) {
	tests := []struct {
		name    string
		goos    string
		env     map[string]string
		home    string
		want    string
		wantErr bool
	}{
		{name: "linux default", goos: "linux", home: "/home/u", want: "/home/u/.local/state/cacheblame"},
		{name: "linux absolute XDG_STATE_HOME", goos: "linux", env: map[string]string{"XDG_STATE_HOME": "/xdg/state"}, home: "/home/u", want: "/xdg/state/cacheblame"},
		{name: "linux relative XDG_STATE_HOME ignored", goos: "linux", env: map[string]string{"XDG_STATE_HOME": "rel/state"}, home: "/home/u", want: "/home/u/.local/state/cacheblame"},
		{name: "freebsd follows linux", goos: "freebsd", home: "/home/u", want: "/home/u/.local/state/cacheblame"},
		{name: "linux without home", goos: "linux", wantErr: true},
		{name: "darwin default", goos: "darwin", home: "/Users/u", want: "/Users/u/Library/Application Support/cacheblame"},
		{name: "darwin XDG_STATE_HOME", goos: "darwin", env: map[string]string{"XDG_STATE_HOME": "/xdg/state"}, home: "/Users/u", want: "/xdg/state/cacheblame"},
		{name: "windows LocalAppData", goos: "windows", env: map[string]string{"LocalAppData": `C:\Users\u\AppData\Local`, "XDG_STATE_HOME": "/xdg"}, home: `C:\Users\u`, want: `C:\Users\u\AppData\Local\cacheblame`},
		{name: "windows without LocalAppData", goos: "windows", home: `C:\Users\u`, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			getenv := func(k string) string { return tt.env[k] }
			got, err := StateDir(tt.goos, getenv, tt.home)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("StateDir = %q, want error", got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("StateDir = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestStateDirErrorHasNoEnvValue(t *testing.T) {
	_, err := StateDir("windows", func(string) string { return "" }, `C:\synthetic-1`)
	if err == nil || strings.Contains(err.Error(), "synthetic-1") {
		t.Fatalf("err = %v", err)
	}
}
