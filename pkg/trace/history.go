package trace

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// provenancePrefix starts the attachment type of a SLSA provenance
// attachment, such as "https://slsa.dev/provenance/v1".
const provenancePrefix = "https://slsa.dev/provenance/"

// HistoryRecord is one BuildKit build history record, as printed by
// `docker buildx history inspect <ref> --format json` (buildx v0.21.0 and
// later).
//
// Build-arg values are kept unexported and in memory only (CLAUDE.md rule 8):
// BuildArgValues returns them for keyed digests and masking. String, GoString
// and Format omit them. The record's error message, logs and source excerpt
// are not decoded at all.
type HistoryRecord struct {
	Ref    string // the record id, without builder and node
	Name   string // buildx's display name, such as "app (deps)"
	Status string // as buildx prints it: "completed", "running", "failed" or "canceled"

	StartedAt, CompletedAt *time.Time

	Target        string
	Platform      string   // comma-separated, as normalized by buildx
	Dockerfile    string   // relative to the context when buildx knows the local paths
	LocalPath     string   // the context: relative to buildx's working directory, absolute, or a remote source
	NamedContexts []string // --build-context names, sorted; values are not kept
	CacheImports  []string // raw specs such as "type=registry,ref=…"; callers apply redact.ParseCacheRef

	Failed bool // the record carries an error ("failed" or "canceled")

	ProvenanceDigest, ProvenanceType string // the SLSA provenance attachment, if any

	NumCachedSteps, NumTotalSteps int

	args []secretArg
}

// secretArg is one build-arg of a record. Its value never leaves memory.
type secretArg struct{ name, value string }

// String returns the name only.
func (a secretArg) String() string { return a.name }

// GoString returns the name only.
func (a secretArg) GoString() string { return a.name }

// Format prints the name only, for every verb.
func (a secretArg) Format(f fmt.State, _ rune) { _, _ = fmt.Fprint(f, a.name) }

// BuildArgValues returns a copy of the record's build-arg values by name. The
// values must stay in memory: they feed keyed digests and the masker only.
func (h *HistoryRecord) BuildArgValues() map[string]string {
	m := make(map[string]string, len(h.args))
	for _, a := range h.args {
		m[a.name] = a.value
	}
	return m
}

// BuildArgNames returns the sorted build-arg names of the record.
func (h *HistoryRecord) BuildArgNames() []string {
	names := make([]string, 0, len(h.args))
	for _, a := range h.args {
		names = append(names, a.name)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// String prints the ref, status, target, platform and build-arg names; never
// build-arg values.
func (h HistoryRecord) String() string {
	return fmt.Sprintf("HistoryRecord{Ref: %s, Status: %s, Target: %s, Platform: %s, BuildArgs: [%s]}",
		h.Ref, h.Status, h.Target, h.Platform, strings.Join(h.BuildArgNames(), " "))
}

// GoString is String.
func (h HistoryRecord) GoString() string { return h.String() }

// Format prints String for every verb, so that %+v and %#v cannot reach the
// build-arg values.
func (h HistoryRecord) Format(f fmt.State, _ rune) { _, _ = fmt.Fprint(f, h.String()) }

// wireHistory is the part of buildx's inspect output that cacheblame reads.
type wireHistory struct {
	Name           string
	Ref            string
	Context        string
	Dockerfile     string
	Target         string
	Platform       []string
	NamedContexts  []wireKeyValue
	StartedAt      *time.Time
	CompletedAt    *time.Time
	Status         string
	Error          *struct{} // presence only: message, logs and sources stay undecoded
	NumTotalSteps  int
	NumCachedSteps int
	BuildArgs      []wireKeyValue
	Config         struct {
		RestRaw []wireKeyValue
	}
	Attachments []struct {
		Digest string
		Type   string
	}
}

type wireKeyValue struct {
	Name  string
	Value string
}

// wireCacheImport is one entry of the "cache-imports" frontend attribute.
type wireCacheImport struct {
	Type  string
	Attrs map[string]string
}

// DecodeHistory decodes the output of `docker buildx history inspect <ref>
// --format json`.
func DecodeHistory(b []byte) (*HistoryRecord, error) {
	var w wireHistory
	if err := json.Unmarshal(b, &w); err != nil {
		return nil, fmt.Errorf("decoding history record: %w", err)
	}
	if w.Ref == "" {
		return nil, errors.New("decoding history record: no ref")
	}
	h := &HistoryRecord{
		Ref: w.Ref, Name: w.Name, Status: w.Status,
		StartedAt: w.StartedAt, CompletedAt: w.CompletedAt,
		Target: w.Target, Platform: strings.Join(w.Platform, ","),
		Dockerfile: w.Dockerfile, LocalPath: w.Context,
		Failed:         w.Error != nil,
		NumCachedSteps: w.NumCachedSteps, NumTotalSteps: w.NumTotalSteps,
	}
	for _, c := range w.NamedContexts {
		h.NamedContexts = append(h.NamedContexts, c.Name)
	}
	slices.Sort(h.NamedContexts)
	for _, a := range w.BuildArgs {
		h.args = append(h.args, secretArg{name: a.Name, value: a.Value})
	}
	for _, kv := range w.Config.RestRaw {
		if kv.Name != "cache-imports" {
			continue
		}
		imports, err := decodeCacheImports(kv.Value)
		if err != nil {
			return nil, fmt.Errorf("decoding history record %s: %w", w.Ref, err)
		}
		h.CacheImports = imports
	}
	for _, a := range w.Attachments {
		if strings.HasPrefix(a.Type, provenancePrefix) {
			h.ProvenanceDigest, h.ProvenanceType = a.Digest, a.Type
			break
		}
	}
	return h, nil
}

// decodeCacheImports turns the "cache-imports" attribute (a JSON list of
// {Type, Attrs}) into buildx --cache-from specs: "type=<type>" first, then the
// attributes in name order, CSV-quoted where needed.
func decodeCacheImports(v string) ([]string, error) {
	var imports []wireCacheImport
	if err := json.Unmarshal([]byte(v), &imports); err != nil {
		return nil, fmt.Errorf("cache-imports: %w", err)
	}
	out := make([]string, 0, len(imports))
	for _, ci := range imports {
		fields := []string{"type=" + ci.Type}
		for _, k := range slices.Sorted(maps.Keys(ci.Attrs)) {
			fields = append(fields, k+"="+ci.Attrs[k])
		}
		var sb strings.Builder
		cw := csv.NewWriter(&sb)
		if err := cw.Write(fields); err != nil {
			return nil, err
		}
		cw.Flush()
		out = append(out, strings.TrimRight(sb.String(), "\r\n"))
	}
	return out, nil
}
