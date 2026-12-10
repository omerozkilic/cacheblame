// Package fakebuildx is a buildx.Runner for tests that replays recorded
// buildx output from a case directory instead of running docker.
//
// A case directory holds:
//
//	scenario.json         the builder and the exit code of each build
//	<b>.rawjson           the stderr of `docker buildx build --progress=rawjson`
//	<b>.meta.json         the metadata file buildx writes (absent for failed builds)
//	<b>.history.json      `docker buildx history inspect <ref> --format json`
//	<b>.provenance.json   `docker buildx history inspect attachment <ref> <digest>`
//	<b>.historylogs.rawjson  `docker buildx history logs <ref> --progress=rawjson`
//	historyls.json        `docker buildx history ls --format json`, newest first
//
// where <b> names a build ("b1", "b2", …). Each Stream call of a
// `buildx build` replays the next build of Runner.Builds.
package fakebuildx

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// DefaultVersion is the `docker buildx version` reply unless Version is set.
const DefaultVersion = "github.com/docker/buildx v0.39.0 360040a78d6113dc84e5d4dcdf0f438e1be7a41f\n"

// Scenario is the case directory's scenario.json.
type Scenario struct {
	Builder struct {
		Name            string `json:"name"`
		Node            string `json:"node"`
		Driver          string `json:"driver"`
		BuildKitVersion string `json:"buildkitVersion"`
	} `json:"builder"`
	Builds map[string]struct {
		ExitCode int `json:"exitCode"`
	} `json:"builds"`
}

// Call is one invocation the runner received.
type Call struct {
	Args []string
	Env  []string
}

// Runner replays a case directory. The zero value of every option field
// means "as recorded".
type Runner struct {
	// Dir is the case directory.
	Dir string
	// Builds are the builds that successive `buildx build` calls replay.
	Builds []string

	// Version replaces the `docker buildx version` reply; VersionErr makes
	// that call fail.
	Version    string
	VersionErr error
	// InspectErr makes `docker buildx inspect` fail with this error and
	// InspectOut replaces its stdout.
	InspectErr error
	InspectOut string
	// NoHistory makes every `docker buildx history` call fail.
	NoHistory bool
	// Evicted lists record ids BuildKit no longer holds: `history ls`
	// omits them and the other history commands answer "no record found".
	Evicted []string
	// ExitCode, when non-nil, replaces the scenario's exit code of every
	// build; NoVertex replays nothing (buildx failed before the build).
	ExitCode *int
	NoVertex bool
	// Stdout is written to the build's stdout (for `-o -`).
	Stdout []byte
	// StreamErr is returned by Stream after the replay, for example an
	// interrupt.
	StreamErr error
	// ExtraMeta is merged into the metadata file the build writes.
	ExtraMeta map[string]string
	// RefsDir, when set, is buildx's local state directory
	// ($DOCKER_CONFIG/buildx/refs): every build writes its ref file there,
	// as buildx does, with the record's start time as modification time.
	RefsDir string

	mu       sync.Mutex
	calls    []Call
	next     int
	scenario *Scenario
}

// New returns a runner for the case directory dir that replays builds in
// order.
func New(dir string, builds ...string) *Runner {
	return &Runner{Dir: dir, Builds: builds}
}

// Calls returns the invocations received so far.
func (r *Runner) Calls() []Call {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.calls)
}

// BuildCalls returns the argv of every `buildx build` invocation.
func (r *Runner) BuildCalls() [][]string {
	var out [][]string
	for _, c := range r.Calls() {
		if len(c.Args) >= 2 && c.Args[0] == "buildx" && c.Args[1] == "build" {
			out = append(out, c.Args)
		}
	}
	return out
}

func (r *Runner) record(args, env []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, Call{Args: slices.Clone(args), Env: slices.Clone(env)})
}

func (r *Runner) load() (*Scenario, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.scenario != nil {
		return r.scenario, nil
	}
	b, err := r.fixture("scenario.json")
	if err != nil {
		return nil, err
	}
	var s Scenario
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("fakebuildx: scenario.json: %w", err)
	}
	r.scenario = &s
	return &s, nil
}

