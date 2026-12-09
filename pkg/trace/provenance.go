package trace

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/omerozkilic/cacheblame/pkg/dockerfile"
)

// Provenance is what cacheblame reads from a build's SLSA provenance
// attachment (`docker buildx history inspect attachment <ref> <digest>`).
// BuildKit records mode=max provenance in its history for every build
// (design §1), in the SLSA v1 shape from BuildKit v0.28 and v0.2 before.
//
// Build-arg values in the provenance are not decoded. DockerfileBytes stays in
// memory: String, GoString and Format print counts only.
type Provenance struct {
	Frontend        string                        // "dockerfile.v0" or "gateway.v0"
	DigestMapping   map[string]string             // vertex digest → "stepN" (LLB index)
	StepLocations   map[string][]dockerfile.Range // "stepN" → source line ranges in the Dockerfile
	DockerfileBytes []byte                        // in memory only (explain parses the exact Dockerfile)
	Materials       map[string]string             // base image ref → digest
}

// String prints the frontend and counts only.
func (p Provenance) String() string {
	return fmt.Sprintf("Provenance{Frontend: %s, DigestMapping: %d, StepLocations: %d, Dockerfile: %d bytes, Materials: %d}",
		p.Frontend, len(p.DigestMapping), len(p.StepLocations), len(p.DockerfileBytes), len(p.Materials))
}

// GoString is String.
func (p Provenance) GoString() string { return p.String() }

// Format prints String for every verb.
func (p Provenance) Format(f fmt.State, _ rune) { _, _ = fmt.Fprint(f, p.String()) }

// buildkitMetadataKey holds BuildKit's metadata in SLSA v0.2 provenance.
const buildkitMetadataKey = "https://mobyproject.org/buildkit@v1#metadata"

type wireProvenance struct {
	// in-toto statement wrapper, when present
	Predicate json.RawMessage `json:"predicate"`

	// SLSA v1
	BuildDefinition *struct {
		ExternalParameters struct {
			Request struct {
				Frontend string `json:"frontend"`
			} `json:"request"`
		} `json:"externalParameters"`
		InternalParameters struct {
			BuildConfig wireBuildConfig `json:"buildConfig"`
		} `json:"internalParameters"`
		ResolvedDependencies []wireMaterial `json:"resolvedDependencies"`
	} `json:"buildDefinition"`
	RunDetails struct {
		Metadata struct {
			BuildKit wireBuildKitMetadata `json:"buildkit_metadata"`
		} `json:"metadata"`
	} `json:"runDetails"`

	// SLSA v0.2
	Invocation *struct {
		Parameters struct {
			Frontend string `json:"frontend"`
		} `json:"parameters"`
	} `json:"invocation"`
	BuildConfig *wireBuildConfig           `json:"buildConfig"`
	Materials   []wireMaterial             `json:"materials"`
	Metadata    map[string]json.RawMessage `json:"metadata"`
}

type wireBuildConfig struct {
	DigestMapping map[string]string `json:"digestMapping"`
}

type wireMaterial struct {
	URI    string            `json:"uri"`
	Digest map[string]string `json:"digest"`
}

type wireBuildKitMetadata struct {
	Source struct {
		Locations map[string]struct {
			Locations []struct {
				SourceIndex int `json:"sourceIndex"`
				Ranges      []struct {
					Start struct {
						Line int `json:"line"`
					} `json:"start"`
					End struct {
						Line int `json:"line"`
					} `json:"end"`
				} `json:"ranges"`
			} `json:"locations"`
		} `json:"locations"`
		Infos []struct {
			Filename string `json:"filename"`
			Language string `json:"language"`
			Data     []byte `json:"data"`
		} `json:"infos"`
	} `json:"source"`
}

