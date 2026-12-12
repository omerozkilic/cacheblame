package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/omerozkilic/cacheblame/internal/buildinfo"
	"github.com/omerozkilic/cacheblame/internal/buildxexec"
	"github.com/omerozkilic/cacheblame/pkg/buildx"
	"github.com/omerozkilic/cacheblame/pkg/dockerfile"
	"github.com/omerozkilic/cacheblame/pkg/fingerprint"
	"github.com/omerozkilic/cacheblame/pkg/policy"
	"github.com/omerozkilic/cacheblame/pkg/redact"
	"github.com/omerozkilic/cacheblame/pkg/render"
	"github.com/omerozkilic/cacheblame/pkg/report"
	"github.com/omerozkilic/cacheblame/pkg/store"
	"github.com/omerozkilic/cacheblame/pkg/trace"
)

// buildFormats are the --format values build accepts.
var buildFormats = []string{"text", "json", "markdown"}

// Keys of the metadata file buildx writes.
const (
	metaRef          = "buildx.build.ref"
	metaImageDigest  = "containerimage.digest"
	metaConfigDigest = "containerimage.config.digest"
)

const buildLong = `Build runs "docker buildx build" with the given arguments, re-renders its
progress on stderr and then explains the cache misses of the build: the first
step that missed, why, which steps re-ran because of it and the time they took.
The build is compared with the previous build of the same context, Dockerfile,
target and platform recorded on this machine; a first build is recorded and
reported with its lint findings.

cacheblame's own flags come first; everything from the first other argument
(or after "--") is passed to docker buildx build unchanged.

Exit status: 0 when the build succeeded and nothing violates --fail-on, 1 on
errors (including a missing or too old docker buildx and a build that failed
before it started), 2 when a finding or cause violates --fail-on, 3 when only
"unknown" matched a CB900 cause, 4 when the build failed, 130 or 143 when
interrupted.`

// buildOptions are the parsed arguments of build.
type buildOptions struct {
	format     string
	flags      sharedFlags
	buildxArgs []string
}

func newBuildCmd(info buildinfo.Info, d *deps) *cobra.Command {
	var fl sharedFlags
	cmd := &cobra.Command{
		Use:   "build [flags] [--] <docker buildx build arguments>...",
		Short: "Run docker buildx build and explain its cache misses",
		Long:  buildLong,
		// buildx arguments are not cacheblame's: own flags are split off
		// by splitBuildArgs and parsed below.
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			own, buildxArgs, err := splitBuildArgs(args)
			if err != nil {
				return err
			}
			cmd.DisableFlagParsing = false
			err = cmd.ParseFlags(own)
			cmd.DisableFlagParsing = true
			if err != nil {
				return err
			}
			if help, _ := cmd.Flags().GetBool("help"); help {
				return cmd.Help()
			}
			dd := d
			if dd == nil {
				dd = productionDeps(cmd.ErrOrStderr())
			}
			opt := buildOptions{format: formatFlag(cmd), flags: fl, buildxArgs: buildxArgs}
			return runBuild(cmd.Context(), info, opt, cmd.OutOrStdout(), cmd.ErrOrStderr(), dd)
		},
	}
	addStoreFlags(cmd, &fl)
	return cmd
}

