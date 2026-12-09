package render

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/omerozkilic/cacheblame/pkg/codes"
	"github.com/omerozkilic/cacheblame/pkg/report"
)

// SARIF constants (design §4.3).
const (
	sarifSchema      = "https://json.schemastore.org/sarif-2.1.0.json"
	sarifVersion     = "2.1.0"
	sarifToolURI     = "https://github.com/omerozkilic/cacheblame"
	sarifURIBase     = "%SRCROOT%"
	sarifFingerprint = "cacheblameFingerprint/v1"
)

var semverPrefix = regexp.MustCompile(`^v?[0-9]+\.[0-9]+\.[0-9]+`)

// The SARIF 2.1.0 subset cacheblame emits. Hand-written on purpose (ADR-0013).
type (
	sarifLog struct {
		Schema  string     `json:"$schema"`
		Version string     `json:"version"`
		Runs    []sarifRun `json:"runs"`
	}
	sarifRun struct {
		Tool              sarifTool         `json:"tool"`
		AutomationDetails sarifAutomation   `json:"automationDetails"`
		Invocations       []sarifInvocation `json:"invocations"`
		Results           []sarifResult     `json:"results"`
	}
	sarifTool struct {
		Driver sarifDriver `json:"driver"`
	}
	sarifDriver struct {
		Name            string      `json:"name"`
		SemanticVersion string      `json:"semanticVersion,omitempty"`
		InformationURI  string      `json:"informationUri"`
		Rules           []sarifRule `json:"rules"`
	}
	sarifRule struct {
		ID                   string             `json:"id"`
		Name                 string             `json:"name"`
		ShortDescription     sarifText          `json:"shortDescription"`
		FullDescription      sarifText          `json:"fullDescription"`
		Help                 sarifHelp          `json:"help"`
		HelpURI              string             `json:"helpUri"`
		DefaultConfiguration sarifConfiguration `json:"defaultConfiguration"`
		Properties           sarifRuleProps     `json:"properties"`
	}
	sarifText struct {
		Text string `json:"text"`
	}
	sarifHelp struct {
		Text     string `json:"text"`
		Markdown string `json:"markdown"`
	}
	sarifConfiguration struct {
		Level string `json:"level"`
	}
	sarifRuleProps struct {
		Tags            []string `json:"tags"`
		Precision       string   `json:"precision"`
		ProblemSeverity string   `json:"problem.severity"`
	}
	sarifAutomation struct {
		ID string `json:"id"`
	}
	sarifInvocation struct {
		ExecutionSuccessful        bool                `json:"executionSuccessful"`
		ToolExecutionNotifications []sarifNotification `json:"toolExecutionNotifications,omitempty"`
	}
	sarifNotification struct {
		Level      string         `json:"level"`
		Message    sarifText      `json:"message"`
		Descriptor sarifReference `json:"descriptor"`
	}
	sarifReference struct {
		ID string `json:"id"`
	}
	sarifResult struct {
		RuleID              string            `json:"ruleId"`
		RuleIndex           int               `json:"ruleIndex"`
		Level               string            `json:"level"`
		Message             sarifText         `json:"message"`
		Locations           []sarifLocation   `json:"locations"`
		RelatedLocations    []sarifLocation   `json:"relatedLocations,omitempty"`
		PartialFingerprints map[string]string `json:"partialFingerprints"`
	}
	sarifLocation struct {
		ID               int                   `json:"id,omitempty"`
		PhysicalLocation sarifPhysicalLocation `json:"physicalLocation"`
		Message          *sarifText            `json:"message,omitempty"`
	}
	sarifPhysicalLocation struct {
		ArtifactLocation sarifArtifactLocation `json:"artifactLocation"`
		Region           sarifRegion           `json:"region"`
	}
	sarifArtifactLocation struct {
		URI       string `json:"uri"`
		URIBaseID string `json:"uriBaseId"`
	}
	sarifRegion struct {
		StartLine   int `json:"startLine"`
		StartColumn int `json:"startColumn"`
		EndLine     int `json:"endLine"`
		EndColumn   int `json:"endColumn,omitempty"`
	}
)

