package scenario

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// Placeholders that Normalize writes in place of values that differ
// between runs.
const (
	timePlaceholder     = "<time>"
	durationPlaceholder = "<duration>"
	refPlaceholder      = "<ref>"
	idPlaceholder       = "<id>"
	builderPlaceholder  = "<builder>"
	nodePlaceholder     = "<node>"
	driverPlaceholder   = "<driver>"
	versionPlaceholder  = "<version>"
	vcsPlaceholder      = "<vcs>"
	noncePlaceholder    = "@NONCE@"
)

var (
	rfc3339 = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})$`)
	digest  = regexp.MustCompile(`sha256:[0-9a-f]{64}`)
)

// Normalize rewrites a JSON report so that it can be compared with a golden
// file across runs, builders and machines, and returns it indented by two
// spaces with a final newline. Object keys keep their order.
//
//   - RFC 3339 timestamps become "<time>", duration and wallClock "<duration>"
//     and every number whose key ends in "Ms" 0.
//   - build.ref and baseline.buildRef become "<ref>", build.fingerprint and
//     baseline.id "<id>".
//   - In builder objects, name, node, driver and buildkitVersion become
//     "<builder>", "<node>", "<driver>" and "<version>"; a cacheSource of type
//     builder gets the name "<builder>". The builder is chosen by whoever
//     runs the scenarios, so the same goldens hold for every builder.
//   - A source object becomes {"vcs": "<vcs>"}.
//   - nonce becomes "@NONCE@" and every sha256 digest "sha256:<digest>"
//     inside any string.
//
// Steps, causes, evidence and consequences stay exact.
func Normalize(data []byte, nonce string) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := decodeValue(dec)
	if err != nil {
		return nil, fmt.Errorf("normalize: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("normalize: data after the top-level value")
	}
	v = normalizeValue(v, "", "", nonce)
	var b bytes.Buffer
	if err := encodeValue(&b, v, ""); err != nil {
		return nil, err
	}
	b.WriteByte('\n')
	return b.Bytes(), nil
}

// object is a JSON object that keeps the order of its keys.
type object struct {
	keys []string
	vals []any
}

// get returns the value of key, or nil.
func (o *object) get(key string) any {
	for i, k := range o.keys {
		if k == key {
			return o.vals[i]
		}
	}
	return nil
}

// decodeValue reads one JSON value: *object, []any, string, json.Number,
// bool or nil.
func decodeValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch d := tok.(type) {
	case json.Delim:
		switch d {
		case '{':
			o := &object{}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, ok := kt.(string)
				if !ok {
					return nil, fmt.Errorf("object key %v is not a string", kt)
				}
				val, err := decodeValue(dec)
				if err != nil {
					return nil, err
				}
				o.keys = append(o.keys, key)
				o.vals = append(o.vals, val)
			}
			_, err := dec.Token() // '}'
			return o, err
		case '[':
			a := []any{}
			for dec.More() {
				val, err := decodeValue(dec)
				if err != nil {
					return nil, err
				}
				a = append(a, val)
			}
			_, err := dec.Token() // ']'
			return a, err
		}
		return nil, fmt.Errorf("unexpected %v", d)
	default:
		return tok, nil
	}
}

// normalizeValue applies the rules of Normalize to v, the value of key in
// an object that is itself the value of parent ("" at the top level and
// inside arrays).
func normalizeValue(v any, parent, key, nonce string) any {
	switch x := v.(type) {
	case *object:
		if key == "source" {
			return &object{keys: []string{"vcs"}, vals: []any{vcsPlaceholder}}
		}
		builderSource := key == "cacheSource" && x.get("type") == "builder"
		for i, k := range x.keys {
			x.vals[i] = normalizeValue(x.vals[i], key, k, nonce)
			if builderSource && k == "name" {
				x.vals[i] = builderPlaceholder
			}
		}
		return x
	case []any:
		for i := range x {
			x[i] = normalizeValue(x[i], "", "", nonce)
		}
		return x
	case json.Number:
		if strings.HasSuffix(key, "Ms") {
			return json.Number("0")
		}
		return x
	case string:
		return normalizeString(x, parent, key, nonce)
	default:
		return v
	}
}

// normalizeString applies the rules of Normalize to the string value of key.
func normalizeString(s, parent, key, nonce string) string {
	switch {
	case rfc3339.MatchString(s):
		return timePlaceholder
	case key == "duration" || key == "wallClock":
		return durationPlaceholder
	case parent == "build" && key == "ref", parent == "baseline" && key == "buildRef":
		return refPlaceholder
	case parent == "build" && key == "fingerprint", parent == "baseline" && key == "id":
		return idPlaceholder
	case parent == "builder":
		switch key {
		case "name":
			return builderPlaceholder
		case "node":
			return nodePlaceholder
		case "driver":
			return driverPlaceholder
		case "buildkitVersion":
			return versionPlaceholder
		}
	}
	if nonce != "" {
		s = strings.ReplaceAll(s, nonce, noncePlaceholder)
	}
	return digest.ReplaceAllString(s, "sha256:<digest>")
}

// encodeValue writes v indented by two spaces per level.
func encodeValue(b *bytes.Buffer, v any, indent string) error {
	inner := indent + "  "
	switch x := v.(type) {
	case *object:
		if len(x.keys) == 0 {
			b.WriteString("{}")
			return nil
		}
		b.WriteString("{\n")
		for i, k := range x.keys {
			b.WriteString(inner)
			if err := encodeScalar(b, k); err != nil {
				return err
			}
			b.WriteString(": ")
			if err := encodeValue(b, x.vals[i], inner); err != nil {
				return err
			}
			if i < len(x.keys)-1 {
				b.WriteByte(',')
			}
			b.WriteByte('\n')
		}
		b.WriteString(indent + "}")
	case []any:
		if len(x) == 0 {
			b.WriteString("[]")
			return nil
		}
		b.WriteString("[\n")
		for i, e := range x {
			b.WriteString(inner)
			if err := encodeValue(b, e, inner); err != nil {
				return err
			}
			if i < len(x)-1 {
				b.WriteByte(',')
			}
			b.WriteByte('\n')
		}
		b.WriteString(indent + "]")
	default:
		return encodeScalar(b, v)
	}
	return nil
}

// encodeScalar writes a string, number, bool or null.
func encodeScalar(b *bytes.Buffer, v any) error {
	enc := json.NewEncoder(b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return err
	}
	b.Truncate(b.Len() - 1) // Encode appends a newline
	return nil
}
