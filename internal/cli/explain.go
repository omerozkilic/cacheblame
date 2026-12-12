package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/omerozkilic/cacheblame/internal/buildinfo"
	"github.com/omerozkilic/cacheblame/internal/buildxexec"
	"github.com/omerozkilic/cacheblame/pkg/buildcontext"
	"github.com/omerozkilic/cacheblame/pkg/buildx"
	"github.com/omerozkilic/cacheblame/pkg/dockerfile"
	"github.com/omerozkilic/cacheblame/pkg/fingerprint"
	"github.com/omerozkilic/cacheblame/pkg/policy"
	"github.com/omerozkilic/cacheblame/pkg/redact"
	"github.com/omerozkilic/cacheblame/pkg/report"
	"github.com/omerozkilic/cacheblame/pkg/store"
	"github.com/omerozkilic/cacheblame/pkg/trace"
)

const explainLong = `Explain reads a build that already ran from BuildKit's build history and
explains its cache misses: the first step that missed, why, which steps re-ran
because of it and the time they took. The build command stays unchanged.

The build is REF: a record id, <builder>/<node>/<id> or ^N (the N-th newest
record, ^0 being the newest), as "docker buildx history ls" lists them. The
default is the newest record whose context is the current directory (or
CONTEXT). Target, platform, build args and the Dockerfile come from the record;
the context is read from the working tree: CONTEXT, else the record's context
directory if it exists, else ".". When cacheblame recorded the build (it ran
through "cacheblame build" or was explained before), that record is used
instead of the working tree.

BuildKit keeps a builder's newest 50 records and every record younger than 48
hours. Needs docker buildx v0.21.0 or later.

Exit status: 0 when nothing violates --fail-on, 1 on errors (including a
missing or too old docker buildx and a build record that is neither in the
history nor stored), 2 when a finding or cause violates --fail-on, 3 when only
"unknown" matched a CB900 cause, 4 when the build failed.`

// Limits of the default ref lookup and the retention rule it explains.
const (
	// maxRefCandidates bounds the history records inspected to find the
	// newest build of a directory.
	maxRefCandidates = 20
	retentionRule    = "BuildKit keeps a builder's newest 50 build records and every record younger than 48 hours"
)

// explainOptions are the parsed arguments of explain.
type explainOptions struct {
	format  string
	ref     string
	file    string
	context string // "" when not given
	flags   sharedFlags
}

func newExplainCmd(info buildinfo.Info, d *deps) *cobra.Command {
	var opt explainOptions
	cmd := &cobra.Command{
		Use:   "explain [--ref REF] [-f FILE] [CONTEXT]",
		Short: "Explain the cache misses of a build that already ran",
		Long:  explainLong,
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dd := d
			if dd == nil {
				dd = productionDeps(cmd.ErrOrStderr())
			}
			opt.format = formatFlag(cmd)
			if len(args) == 1 {
				opt.context = args[0]
			}
			return runExplain(cmd.Context(), info, opt, cmd.OutOrStdout(), dd)
		},
	}
	f := cmd.Flags()
	f.StringVar(&opt.ref, "ref", "", "the build record: <id>, <builder>/<node>/<id> or ^N (default: the newest build of the context directory)")
	f.StringVarP(&opt.file, "file", "f", "", "the Dockerfile, when the record's is not at its recorded path (default: the record's)")
	addStoreFlags(cmd, &opt.flags)
	return cmd
}