// Output answers `buildx version`, `buildx inspect` and the `buildx history`
// commands.
func (r *Runner) Output(ctx context.Context, args []string) ([]byte, []byte, error) {
	r.record(args, nil)
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	pos := positionals(args)
	switch {
	case len(pos) >= 2 && pos[0] == "buildx" && pos[1] == "version":
		if r.VersionErr != nil {
			return nil, []byte(r.VersionErr.Error()), r.VersionErr
		}
		if r.Version != "" {
			return []byte(r.Version), nil, nil
		}
		return []byte(DefaultVersion), nil, nil
	case len(pos) >= 2 && pos[0] == "buildx" && pos[1] == "inspect":
		if r.InspectErr != nil {
			return []byte(r.InspectOut), nil, r.InspectErr
		}
		if r.InspectOut != "" {
			return []byte(r.InspectOut), nil, nil
		}
		s, err := r.load()
		if err != nil {
			return nil, nil, err
		}
		return []byte(inspectOutput(s)), nil, nil
	case len(pos) >= 3 && pos[0] == "buildx" && pos[1] == "history":
		if r.NoHistory {
			return nil, []byte("ERROR: history is not available"), errors.New("exit status 1")
		}
		return r.history(pos[2:])
	}
	return nil, []byte("unknown command"), fmt.Errorf("fakebuildx: unexpected command %q", pos)
}

// positionals drops flags and the values of --builder, --format,
// --progress, --platform and --type.
func positionals(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--builder" || a == "--format" || a == "--progress" || a == "--platform" || a == "--type":
			i++
		case strings.HasPrefix(a, "-"):
		default:
			out = append(out, a)
		}
	}
	return out
}

func inspectOutput(s *Scenario) string {
	b := s.Builder
	return fmt.Sprintf("Name:          %s\nDriver:        %s\n\nNodes:\nName:             %s\nEndpoint:         %s\nStatus:           running\nBuildKit version: %s\n",
		b.Name, b.Driver, b.Node, b.Node, b.BuildKitVersion)
}

func (r *Runner) history(pos []string) ([]byte, []byte, error) {
	notFound := func(ref string) ([]byte, []byte, error) {
		return nil, []byte("ERROR: no record found for ref " + ref), errors.New("exit status 1")
	}
	switch {
	case pos[0] == "ls":
		b, err := r.fixture("historyls.json")
		if err != nil {
			return nil, []byte("ERROR: no records"), errors.New("exit status 1")
		}
		return r.dropEvicted(b), nil, nil
	case pos[0] == "inspect" && len(pos) >= 3 && pos[1] == "attachment":
		b, ok := r.byRef(pos[2])
		if !ok {
			return notFound(pos[2])
		}
		out, err := r.fixture(b + ".provenance.json")
		if err != nil {
			return nil, []byte("ERROR: attachment not found"), errors.New("exit status 1")
		}
		return out, nil, nil
	case pos[0] == "inspect" && len(pos) >= 2:
		b, ok := r.byRef(pos[1])
		if !ok {
			return notFound(pos[1])
		}
		out, err := r.fixture(b + ".history.json")
		return out, nil, err
	case pos[0] == "logs" && len(pos) >= 2:
		// history logs writes the replay to stderr.
		b, ok := r.byRef(pos[1])
		if !ok {
			return notFound(pos[1])
		}
		out, err := r.fixture(b + ".historylogs.rawjson")
		return nil, out, err
	}
	return nil, []byte("unknown history command"), fmt.Errorf("fakebuildx: unexpected history command %q", pos)
}

// fixture reads a file of the case directory.
func (r *Runner) fixture(name string) ([]byte, error) {
	return os.ReadFile(filepath.Join(r.Dir, name)) //nolint:gosec // test fixtures named by the test
}

// record is the part of a history record the fake reads.
type record struct {
	Ref       string
	StartedAt time.Time
}

func (r *Runner) readRecord(b string) (record, bool) {
	data, err := r.fixture(b + ".history.json")
	if err != nil {
		return record{}, false
	}
	var rec record
	if json.Unmarshal(data, &rec) != nil || rec.Ref == "" {
		return record{}, false
	}
	return rec, true
}

