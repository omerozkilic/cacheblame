package render

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/omerozkilic/cacheblame/internal/testutil/golden"
	"github.com/omerozkilic/cacheblame/pkg/redact"
	"github.com/omerozkilic/cacheblame/pkg/trace"
)

// progressFixtures maps golden names to rawjson captures in pkg/trace.
var progressFixtures = map[string]string{
	"mstage-docker-b2":    "mstage-docker/b2.rawjson",
	"fail-docker":         "fail-docker/b1.rawjson",
	"cacheimport-missing": "cacheimport/docker-missing-local.rawjson",
}

// replay feeds every line of r through a parser into a Progress and returns
// what it wrote.
func replay(t *testing.T, lines [][]byte, m *redact.Masker, mode string) string {
	t.Helper()
	var buf bytes.Buffer
	p := NewProgress(&buf, m, mode)
	parser := trace.NewParser(trace.SourceRawJSON)
	for _, l := range lines {
		p.Handle(parser.Line(l))
	}
	p.Close()
	return buf.String()
}

func fixtureLines(t *testing.T, rel string) [][]byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "trace", "testdata", filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	var lines [][]byte
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		lines = append(lines, append([]byte(nil), sc.Bytes()...))
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return lines
}

func TestProgressGolden(t *testing.T) {
	for name, rel := range progressFixtures {
		t.Run(name, func(t *testing.T) {
			got := replay(t, fixtureLines(t, rel), redact.NewMasker([]string{"synthetic-1"}), "plain")
			golden.Assert(t, filepath.Join("testdata", "progress", name+".golden"), []byte(got))
		})
	}
}

// argLines is a synthetic stream whose vertex name, log line, error and
// warning carry build-arg values.
func argLines() [][]byte {
	logData := base64.StdEncoding.EncodeToString([]byte("value is synthetic-default\n"))
	return [][]byte{
		[]byte(`{"vertexes":[{"digest":"sha256:01","name":"[2/2] RUN echo synthetic-1","started":"2026-12-08T10:00:00Z"}]}`),
		[]byte(`{"logs":[{"vertex":"sha256:01","stream":1,"data":"` + logData + `","timestamp":"2026-12-08T10:00:00.5Z"}]}`),
		[]byte(`{"vertexes":[{"digest":"sha256:01","name":"[2/2] RUN echo synthetic-1","started":"2026-12-08T10:00:00Z","completed":"2026-12-08T10:00:01Z","error":"process \"echo synthetic-default\" failed"}]}`),
		[]byte(`ERROR: failed to solve: echo synthetic-1`),
	}
}

func TestProgressRedactsArgValues(t *testing.T) {
	masked := replay(t, argLines(), redact.NewMasker([]string{"synthetic-1", "synthetic-default"}), "plain")
	for _, v := range []string{"synthetic-1", "synthetic-default"} {
		if strings.Contains(masked, v) {
			t.Errorf("masked output contains %q:\n%s", v, masked)
		}
	}
	if !strings.Contains(masked, redact.Mask) {
		t.Errorf("masked output has no %q:\n%s", redact.Mask, masked)
	}
	plain := replay(t, argLines(), nil, "plain")
	for _, v := range []string{"synthetic-1", "synthetic-default"} {
		if !strings.Contains(plain, v) {
			t.Errorf("output without masker lacks %q:\n%s", v, plain)
		}
	}
}

func TestProgressCopiesWarningsVerbatim(t *testing.T) {
	got := replay(t, fixtureLines(t, "fail-docker/b1.rawjson"), redact.NewMasker([]string{"synthetic-1"}), "plain")
	for _, want := range []string{
		"\n   6 | >>> RUN echo failing && exit 3\n",
		"\n--------------------\n",
		"\n#6 CANCELED\n",
		"\nERROR: failed to build: failed to solve: process \"/bin/sh -c echo failing && exit 3\" did not complete successfully: exit code: 3\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q:\n%s", want, got)
		}
	}
}

func TestProgressQuietAndNone(t *testing.T) {
	for _, mode := range []string{"quiet", "none"} {
		if got := replay(t, fixtureLines(t, "fail-docker/b1.rawjson"), nil, mode); got != "" {
			t.Errorf("mode %s wrote %q", mode, got)
		}
	}
}