// DecodeProvenance decodes a SLSA v1 or v0.2 provenance predicate written by
// BuildKit, bare (as `history inspect attachment` prints it) or wrapped in an
// in-toto statement.
func DecodeProvenance(b []byte) (*Provenance, error) {
	var w wireProvenance
	if err := json.Unmarshal(b, &w); err != nil {
		return nil, fmt.Errorf("decoding provenance: %w", err)
	}
	if len(w.Predicate) > 0 && !bytes.Equal(w.Predicate, []byte("null")) {
		return DecodeProvenance(w.Predicate)
	}

	var (
		frontend  string
		mapping   map[string]string
		materials []wireMaterial
		meta      wireBuildKitMetadata
	)
	switch {
	case w.BuildDefinition != nil:
		bd := w.BuildDefinition
		frontend = bd.ExternalParameters.Request.Frontend
		mapping = bd.InternalParameters.BuildConfig.DigestMapping
		materials = bd.ResolvedDependencies
		meta = w.RunDetails.Metadata.BuildKit
	case w.Invocation != nil || w.BuildConfig != nil:
		if w.Invocation != nil {
			frontend = w.Invocation.Parameters.Frontend
		}
		if w.BuildConfig != nil {
			mapping = w.BuildConfig.DigestMapping
		}
		materials = w.Materials
		if raw, ok := w.Metadata[buildkitMetadataKey]; ok {
			if err := json.Unmarshal(raw, &meta); err != nil {
				return nil, fmt.Errorf("decoding provenance metadata: %w", err)
			}
		}
	default:
		return nil, errors.New("decoding provenance: not a SLSA v1 or v0.2 predicate")
	}

	p := &Provenance{
		Frontend:      frontend,
		DigestMapping: map[string]string{},
		StepLocations: map[string][]dockerfile.Range{},
		Materials:     map[string]string{},
	}
	for d, step := range mapping {
		p.DigestMapping[d] = step
	}

	// The Dockerfile is the first source of language "Dockerfile" (else the
	// first source); only locations in it are kept.
	src := -1
	for i, info := range meta.Source.Infos {
		if info.Language == "Dockerfile" {
			src = i
			break
		}
	}
	if src < 0 && len(meta.Source.Infos) > 0 {
		src = 0
	}
	if src >= 0 {
		p.DockerfileBytes = meta.Source.Infos[src].Data
	}
	for step, l := range meta.Source.Locations {
		var ranges []dockerfile.Range
		for _, loc := range l.Locations {
			if loc.SourceIndex != src {
				continue
			}
			for _, r := range loc.Ranges {
				ranges = append(ranges, dockerfile.Range{StartLine: r.Start.Line, EndLine: max(r.End.Line, r.Start.Line)})
			}
		}
		if len(ranges) > 0 {
			p.StepLocations[step] = ranges
		}
	}

	for _, m := range materials {
		ref, ok := dockerRefFromPURL(m.URI)
		if !ok || m.Digest["sha256"] == "" {
			continue
		}
		p.Materials[ref] = "sha256:" + m.Digest["sha256"]
	}
	return p, nil
}

// dockerRefFromPURL turns a package URL such as
// "pkg:docker/localhost%3A5000/app@1.0?platform=linux%2Famd64" into an image
// reference ("localhost:5000/app:1.0"). Other package types are not images.
func dockerRefFromPURL(purl string) (string, bool) {
	rest, ok := strings.CutPrefix(purl, "pkg:docker/")
	if !ok {
		return "", false
	}
	if i := strings.IndexAny(rest, "?#"); i >= 0 {
		rest = rest[:i]
	}
	name, version, hasVersion := strings.Cut(rest, "@")
	name, err := url.PathUnescape(name)
	if err != nil || name == "" {
		return "", false
	}
	if !hasVersion {
		return name, true
	}
	version, err = url.PathUnescape(version)
	if err != nil || version == "" {
		return name, true
	}
	if strings.Contains(version, ":") {
		return name + "@" + version, true
	}
	return name + ":" + version, true
}