// byRef finds the build whose history record has the id ref (the last
// segment of builder/node/id).
func (r *Runner) byRef(ref string) (string, bool) {
	if i := strings.LastIndex(ref, "/"); i >= 0 {
		ref = ref[i+1:]
	}
	if slices.Contains(r.Evicted, ref) {
		return "", false
	}
	matches, _ := filepath.Glob(filepath.Join(r.Dir, "*.history.json"))
	for _, m := range matches {
		b := strings.TrimSuffix(filepath.Base(m), ".history.json")
		if rec, ok := r.readRecord(b); ok && rec.Ref == ref {
			return b, true
		}
	}
	return "", false
}

// dropEvicted removes the lines of evicted records from a history list.
func (r *Runner) dropEvicted(list []byte) []byte {
	var out []byte
	for _, line := range bytes.SplitAfter(list, []byte("\n")) {
		evicted := slices.ContainsFunc(r.Evicted, func(id string) bool {
			return bytes.Contains(line, []byte("/"+id+`"`))
		})
		if !evicted {
			out = append(out, line...)
		}
	}
	return out
}

// Stream replays the next build: its rawjson lines go to stderrLine, its
// metadata file is written to the --metadata-file path of args, Stdout is
// copied to stdout, and the exit code is the scenario's.
func (r *Runner) Stream(ctx context.Context, args, env []string, stdout io.Writer, stderrLine func(line []byte)) (int, error) {
	r.record(args, env)
	if err := ctx.Err(); err != nil {
		return -1, err
	}
	s, err := r.load()
	if err != nil {
		return -1, err
	}
	r.mu.Lock()
	if r.next >= len(r.Builds) {
		r.mu.Unlock()
		return -1, errors.New("fakebuildx: no build left to replay")
	}
	b := r.Builds[r.next]
	r.next++
	r.mu.Unlock()

	code := s.Builds[b].ExitCode
	if r.ExitCode != nil {
		code = *r.ExitCode
	}
	if r.NoVertex {
		stderrLine([]byte("ERROR: failed to build: invalid argument"))
		return code, r.StreamErr
	}
	if len(r.Stdout) > 0 {
		if _, err := stdout.Write(r.Stdout); err != nil {
			return -1, err
		}
	}
	raw, err := r.fixture(b + ".rawjson")
	if err != nil {
		return -1, err
	}
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 0, 64*1024), 8<<20)
	for sc.Scan() {
		stderrLine(bytes.Clone(sc.Bytes()))
	}
	if err := sc.Err(); err != nil {
		return -1, err
	}
	if err := r.writeMeta(b, args); err != nil {
		return -1, err
	}
	if err := r.writeRef(s, b); err != nil {
		return -1, err
	}
	return code, r.StreamErr
}

// writeMeta writes <b>.meta.json, merged with ExtraMeta, to the
// --metadata-file of args. A build without a metadata file (a failed one)
// writes nothing.
func (r *Runner) writeMeta(b string, args []string) error {
	path := ""
	for i, a := range args {
		if a == "--metadata-file" && i+1 < len(args) {
			path = args[i+1]
		} else if v, ok := strings.CutPrefix(a, "--metadata-file="); ok {
			path = v
		}
	}
	data, err := r.fixture(b + ".meta.json")
	if errors.Is(err, os.ErrNotExist) || path == "" {
		return nil
	}
	if err != nil {
		return err
	}
	if len(r.ExtraMeta) > 0 {
		m := map[string]any{}
		if err := json.Unmarshal(data, &m); err != nil {
			return err
		}
		for _, k := range slices.Sorted(maps.Keys(r.ExtraMeta)) {
			m[k] = r.ExtraMeta[k]
		}
		if data, err = json.MarshalIndent(m, "", "  "); err != nil {
			return err
		}
	}
	return os.WriteFile(path, data, 0o600) //nolint:gosec // the metadata file the caller asked for
}

// writeRef writes the local ref file of build b, as buildx does.
func (r *Runner) writeRef(s *Scenario, b string) error {
	if r.RefsDir == "" {
		return nil
	}
	rec, ok := r.readRecord(b)
	if !ok {
		return nil
	}
	dir := filepath.Join(r.RefsDir, s.Builder.Name, s.Builder.Node)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	p := filepath.Join(dir, rec.Ref)
	if err := os.WriteFile(p, []byte(`{"LocalPath":"."}`), 0o600); err != nil {
		return err
	}
	return os.Chtimes(p, rec.StartedAt, rec.StartedAt)
}