// runBuild implements "cacheblame build" (design §7.1–§7.4).
func runBuild(ctx context.Context, info buildinfo.Info, opt buildOptions, stdout, stderr io.Writer, d *deps) error {
	if err := checkFormat("build", opt.format, buildFormats...); err != nil {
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
	inv, err := buildx.ParseArgs(opt.buildxArgs, d.getenv)
	if err != nil {
		return err
	}
	if inv.Rejected != "" {
		return fmt.Errorf("%s is not supported by cacheblame build: it does not build an image; run docker buildx build %s directly",
			inv.Rejected, inv.Rejected)
	}
	if opt.format == "json" && inv.StdoutUsed {
		return errors.New("--format json cannot be used when buildx writes to stdout (-q, -o -, dest=- or a tar or oci " +
			"exporter without dest); use --format text, which then goes to stderr")
	}

	runner, err := d.newRunner()
	if err != nil {
		return err
	}
	if err := checkBuildxVersion(ctx, runner, buildx.MinBuild, "build"); err != nil {
		return err
	}
	bi, err := buildxexec.Inspect(ctx, runner, inv.Builder)
	if err != nil {
		return err
	}

	b := &buildRun{info: info, opt: opt, inv: inv, d: d, stdout: stdout, stderr: stderr, builder: bi}
	b.prepare(ctx)
	defer b.stopScan()

	if err := b.stream(ctx, runner); err != nil {
		return err
	}
	if err := b.readMetadata(); err != nil {
		return err
	}
	b.readHistory(ctx, runner)

	r, err := b.report(ctx, loc)
	if err != nil {
		return err
	}
	out := stdout
	if inv.StdoutUsed {
		out = stderr
	}
	if inv.Quiet {
		if id := b.imageID(); id != "" {
			if _, err := fmt.Fprintln(stdout, id); err != nil {
				return err
			}
		}
	}
	price.apply(r)
	if err := writeReport(out, r, opt.format, d.getenv, b.project, b.masker != nil); err != nil {
		return err
	}
	return exitFor(r, pol)
}

// buildRun is the state of one build.
type buildRun struct {
	info           buildinfo.Info
	opt            buildOptions
	inv            *buildx.Invocation
	d              *deps
	stdout, stderr io.Writer
	builder        buildx.BuilderInfo

	project     *project
	unsupported string          // why the build is not analysed, "" when it is
	notices     []report.Notice // known before the analysis
	masker      *redact.Masker
	waitScan    func() scanResult
	cancelScan  func()

	started    time.Time // wall clock before the build
	trace      *trace.BuildTrace
	failed     bool
	meta       map[string]any
	metaBytes  []byte
	ref        string
	history    *trace.HistoryRecord
	provenance *trace.Provenance
}

// prepare decides whether the build is analysed, reads the Dockerfile and
// the ignore file, builds the masker and starts the context scan.
func (b *buildRun) prepare(ctx context.Context) {
	b.cancelScan = func() {}
	inv := b.inv
	switch {
	case inv.ContextKind != buildx.ContextLocal:
		b.unsupported = fmt.Sprintf("the build context is %s; cacheblame analyses builds from a local directory only", contextKindName(inv.ContextKind))
	case inv.File == "-":
		b.unsupported = "the Dockerfile is read from stdin (-f -); cacheblame analyses builds from a Dockerfile on disk only"
	case len(inv.Platforms) > 1:
		b.unsupported = fmt.Sprintf("the build targets %d platforms; cacheblame analyses single-platform builds only", len(inv.Platforms))
	}
	opts := b.buildOptions()
	if b.unsupported == "" {
		p, err := openProject(inv.Context, inv.File)
		if err != nil {
			b.notices = append(b.notices, incomplete("the build is not analysed: "+err.Error()))
		} else {
			b.project = p
		}
	}
	if redactMode(b.opt.flags.redact, b.d.getenv, b.d.isTTY) {
		var f *dockerfile.File
		if b.project != nil {
			f = b.project.file
		}
		b.masker = redact.NewMasker(maskValues(f, opts))
	}
	if b.project != nil {
		b.waitScan, b.cancelScan = startScan(ctx, b.project, b.d, b.opt.flags.noHashCache)
	}
}

func contextKindName(kind string) string {
	switch kind {
	case buildx.ContextURL:
		return "a URL"
	case buildx.ContextGit:
		return "a Git repository"
	case buildx.ContextStdin:
		return "read from stdin"
	}
	return "missing"
}

// stopScan stops the context scan, if one runs, and waits for it, so that
// nothing writes to the hash cache once build has returned.
func (b *buildRun) stopScan() {
	b.cancelScan()
	if b.waitScan != nil {
		b.waitScan()
	}
}

// buildOptions are the Dockerfile options of the invocation; the platform
// is set once the build has run.
func (b *buildRun) buildOptions() dockerfile.BuildOptions {
	return dockerfile.BuildOptions{
		Target:        b.inv.Target,
		BuildArgs:     b.inv.BuildArgValues(),
		NamedContexts: b.inv.NamedContexts,
	}
}

// progressMode maps the user's --progress to the re-render mode (design
// §7.3); -q is silent as buildx is.
func (b *buildRun) progressMode() string {
	if b.inv.Quiet {
		return "quiet"
	}
	switch b.inv.Progress {
	case "quiet", "none":
		return b.inv.Progress
	}
	return "plain"
}

// stream runs the build. Its rawjson stderr is parsed into the trace and
// re-rendered as plain progress, from the runner's single callback
// goroutine.
func (b *buildRun) stream(ctx context.Context, runner buildx.Runner) error {
	metaDir, err := os.MkdirTemp("", "cacheblame-")
	if err != nil {
		return fmt.Errorf("cannot create a temporary directory: %w", pathlessError(err))
	}
	defer func() { _ = os.RemoveAll(metaDir) }()
	metaPath := filepath.Join(metaDir, "metadata.json")

	// buildx's stdout shares stderr with the progress, which is written
	// from the runner's callback goroutine while os/exec copies the stdout
	// from another one: writes are serialised, and the writer is not an
	// io.ReaderFrom, whose ReadFrom would hold the buffer while it blocks.
	stderr := &lockedWriter{w: b.stderr}
	mode := b.progressMode()
	progress := render.NewProgress(stderr, b.masker, mode)
	silent := mode == "quiet" || mode == "none"
	parser := trace.NewParser(trace.SourceRawJSON)
	vertexSeen := false
	var buildStdout io.Writer = stderr // buildx writes nothing to stdout unless it owns it
	if f, ok := b.stderr.(*os.File); ok {
		buildStdout = f // docker inherits the file: no copy goroutine
	}
	if b.inv.StdoutUsed {
		buildStdout = b.stdout
	}

	b.started = b.d.now()
	code, err := runner.Stream(ctx, b.inv.Argv(metaPath), []string{"BUILDX_METADATA_PROVENANCE=disabled"}, buildStdout,
		func(line []byte) {
			ev := parser.Line(line)
			if len(ev.Vertexes) > 0 {
				vertexSeen = true
			}
			progress.Handle(ev)
			if silent && ev.Warning != "" && b.inv.Quiet {
				// buildx -q still prints its errors.
				_, _ = fmt.Fprintln(stderr, b.masker.String(ev.Warning))
			}
		})
	progress.Close()

	var ie *buildxexec.InterruptError
	switch {
	case errors.As(err, &ie):
		return &ExitError{Code: ie.ExitCode(), Err: err}
	case err != nil:
		return err
	case code != 0 && !vertexSeen:
		return fmt.Errorf("docker buildx build failed before the build started (exit status %d)", code)
	}
	b.failed = code != 0
	b.trace = parser.Trace()
	b.metaBytes, err = os.ReadFile(metaPath) //nolint:gosec // our own temporary file
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("cannot read the build's metadata file: %w", pathlessError(err))
	}
	return nil
}

