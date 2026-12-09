package redact

import (
	"encoding/csv"
	"regexp"
	"strings"
)

// CacheRef is a --cache-from or --cache-to reference reduced to allow-listed
// attributes. Every other attribute, such as tokens, keys, regions, buckets
// and local paths, is dropped.
type CacheRef struct {
	Type  string
	Ref   string
	Scope string
	Name  string
	Mode  string
}

// urlUserinfo matches the userinfo of a URL, which a Ref never keeps.
var urlUserinfo = regexp.MustCompile(`(?i)^([a-z][a-z0-9+.-]*://)[^/@?#]*@`)

// ParseCacheRef parses a buildx cache spec such as "type=gha,scope=main" or
// a bare registry reference such as "user/app:cache". Kept values also pass
// through [Credentials].
func ParseCacheRef(spec string) CacheRef {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return CacheRef{}
	}
	if !strings.Contains(spec, "=") {
		return CacheRef{Type: "registry", Ref: cleanRef(spec)}
	}
	fields, err := csv.NewReader(strings.NewReader(spec)).Read()
	if err != nil {
		fields = strings.Split(spec, ",")
	}
	var c CacheRef
	for _, f := range fields {
		k, v, ok := strings.Cut(f, "=")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "type":
			c.Type = Credentials(v)
		case "ref":
			c.Ref = cleanRef(v)
		case "scope":
			c.Scope = Credentials(v)
		case "name":
			c.Name = Credentials(v)
		case "mode":
			c.Mode = Credentials(v)
		}
	}
	return c
}

// cleanRef drops URL userinfo from a reference and masks credentials.
func cleanRef(ref string) string {
	return Credentials(urlUserinfo.ReplaceAllString(ref, "${1}"))
}