func TestProgressMasksCredentialsAlways(t *testing.T) {
	token := "ghp_" + strings.Repeat("A1b2", 9)
	logData := base64.StdEncoding.EncodeToString([]byte("token " + token + "\n"))
	lines := [][]byte{
		[]byte(`{"vertexes":[{"digest":"sha256:01","name":"[1/1] RUN fetch","started":"2026-12-08T10:00:00Z"}]}`),
		[]byte(`{"logs":[{"vertex":"sha256:01","stream":1,"data":"` + logData + `","timestamp":"2026-12-08T10:00:00.25Z"}]}`),
	}
	got := replay(t, lines, nil, "plain")
	if strings.Contains(got, token) {
		t.Errorf("credential printed:\n%s", got)
	}
	if !strings.Contains(got, "#1 0.250 token ") {
		t.Errorf("log line missing:\n%s", got)
	}
}

func TestProgressFlushesPartialLogLinesOnClose(t *testing.T) {
	logData := base64.StdEncoding.EncodeToString([]byte("no newline"))
	lines := [][]byte{
		[]byte(`{"vertexes":[{"digest":"sha256:01","name":"[1/1] RUN printf","started":"2026-12-08T10:00:00Z"}]}`),
		[]byte(`{"logs":[{"vertex":"sha256:01","stream":1,"data":"` + logData + `","timestamp":"2026-12-08T10:00:01Z"}]}`),
	}
	got := replay(t, lines, nil, "plain")
	want := "#1 [1/1] RUN printf\n#1 1.000 no newline\n"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestProgressMasksPrivateKeyBodyAcrossLogLines(t *testing.T) {
	key := "-----BEGIN RSA PRIVATE KEY-----\nMIIBOgIBAAJBAKsyntheticbody\nc2ludGhldGljYm9keQ==\n-----END RSA PRIVATE KEY-----\nafter\n"
	logData := base64.StdEncoding.EncodeToString([]byte(key))
	lines := [][]byte{
		[]byte(`{"vertexes":[{"digest":"sha256:01","name":"[1/1] RUN cat key","started":"2026-12-08T10:00:00Z"}]}`),
		[]byte(`{"logs":[{"vertex":"sha256:01","stream":1,"data":"` + logData + `","timestamp":"2026-12-08T10:00:00Z"}]}`),
	}
	got := replay(t, lines, nil, "plain")
	for _, secret := range []string{"MIIBOgIBAAJBAKsyntheticbody", "c2ludGhldGljYm9keQ==", "BEGIN RSA"} {
		if strings.Contains(got, secret) {
			t.Errorf("output contains %q:\n%s", secret, got)
		}
	}
	if !strings.Contains(got, "#1 0.000 after\n") {
		t.Errorf("line after the key missing:\n%s", got)
	}
}

// TestProgressWaitsForStart checks that a vertex BuildKit announces before it
// runs is printed, and numbered, only once it starts, as buildx does.
func TestProgressWaitsForStart(t *testing.T) {
	lines := [][]byte{
		[]byte(`{"vertexes":[{"digest":"sha256:01","name":"[1/2] FROM base"},{"digest":"sha256:02","name":"[2/2] RUN later","inputs":["sha256:01"]}]}`),
		[]byte(`{"vertexes":[{"digest":"sha256:01","name":"[1/2] FROM base","started":"2026-12-08T10:00:00Z","completed":"2026-12-08T10:00:01Z","cached":true}]}`),
		[]byte(`{"vertexes":[{"digest":"sha256:02","name":"[2/2] RUN later","inputs":["sha256:01"],"started":"2026-12-08T10:00:01Z"}]}`),
	}
	got := replay(t, lines, nil, "plain")
	first, later := strings.Index(got, "#1 [1/2] FROM base"), strings.Index(got, "#2 [2/2] RUN later")
	if first < 0 || later < 0 {
		t.Fatalf("headers missing:\n%s", got)
	}
	if cached := strings.Index(got, "#1 CACHED"); cached < 0 || cached > later {
		t.Errorf("RUN header printed before it started:\n%s", got)
	}
}