// lockedWriter serialises writes to w. It deliberately has no ReadFrom.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// readMetadata decodes the metadata file of the build, copies it to the
// user's --metadata-file and finds the build ref: from the metadata file,
// else (failed builds write none) from buildx's local state.
func (b *buildRun) readMetadata() error {
	if len(b.metaBytes) > 0 {
		if err := json.Unmarshal(b.metaBytes, &b.meta); err != nil {
			b.meta = nil
		}
		if p := b.inv.MetadataFile; p != "" {
			if err := os.WriteFile(p, b.metaBytes, 0o644); err != nil { //nolint:gosec // as buildx writes it
				return fmt.Errorf("cannot write the metadata file %q: %w", redact.DisplayPath(b.project.cwdOr(), p), pathlessError(err))
			}
		}
	}
	if ref, ok := b.meta[metaRef].(string); ok {
		b.ref = ref
		return nil
	}
	refs := b.refsDir()
	if refs == "" || b.builder.Name == "" || b.builder.Node == "" {
		return nil
	}
	id, err := buildx.NewestLocalRef(os.DirFS(refs), b.builder.Name, b.builder.Node, b.started.Truncate(time.Second))
	if err == nil && id != "" {
		b.ref = b.builder.Name + "/" + b.builder.Node + "/" + id
	}
	return nil
}