// SARIF writes r as a SARIF 2.1.0 log with exactly one run. Every code that
// lint can emit (codes.Static) becomes a rule, so registering build-only codes
// does not change lint output. opt.SourceLines supplies the source text used
// for the end column of regions; regions in files missing from it have no end
// column. A finding whose code is not a rule is an error.
func SARIF(w io.Writer, r *report.Report, opt Options) error {
	all := codes.Static()
	ruleIndex := make(map[string]int, len(all))
	rules := make([]sarifRule, len(all))
	for i, c := range all {
		ruleIndex[c.ID] = i
		rules[i] = sarifRuleFor(c)
	}

	results := make([]sarifResult, 0, len(r.Findings))
	seen := map[string]int{}
	for _, f := range r.Findings {
		idx, ok := ruleIndex[f.Code]
		if !ok {
			return fmt.Errorf("render SARIF: finding has code %q, which lint does not emit", f.Code)
		}
		fp, err := fingerprint(f, seen)
		if err != nil {
			return err
		}
		msg := sentence(f.Summary)
		if f.Fix != nil {
			msg += " Fix: " + sentence(f.Fix.Description)
		}
		res := sarifResult{
			RuleID:              f.Code,
			RuleIndex:           idx,
			Level:               string(f.Severity),
			Message:             sarifText{Text: msg},
			Locations:           []sarifLocation{{PhysicalLocation: physicalLocation(f.Location, opt)}},
			PartialFingerprints: map[string]string{sarifFingerprint: fp},
		}
		for i, rel := range f.Related {
			res.RelatedLocations = append(res.RelatedLocations, sarifLocation{
				ID:               i + 1,
				PhysicalLocation: physicalLocation(rel, opt),
				Message:          &sarifText{Text: rel.Role},
			})
		}
		results = append(results, res)
	}

	inv := sarifInvocation{ExecutionSuccessful: true}
	for _, n := range r.Notices {
		inv.ToolExecutionNotifications = append(inv.ToolExecutionNotifications, sarifNotification{
			Level:      "note",
			Message:    sarifText{Text: n.Message},
			Descriptor: sarifReference{ID: n.Kind},
		})
	}

	driver := sarifDriver{Name: "cacheblame", InformationURI: sarifToolURI, Rules: rules}
	if semverPrefix.MatchString(r.Tool.Version) {
		driver.SemanticVersion = strings.TrimPrefix(r.Tool.Version, "v")
	}

	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(sarifLog{
		Schema:  sarifSchema,
		Version: sarifVersion,
		Runs: []sarifRun{{
			Tool:              sarifTool{Driver: driver},
			AutomationDetails: sarifAutomation{ID: "cacheblame/" + r.Command + "/" + r.Inputs.Dockerfile + "/"},
			Invocations:       []sarifInvocation{inv},
			Results:           results,
		}},
	})
}

func sarifRuleFor(c codes.Code) sarifRule {
	help := c.Full + " " + c.FixGuidance
	return sarifRule{
		ID:               c.ID,
		Name:             c.Name,
		ShortDescription: sarifText{Text: c.Short},
		FullDescription:  sarifText{Text: c.Full},
		Help: sarifHelp{
			Text:     help,
			Markdown: markdownEscaper.Replace(help) + "\n\n[Documentation](" + c.DocsURL() + ")",
		},
		HelpURI:              c.DocsURL(),
		DefaultConfiguration: sarifConfiguration{Level: c.DefaultSeverity},
		Properties: sarifRuleProps{
			Tags:            []string{"cache", "dockerfile", "cacheblame/lint"},
			Precision:       "medium",
			ProblemSeverity: c.DefaultSeverity,
		},
	}
}

// markdownEscaper backslash-escapes characters that Markdown treats as
// markup, so that texts such as <Dockerfile>.dockerignore or
// image:tag@sha256:<digest> are not swallowed as HTML tags.
var markdownEscaper = strings.NewReplacer(
	`\`, `\\`, "`", "\\`", `*`, `\*`, `_`, `\_`, `<`, `\<`, `>`, `\>`, `[`, `\[`, `]`, `\]`,
)

func physicalLocation(l report.Location, opt Options) sarifPhysicalLocation {
	end := max(l.EndLine, l.Line)
	region := sarifRegion{StartLine: l.Line, StartColumn: 1, EndLine: end}
	if lines, ok := opt.SourceLines[l.File]; ok && end >= 1 && end <= len(lines) {
		// SARIF's default columnKind is utf16CodeUnits.
		region.EndColumn = len(utf16.Encode([]rune(lines[end-1]))) + 1
	}
	return sarifPhysicalLocation{
		ArtifactLocation: sarifArtifactLocation{URI: l.File, URIBaseID: sarifURIBase},
		Region:           region,
	}
}

// fingerprint returns the line-shift tolerant fingerprint of f (D18): the hex
// SHA-256 of code, file, compact evidence JSON and occurrence, separated by
// NUL bytes. The occurrence counts earlier findings with the same code, file
// and evidence; seen holds those counts and is updated.
func fingerprint(f report.Finding, seen map[string]int) (string, error) {
	var evidence bytes.Buffer
	if len(f.Evidence) > 0 {
		if err := json.Compact(&evidence, f.Evidence); err != nil {
			return "", fmt.Errorf("render SARIF: evidence of %s: %w", f.Code, err)
		}
	}
	key := f.Code + "\x00" + f.Location.File + "\x00" + evidence.String()
	occurrence := seen[key]
	seen[key]++
	sum := sha256.Sum256([]byte(key + "\x00" + strconv.Itoa(occurrence)))
	return hex.EncodeToString(sum[:]), nil
}

// sentence ends s with a full stop unless it already ends with terminal
// punctuation, so that the summary and the fix read as sentences.
func sentence(s string) string {
	if s == "" || strings.HasSuffix(s, ".") || strings.HasSuffix(s, "!") || strings.HasSuffix(s, "?") {
		return s
	}
	return s + "."
}
