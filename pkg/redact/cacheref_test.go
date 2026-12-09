package redact

import (
	"strings"
	"testing"
)

func TestParseCacheRefDropsSecrets(t *testing.T) {
	tests := []struct {
		spec string
		want CacheRef
	}{
		{
			"type=s3,region=eu-west-1,bucket=b,name=app,access_key_id=AKIAQSENTINEL0000000,secret_access_key=s,session_token=t",
			CacheRef{Type: "s3", Name: "app"},
		},
		{"type=local,src=/home/x/cache", CacheRef{Type: "local"}},
		{"type=registry,ref=https://u:p@reg/app:cache", CacheRef{Type: "registry", Ref: "https://reg/app:cache"}},
		{"type=gha,scope=main,token=abc,url=https://cache.example/?sig=1", CacheRef{Type: "gha", Scope: "main"}},
		{"type=registry,ref=reg.example/app:cache,mode=max", CacheRef{Type: "registry", Ref: "reg.example/app:cache", Mode: "max"}},
		{"user/app:cache", CacheRef{Type: "registry", Ref: "user/app:cache"}},
		{`type=registry,"ref=reg.example/app:c1"`, CacheRef{Type: "registry", Ref: "reg.example/app:c1"}},
		{"TYPE=inline", CacheRef{Type: "inline"}},
		{"", CacheRef{}},
	}
	for _, tt := range tests {
		t.Run(tt.spec, func(t *testing.T) {
			got := ParseCacheRef(tt.spec)
			if got != tt.want {
				t.Fatalf("ParseCacheRef(%q) = %+v, want %+v", tt.spec, got, tt.want)
			}
			all := got.Type + got.Ref + got.Scope + got.Name + got.Mode
			for _, s := range []string{"AKIAQSENTINEL", "u:p", "/home/", "abc", "sig="} {
				if strings.Contains(all, s) {
					t.Fatalf("ParseCacheRef(%q) = %+v leaks %q", tt.spec, got, s)
				}
			}
		})
	}
}

func TestParseCacheRefMasksCredentialsInKeptAttributes(t *testing.T) {
	got := ParseCacheRef("type=gha,scope=password=hunter22")
	if strings.Contains(got.Scope, "hunter22") {
		t.Fatalf("scope leaks a credential: %+v", got)
	}
}