// runExplain implements "cacheblame explain" (design §7.5).
func runExplain(ctx context.Context, info buildinfo.Info, opt explainOptions, stdout io.Writer, d *deps) error {
	if err := checkFormat("explain", opt.format, buildFormats...); err != nil {
		return err
	}
	pol, err := policy.Parse(opt.flags.failOn)
	if err != nil {
		return err
	}
	price, err := parsePricer(opt.flags)
	if err != nil {
		return err
	}
	if err := checkRedact(opt.flags.redact); err != nil {
		return err
	}
	loc, err := storeLocation(opt.flags.store, d.getenv)
	if err != nil {
		return err
	}
	ref, err := parseHistoryRef(opt.ref)
	if err != nil {
		return err
	}

	runner, err := d.newRunner()
	if err != nil {
		return err
	}
	if err := checkBuildxVersion(ctx, runner, buildx.MinExplain, "explain"); err != nil {
		var old *buildxTooOldError
		if errors.As(err, &old) {
			return fmt.Errorf("%w (it reads the build history); run the build with cacheblame build instead, which needs docker buildx %s",
				err, buildx.MinBuild)
		}
		return err
	}
	bi, err := buildxexec.Inspect(ctx, runner, ref.builder)
	if err != nil {
		return err
	}

	x := &explainRun{info: info, opt: opt, d: d, runner: runner, ref: ref, builder: bi}
	if err := x.resolve(ctx); err != nil {
		return err
	}
	r, err := x.report(ctx, loc)
	if err != nil {
		return err
	}
	redacted := redactMode(opt.flags.redact, d.getenv, d.isTTY)
	price.apply(r)
	if err := writeReport(stdout, r, opt.format, d.getenv, x.project, redacted); err != nil {
		return err
	}
	return exitFor(r, pol)
}

// historyRef is a parsed --ref.
type historyRef struct {
	builder, node, id string // builder and node are "" for a bare id
	nth               int    // ^N; -1 otherwise
	latest            bool   // no --ref: the newest build of the context
}

// historyIDRE matches the record ids BuildKit generates.
var historyIDRE = regexp.MustCompile(`^[a-z0-9]+$`)

// parseHistoryRef parses --ref: "", <id>, <builder>/<node>/<id> or ^N.
func parseHistoryRef(s string) (historyRef, error) {
	ref := historyRef{nth: -1}
	switch {
	case s == "":
		ref.latest = true
		return ref, nil
	case strings.HasPrefix(s, "^"):
		n, err := strconv.Atoi(s[1:])
		if err != nil || n < 0 {
			return ref, fmt.Errorf("invalid --ref %q: ^N needs a number N of 0 or more", s)
		}
		ref.nth = n
		return ref, nil
	}
	parts := strings.Split(s, "/")
	switch len(parts) {
	case 1:
		ref.id = parts[0]
	case 3:
		ref.builder, ref.node, ref.id = parts[0], parts[1], parts[2]
		if ref.builder == "" || ref.node == "" {
			return ref, fmt.Errorf("invalid --ref %q: want <id>, <builder>/<node>/<id> or ^N", s)
		}
	default:
		return ref, fmt.Errorf("invalid --ref %q: want <id>, <builder>/<node>/<id> or ^N", s)
	}
	if !historyIDRE.MatchString(ref.id) {
		return ref, fmt.Errorf("invalid --ref %q: a build record id has lower-case letters and digits only", s)
	}
	return ref, nil
}

// explainRun is the state of one explain.
type explainRun struct {
	info    buildinfo.Info
	opt     explainOptions
	d       *deps
	runner  buildx.Runner
	ref     historyRef
	builder buildx.BuilderInfo

	rec        *trace.HistoryRecord // nil when the history does not hold the record
	inspectErr string               // buildx's first error line when it does not
	project    *project             // the project explained, once known
}

// fullRef is the record's <builder>/<node>/<id>.
func (x *explainRun) fullRef() string {
	return x.ref.builder + "/" + x.ref.node + "/" + x.ref.id
}

