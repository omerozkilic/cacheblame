package redact

import (
	"strings"
	"testing"
)

func TestMaskerMasksKnownValues(t *testing.T) {
	m := NewMasker([]string{"synthetic-1"})
	got := m.String("[3/4] RUN echo synthetic-1")
	if want := "[3/4] RUN echo ***"; got != want {
		t.Fatalf("String() = %q, want %q", got, want)
	}
}

func TestMaskerIgnoresShortValues(t *testing.T) {
	m := NewMasker([]string{"abc", "", "äöü"})
	in := "RUN echo abc äöü"
	if got := m.String(in); got != in {
		t.Fatalf("String(%q) = %q, want it unchanged", in, got)
	}
}

func TestMaskerLongestFirst(t *testing.T) {
	m := NewMasker([]string{"abcd", "abcdef"})
	if got, want := m.String("xabcdefx"), "x***x"; got != want {
		t.Fatalf("String() = %q, want %q", got, want)
	}
}

func TestMaskerNilSafe(t *testing.T) {
	var m *Masker
	if got, want := m.String("Bearer abcdefgh"), "Bearer ***"; got != want {
		t.Fatalf("nil Masker String() = %q, want %q", got, want)
	}
	if got, want := NewMasker(nil).String("plain"), "plain"; got != want {
		t.Fatalf("empty Masker String() = %q, want %q", got, want)
	}
}

func TestMaskerAppliesCredentials(t *testing.T) {
	m := NewMasker([]string{"synthetic-1"})
	got := m.String("synthetic-1 AKIAQSENTINEL0000000")
	if want := "*** ***"; got != want {
		t.Fatalf("String() = %q, want %q", got, want)
	}
}

func TestMaskerMasksValuesFormedByMasking(t *testing.T) {
	// Masking one value must not leave another value behind.
	m := NewMasker([]string{"x***", "abcd"})
	got := m.String("xabcd")
	for _, v := range []string{"x***", "abcd"} {
		if strings.Contains(got, v) {
			t.Fatalf("String() = %q still contains %q", got, v)
		}
	}
}

func TestCredentialPatterns(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"url userinfo", "pull https://u:p@reg.example/app", "pull https://***@reg.example/app"},
		{"url user only", "git+ssh://deploy@git.example/r.git", "git+ssh://***@git.example/r.git"},
		{"url userinfo negative", "https://reg.example/app@sha256:abcd", "https://reg.example/app@sha256:abcd"},
		{"url query", "https://ctx.example/a.tar.gz?sig=abc&exp=1 next", "https://ctx.example/a.tar.gz?*** next"},
		{"url query negative", "what? https://ctx.example/a", "what? https://ctx.example/a"},
		{"bearer", "Authorization: Bearer abc.def-123", "Authorization: Bearer ***"},
		{"bearer lower", "bearer xyz123", "bearer ***"},
		{"bearer negative", "Bearer", "Bearer"},
		{"aws access key", "key AKIAQSENTINEL0000000 end", "key *** end"},
		{"aws negative", "AKIAshort", "AKIAshort"},
		{"github token", "ghp_" + strings.Repeat("a1B2", 9), "***"},
		{"github server token", "ghs_" + strings.Repeat("Z", 20), "***"},
		{"github negative", "ghp_short123", "ghp_short123"},
		{"gitlab token", "glpat-" + strings.Repeat("x_-9", 5), "***"},
		{"gitlab negative", "glpat-short", "glpat-short"},
		{"jwt", "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.c2lnbmF0dXJl", "***"},
		{"jwt negative", "eyJonly.part", "eyJonly.part"},
		{
			"pem",
			"a -----BEGIN RSA PRIVATE KEY-----\nMIIB\nxyz\n-----END RSA PRIVATE KEY----- b",
			"a *** b",
		},
		{"pem unterminated", "-----BEGIN PRIVATE KEY-----\nMIIB", "***"},
		{"pem public negative", "-----BEGIN PUBLIC KEY-----", "-----BEGIN PUBLIC KEY-----"},
		{"password assignment", "password=hunter22", "password=***"},
		{"secret colon", "client_secret: s3cr3t", "client_secret: ***"},
		{"token env", "GITHUB_TOKEN=abc", "GITHUB_TOKEN=***"},
		{"api key", "X_API-KEY = k", "X_API-KEY = ***"},
		{"passwd", "passwd:x", "passwd:***"},
		{"s3 secret key", "secret_access_key=Ab/12+cd", "secret_access_key=***"},
		{"s3 cache spec", "type=s3,access_key_id=AKIAQSENTINEL0000000,secret_access_key=xyz", "type=s3,access_key_id=***,secret_access_key=***"},
		{"secret key", "SECRET_KEY: xyz", "SECRET_KEY: ***"},
		{"azure account key", "account_key=xyz", "account_key=***"},
		{"assignment negative", "token_count=3", "token_count=3"},
		{"no credential", "[2/5] RUN go build ./...", "[2/5] RUN go build ./..."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Credentials(tt.in); got != tt.want {
				t.Fatalf("Credentials(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestCredentialsIdempotent(t *testing.T) {
	for _, in := range []string{
		"https://u:p@h/x?q=1", "Bearer tok", "password=x", "AKIAQSENTINEL0000000",
	} {
		once := Credentials(in)
		if twice := Credentials(once); twice != once {
			t.Fatalf("Credentials not idempotent for %q: %q then %q", in, once, twice)
		}
	}
}