// refsDir is buildx's local state directory, $DOCKER_CONFIG/buildx/refs.
func (b *buildRun) refsDir() string {
	dc := b.d.getenv("DOCKER_CONFIG")
	if dc == "" {
		if b.d.home == "" {
			return ""
		}
		dc = filepath.Join(b.d.home, ".docker")
	}
	return filepath.Join(dc, "buildx", "refs")
}

// readHistory reads the build's history record and provenance. Without
// them, vertices are mapped by name.
func (b *buildRun) readHistory(ctx context.Context, runner buildx.Runner) {
	if b.ref == "" || b.project == nil {
		return
	}
	parts := strings.Split(b.ref, "/")
	if len(parts) != 3 {
		return
	}
	builder, id := parts[0], parts[2]
	out, _, err := runner.Output(ctx, []string{"buildx", "history", "inspect", "--builder", builder, id, "--format", "json"})
	if err != nil {
		return
	}
	rec, err := trace.DecodeHistory(out)
	if err != nil {
		return
	}
	b.history = rec
	if rec.Failed {
		b.failed = true
	}
	if rec.ProvenanceDigest == "" {
		return
	}
	out, _, err = runner.Output(ctx, []string{"buildx", "history", "inspect", "attachment", "--builder", builder, id, rec.ProvenanceDigest})
	if err != nil {
		return
	}
	if prov, err := trace.DecodeProvenance(out); err == nil {
		b.provenance = prov
	}
}

// imageID is what buildx -q prints: the image config digest, else the
// image digest.
func (b *buildRun) imageID() string {
	if id, ok := b.meta[metaConfigDigest].(string); ok && id != "" {
		return id
	}
	id, _ := b.meta[metaImageDigest].(string)
	return id
}

// platform is the platform the build used: the history record's, else
// the one requested.
func (b *buildRun) platform() string {
	if b.history != nil && b.history.Platform != "" && !strings.Contains(b.history.Platform, ",") {
		return b.history.Platform
	}
	if len(b.inv.Platforms) == 1 {
		return b.inv.Platforms[0]
	}
	return ""
}

// argOrigins marks the build args whose value buildx reads from the
// environment (--build-arg NAME, SOURCE_DATE_EPOCH): they are the ones
// that disappear when the arguments are parsed without an environment.
func (b *buildRun) argOrigins() map[string]string {
	noEnv, err := buildx.ParseArgs(b.inv.Args, nil)
	if err != nil {
		return nil
	}
	cli := noEnv.BuildArgValues()
	out := map[string]string{}
	for _, n := range b.inv.BuildArgNames {
		if _, ok := cli[n]; !ok {
			out[n] = fingerprint.OriginEnv
		}
	}
	return out
}

func (b *buildRun) reportBuilder() report.Builder {
	return report.Builder{
		Name: b.builder.Name, Node: b.builder.Node,
		Driver: b.builder.Driver, BuildKitVersion: b.builder.BuildKitVersion,
	}
}

// report explains and records the build, or describes it without analysis
// when it is not analysed.
func (b *buildRun) report(ctx context.Context, loc store.Location) (*report.Report, error) {
	tool := toolOf(b.info)
	if b.project == nil {
		return b.plainReport(tool), nil
	}
	scan := b.waitScan()
	notices := slices.Clone(b.notices)
	if scan.err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		notices = append(notices, incomplete("the build context could not be read ("+pathlessError(scan.err).Error()+
			"), so changes in it are not compared"))
	}
	if len(b.inv.NoCacheFilter) > 0 && !b.inv.NoCache {
		notices = append(notices, report.Notice{Kind: report.NoticeCacheDisabled,
			Message: "the build ran with --no-cache-filter, so the filtered stages ran again whatever changed"})
	}
	rs, err := openRecordStore(loc, b.d)
	if err != nil {
		return nil, err
	}
	a := &analysis{
		command:      "build",
		tool:         tool,
		project:      b.project,
		options:      b.buildOptions(),
		argOrigins:   b.argOrigins(),
		platform:     b.platform(),
		noCache:      b.inv.NoCache,
		failed:       b.failed,
		ref:          b.ref,
		builder:      b.reportBuilder(),
		cacheImports: cacheRefs(b.inv.CacheFrom),
		cacheExports: cacheRefs(b.inv.CacheTo),
		trace:        b.trace,
		traceSource:  trace.SourceRawJSON,
		provenance:   b.provenance,
		startedAt:    b.trace.Started,
		completedAt:  b.trace.Completed,
		table:        scan.table,
		notices:      notices,
	}
	r, err := a.run(ctx, b.d, rs)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		b.notices = append(b.notices, incomplete("the build is not analysed: "+err.Error()))
		return b.plainReport(tool), nil
	}
	return r, nil
}