// resolve finds the record --ref names and reads it from the history.
func (x *explainRun) resolve(ctx context.Context) error {
	if x.ref.builder == "" {
		x.ref.builder, x.ref.node = x.builder.Name, x.builder.Node
	}
	switch {
	case x.ref.latest:
		return x.newestForContext(ctx)
	case x.ref.nth >= 0:
		entries, err := x.list(ctx)
		if err != nil {
			return err
		}
		if x.ref.nth >= len(entries) {
			return fmt.Errorf("--ref ^%d: the build history of builder %q holds %d record(s)", x.ref.nth, x.builder.Name, len(entries))
		}
		e := entries[x.ref.nth]
		x.ref.builder, x.ref.node, x.ref.id = e.Builder, e.Node, e.ID
	}
	rec, stderr, err := x.inspect(ctx, x.ref.builder, x.ref.id)
	if err != nil {
		x.inspectErr = firstLine(stderr)
		return nil
	}
	x.rec = rec
	return nil
}

// list returns the builder's history records, newest first.
func (x *explainRun) list(ctx context.Context) ([]trace.HistoryEntry, error) {
	out, stderr, err := x.runner.Output(ctx, []string{"buildx", "history", "ls", "--builder", x.builder.Name, "--format", "json"})
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("cannot list the build history of builder %q: %s", x.builder.Name, orUnknown(firstLine(stderr)))
	}
	return trace.DecodeHistoryList(out)
}

// inspect reads one history record.
func (x *explainRun) inspect(ctx context.Context, builder, id string) (*trace.HistoryRecord, []byte, error) {
	out, stderr, err := x.runner.Output(ctx, []string{"buildx", "history", "inspect", "--builder", builder, id, "--format", "json"})
	if err != nil {
		return nil, stderr, err
	}
	rec, err := trace.DecodeHistory(out)
	return rec, nil, err
}

// newestForContext picks the newest record whose context is the explained
// directory: CONTEXT, else the current directory.
func (x *explainRun) newestForContext(ctx context.Context) error {
	dir := x.opt.context
	if dir == "" {
		dir = "."
	}
	want, err := comparablePath(dir)
	if err != nil {
		return fmt.Errorf("cannot resolve the build context %q: %w", dir, pathlessError(err))
	}
	entries, err := x.list(ctx)
	if err != nil {
		return err
	}
	inspected := 0
	for _, e := range entries {
		if e.Status == "Running" || e.Builder != x.builder.Name {
			continue
		}
		if inspected == maxRefCandidates {
			break
		}
		inspected++
		rec, _, err := x.inspect(ctx, e.Builder, e.ID)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			continue
		}
		if got, ok := localContext(rec.LocalPath); ok && got == want {
			x.ref.builder, x.ref.node, x.ref.id = e.Builder, e.Node, e.ID
			x.rec = rec
			return nil
		}
	}
	return fmt.Errorf("none of the newest %d finished build records of builder %q has %q as its context; "+
		"pass --ref with a record of docker buildx history ls", inspected, x.builder.Name, redact.DisplayPath(cwdOrEmpty(), dir))
}

// localContext returns the comparable path of a record's local context;
// false when it is not a local directory path.
func localContext(p string) (string, bool) {
	if p == "" || p == "-" || strings.Contains(p, "://") || strings.HasPrefix(p, "git@") {
		return "", false
	}
	c, err := comparablePath(p)
	return c, err == nil
}

// comparablePath is p made absolute (relative paths are relative to the
// working directory, as buildx prints them) and symlink-free where it
// exists.
func comparablePath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved, nil
	}
	return abs, nil
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown error"
	}
	return s
}

// report explains the record, or the stored record of a build the history
// no longer holds.
func (x *explainRun) report(ctx context.Context, loc store.Location) (*report.Report, error) {
	if x.rec == nil {
		return x.storedReport(ctx, loc)
	}
	rec := x.rec
	if rec.CompletedAt == nil || rec.Status == "running" {
		return nil, fmt.Errorf("build %s is still running; explain it once it has finished", x.fullRef())
	}
	opts := dockerfile.BuildOptions{Target: rec.Target, BuildArgs: rec.BuildArgValues(), NamedContexts: rec.NamedContexts}
	masker := redact.NewMasker(maskValues(nil, opts))

	var prov *trace.Provenance
	if rec.ProvenanceDigest != "" {
		out, _, err := x.runner.Output(ctx, []string{"buildx", "history", "inspect", "attachment", "--builder", x.ref.builder, x.ref.id, rec.ProvenanceDigest})
		if err == nil {
			prov, _ = trace.DecodeProvenance(out)
		}
	}
	out, stderr, err := x.runner.Output(ctx, []string{"buildx", "history", "logs", "--builder", x.ref.builder, x.ref.id, "--progress=rawjson"})
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("cannot read the progress of build %s from the build history: %s", x.fullRef(),
			orUnknown(masker.String(firstLine(stderr))))
	}
	logs := stderr // buildx replays the progress on stderr
	if len(bytes.TrimSpace(logs)) == 0 {
		logs = out
	}
	tr, err := trace.ParseStream(bytes.NewReader(logs), trace.SourceHistory)
	if err != nil {
		return nil, fmt.Errorf("cannot read the progress of build %s: %w", x.fullRef(), err)
	}

	contextDir := x.opt.context
	if contextDir == "" {
		contextDir = "."
		if p, ok := localContext(rec.LocalPath); ok {
			if fi, err := os.Stat(p); err == nil && fi.IsDir() {
				contextDir = rec.LocalPath
			}
		}
	}
	dockerfilePath := x.opt.file
	if dockerfilePath == "" && rec.Dockerfile != "" && rec.Dockerfile != "-" {
		dockerfilePath = rec.Dockerfile
		if !filepath.IsAbs(dockerfilePath) {
			dockerfilePath = filepath.Join(contextDir, filepath.FromSlash(dockerfilePath))
		}
	}
	var src []byte
	if prov != nil && len(prov.DockerfileBytes) > 0 {
		src = prov.DockerfileBytes
	}
	p, err := openProjectSource(contextDir, dockerfilePath, src)
	if err != nil {
		return nil, err
	}
	x.project = p

	platform := ""
	if !strings.Contains(rec.Platform, ",") {
		platform = rec.Platform
	}
	a := &analysis{
		command:      "explain",
		tool:         toolOf(x.info),
		project:      p,
		options:      opts,
		platform:     platform,
		failed:       rec.Failed,
		ref:          x.fullRef(),
		builder:      x.reportBuilder(),
		cacheImports: cacheRefs(rec.CacheImports),
		trace:        tr,
		traceSource:  trace.SourceHistory,
		provenance:   prov,
		startedAt:    rec.StartedAt,
		completedAt:  rec.CompletedAt,
		explain:      true,
	}
	rs, err := openRecordStore(loc, x.d)
	if err != nil {
		return nil, err
	}
	if rs.st != nil {
		if fp, err := rs.st.ByBuildRef(ctx, a.keyID(x.d), a.ref); err == nil {
			a.current = fp
		}
	}
	if a.current == nil {
		wait, cancel := startScan(ctx, p, x.d, x.opt.flags.noHashCache)
		scan := wait()
		cancel()
		if scan.err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			a.notices = append(a.notices, incomplete("the build context could not be read ("+pathlessError(scan.err).Error()+
				"), so changes in it are not compared"))
		}
		a.table = scan.table
		a.changedSinceBuild = changedSince(scan.table, rec.CompletedAt)
		if rec.Failed && len(rec.BuildArgNames()) == 0 && hasArgs(p.file) {
			a.notices = append(a.notices, incomplete("BuildKit does not keep the build arguments of a failed build, "+
				"so the ARGs of this build are compared with their default values"))
		}
	}
	return a.run(ctx, x.d, rs)
}

func (x *explainRun) reportBuilder() report.Builder {
	b := report.Builder{Name: x.ref.builder, Node: x.ref.node}
	if x.builder.Name == x.ref.builder {
		b.Driver, b.BuildKitVersion = x.builder.Driver, x.builder.BuildKitVersion
	}
	return b
}