// plainReport describes a build that is not analysed: its status and
// notices, no baseline, no causes and nothing recorded.
func (b *buildRun) plainReport(tool report.Tool) *report.Report {
	r := report.New("build", tool)
	r.Mode = report.ModeSimple
	r.Inputs = report.Inputs{Context: b.inv.Context, Target: b.inv.Target, BuildArgs: b.inv.BuildArgNames}
	if b.project != nil {
		r.Inputs.Context = b.project.contextDisplay
		r.Inputs.Dockerfile = b.project.dockerfileDisplay
	} else if b.inv.ContextKind != buildx.ContextLocal {
		r.Inputs.Context = redact.Credentials(b.inv.Context)
	} else {
		r.Inputs.Context = redact.DisplayPath(cwdOrEmpty(), b.inv.Context)
	}
	if r.Inputs.Dockerfile == "" && b.inv.File != "" && b.inv.File != "-" {
		r.Inputs.Dockerfile = redact.DisplayPath(cwdOrEmpty(), b.inv.File)
	}
	if len(b.inv.Platforms) == 1 {
		r.Inputs.Platform = b.inv.Platforms[0]
	}
	r.Build = &report.Build{
		Ref:          b.ref,
		Builder:      b.reportBuilder(),
		CacheImports: cacheRefs(b.inv.CacheFrom),
		CacheExports: cacheRefs(b.inv.CacheTo),
		StartedAt:    reportTime(b.trace.Started),
		CompletedAt:  reportTime(b.trace.Completed),
	}
	if t := b.trace; t.Started != nil && t.Completed != nil && t.Completed.After(*t.Started) {
		r.Build.DurationMs = t.Completed.Sub(*t.Started).Milliseconds()
		r.Build.Duration = report.FormatDuration(r.Build.DurationMs)
	}
	r.Status = unanalysedStatus(b.trace, b.failed)
	if b.unsupported != "" {
		r.Notices = append(r.Notices, report.Notice{Kind: report.NoticeUnsupportedContext, Message: b.unsupported})
	}
	r.Notices = append(r.Notices, b.notices...)
	if b.inv.NoCache {
		r.Notices = append(r.Notices, report.Notice{Kind: report.NoticeCacheDisabled,
			Message: "the build ran with --no-cache, so every step ran again"})
	}
	r.Finalize()
	return r
}

// unanalysedStatus is the status of a build whose vertices are not mapped
// to Dockerfile steps: build-failed, else miss when a numbered step vertex
// ("[stage i/n] …", FROM excluded) ran, else hit.
func unanalysedStatus(t *trace.BuildTrace, failed bool) report.Status {
	if failed {
		return report.StatusBuildFailed
	}
	for _, dg := range t.Order {
		v := t.Vertices[dg]
		name := v.Name()
		if strings.HasPrefix(name, "[") && !strings.HasPrefix(name, "[internal]") &&
			!strings.Contains(name, "] FROM ") && !v.Cached && !v.Canceled && v.Completed != nil {
			return report.StatusMiss
		}
	}
	return report.StatusHit
}

func cwdOrEmpty() string {
	cwd, err := os.Getwd()
	if err != nil {
		return ""
	}
	return cwd
}

// cwdOr returns the project's working directory, or the process's when
// there is no project.
func (p *project) cwdOr() string {
	if p != nil && p.cwd != "" {
		return p.cwd
	}
	return cwdOrEmpty()
}