// storedReport explains a build the history no longer holds from the
// record cacheblame stored of it, if any.
func (x *explainRun) storedReport(ctx context.Context, loc store.Location) (*report.Report, error) {
	notFound := x.inspectErr == "" || strings.Contains(x.inspectErr, "no record found")
	if !notFound {
		return nil, fmt.Errorf("cannot read build %s from the build history: %s", x.fullRef(), x.inspectErr)
	}
	missing := fmt.Errorf("build %s is not in the build history (%s) and cacheblame has no stored record of it; "+
		"run builds with cacheblame build to keep a record of each", x.fullRef(), retentionRule)

	contextDir := x.opt.context
	if contextDir == "" {
		contextDir = "."
	}
	p, err := openProject(contextDir, x.opt.file)
	if err != nil {
		return nil, err
	}
	x.project = p
	rs, err := openRecordStore(loc, x.d)
	if err != nil {
		return nil, err
	}
	if rs.st == nil {
		return nil, missing
	}
	// The record's target and platform are unknown: look under the key of
	// a build without --target and --platform.
	fp, err := rs.st.ByBuildRef(ctx, store.KeyID(p.contextReal, p.dockerfileReal, "", "", x.d.goos), x.fullRef())
	if err != nil {
		return nil, missing
	}

	a := &analysis{
		command:      "explain",
		tool:         toolOf(x.info),
		project:      p,
		options:      dockerfile.BuildOptions{Target: fp.Key.Target, NamedContexts: namedContextNames(fp)},
		platform:     fp.Key.Platform,
		failed:       fp.Build.Outcome != "" && fp.Build.Outcome != "succeeded",
		ref:          fp.Build.Ref,
		builder:      fp.Build.Builder,
		cacheImports: fp.Build.CacheImports,
		cacheExports: fp.Build.CacheExports,
		noCache:      fp.Build.NoCache,
		startedAt:    parseFingerprintTime(fp.Build.StartedAt),
		completedAt:  parseFingerprintTime(fp.Build.CompletedAt),
		explain:      true,
		current:      fp,
		notices: []report.Notice{incomplete("the build history no longer holds this build (" + retentionRule +
			"), so it is explained from the record cacheblame stored, without its build graph; causes are possible, not likely")},
	}
	opt := a.options
	opt.Platform = a.platform
	plan, err := p.file.Plan(opt)
	if err != nil {
		return nil, err
	}
	var mapping trace.Mapping
	a.trace, mapping = recordTrace(fp, plan, p.file, a.startedAt, a.completedAt)
	a.mapping = &mapping
	a.traceSource = a.trace.Source
	r, err := a.run(ctx, x.d, rs)
	if err != nil {
		return nil, err
	}
	r.Inputs.BuildArgs = slices.Sorted(maps.Keys(fp.Build.Args))
	return r, nil
}

func namedContextNames(fp *fingerprint.Fingerprint) []string {
	var out []string
	for _, n := range fp.Build.NamedContexts {
		out = append(out, n.Name)
	}
	return out
}

func parseFingerprintTime(s string) *time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return nil
	}
	return &t
}

// changedSince lists the context paths modified after completed.
func changedSince(t *buildcontext.Table, completed *time.Time) []string {
	if t == nil || completed == nil {
		return nil
	}
	var out []string
	for _, e := range t.Entries {
		if e.Path != "" && e.ModTime.After(*completed) {
			out = append(out, e.Path)
		}
	}
	return out
}

// hasArgs reports whether f declares an ARG.
func hasArgs(f *dockerfile.File) bool {
	if len(f.MetaArgs) > 0 {
		return true
	}
	for _, st := range f.Stages {
		for _, in := range st.Instructions {
			if len(in.Args) > 0 {
				return true
			}
		}
	}
	return false
}

// recordTrace rebuilds a trace and its mapping from the per-step statuses
// of a stored fingerprint, for a build whose vertices can no longer be
// read. Every step with a status gets one vertex whose inputs are the steps
// it reads according to the Dockerfile: the previous step of its stage
// (through FROM <stage>) and the last step of a COPY --from stage. Steps
// count as mapped by name, so their causes are possible.
func recordTrace(fp *fingerprint.Fingerprint, plan *dockerfile.Plan, f *dockerfile.File, started, completed *time.Time) (*trace.BuildTrace, trace.Mapping) {
	t := &trace.BuildTrace{Source: report.TraceSourceRawJSON, Vertices: map[string]*trace.Vertex{}, Started: started, Completed: completed}
	m := trace.Mapping{Vertices: map[string][]int{}}
	if fp.Trace == nil {
		return t, m
	}
	if fp.Trace.Source != "" {
		t.Source = fp.Trace.Source
	}
	status := map[int]fingerprint.TraceStep{}
	for _, s := range fp.Trace.Steps {
		if s.Step >= 1 && s.Step <= len(plan.Steps) {
			status[s.Step] = s
		}
	}
	vertex := func(n int) string { return "step:" + strconv.Itoa(n) }
	hasVertex := func(n int) bool {
		_, ok := status[n]
		return ok && plan.Steps[n-1].Instr != nil
	}
	var lastOf func(stage, depth int) int
	lastOf = func(stage, depth int) int {
		last := 0
		for _, st := range plan.Steps {
			if st.StageIndex == stage && hasVertex(st.Number) {
				last = st.Number
			}
		}
		if last == 0 && depth < len(f.Stages) && stage < len(f.Stages) {
			if b := f.Stages[stage].Base; b.Kind == dockerfile.BaseStage {
				return lastOf(b.StageIndex, depth+1)
			}
		}
		return last
	}
	stageOf := func(from string) (int, bool) {
		if i, err := strconv.Atoi(from); err == nil && i >= 0 && i < len(f.Stages) {
			return i, true
		}
		for i, st := range f.Stages {
			if st.Name != "" && st.Name == strings.ToLower(from) {
				return i, true
			}
		}
		return 0, false
	}
	for _, st := range plan.Steps {
		n := st.Number
		s, ok := status[n]
		if !ok {
			continue
		}
		var start *time.Time
		if v, err := time.Parse(time.RFC3339Nano, s.StartedAt); err == nil {
			start = &v
		}
		m.Steps = append(m.Steps, trace.StepStatus{Step: n, Cached: s.Cached, Failed: s.Error, StartedAt: start,
			DurationMs: s.DurationMs, Method: trace.MethodName})
		if !hasVertex(n) {
			continue
		}
		v := &trace.Vertex{Digest: vertex(n), Cached: s.Cached, Failed: s.Error, Started: start}
		if v.Started == nil {
			v.Started = started
		}
		if v.Started != nil {
			end := v.Started.Add(time.Duration(s.DurationMs) * time.Millisecond)
			v.Completed = &end
		}
		prev := 0
		for k := n - 1; k >= 1 && plan.Steps[k-1].StageIndex == st.StageIndex; k-- {
			if hasVertex(k) {
				prev = k
				break
			}
		}
		if b := f.Stages[st.StageIndex].Base; prev == 0 && b.Kind == dockerfile.BaseStage {
			prev = lastOf(b.StageIndex, 0)
		}
		if prev > 0 {
			v.Inputs = append(v.Inputs, vertex(prev))
		}
		if c := st.Instr.Copy; c != nil && c.From != "" {
			if i, ok := stageOf(c.From); ok {
				if last := lastOf(i, 0); last > 0 {
					v.Inputs = append(v.Inputs, vertex(last))
				}
			}
		}
		t.Vertices[v.Digest] = v
		t.Order = append(t.Order, v.Digest)
		m.Vertices[v.Digest] = []int{n}
	}
	if len(m.Steps) > 0 {
		m.Method = trace.MethodName
	}
	return t, m
}

// firstLine is the first non-empty line of buildx's output.
func firstLine(b []byte) string {
	line, _, _ := strings.Cut(strings.TrimSpace(string(b)), "\n")
	return strings.TrimSpace(line)
}
