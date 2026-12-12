package cli

import (
	"bytes"
	"context"
	crand "crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/omerozkilic/cacheblame/internal/buildinfo"
	"github.com/omerozkilic/cacheblame/internal/buildxexec"
	"github.com/omerozkilic/cacheblame/internal/gitsource"
	"github.com/omerozkilic/cacheblame/pkg/analyze"
	"github.com/omerozkilic/cacheblame/pkg/buildcontext"
	"github.com/omerozkilic/cacheblame/pkg/buildx"
	"github.com/omerozkilic/cacheblame/pkg/dockerfile"
	"github.com/omerozkilic/cacheblame/pkg/fingerprint"
	"github.com/omerozkilic/cacheblame/pkg/lint"
	"github.com/omerozkilic/cacheblame/pkg/policy"
	"github.com/omerozkilic/cacheblame/pkg/redact"
	"github.com/omerozkilic/cacheblame/pkg/render"
	"github.com/omerozkilic/cacheblame/pkg/report"
	"github.com/omerozkilic/cacheblame/pkg/store"
	"github.com/omerozkilic/cacheblame/pkg/trace"
)

// deps are the effects build and explain depend on. Run uses
// productionDeps; tests inject fakes through runWithDeps.
type deps struct {
	newRunner func() (buildx.Runner, error)
	now       func() time.Time
	rand      io.Reader
	getenv    func(string) string
	goos      string
	home      string // the user's home directory, "" when unknown
	stateDir  string // <state>/cacheblame, "" when unknown
	cacheDir  string // the hash cache directory, "" when unknown
	isTTY     bool   // stderr is a terminal
	git       func(ctx context.Context, dir string, args ...string) ([]byte, error)
	// scan hashes a build context; nil means buildcontext.Scan.
	scan func(ctx context.Context, root string, opt buildcontext.ScanOptions) (*buildcontext.Table, buildcontext.Stats, error)
}

// productionDeps returns the real effects. Directories that cannot be
// determined are left empty; the commands then say what is missing.
func productionDeps(stderr io.Writer) *deps {
	home, _ := os.UserHomeDir()
	stateDir, _ := store.StateDir(runtime.GOOS, os.Getenv, home)
	cacheDir, _ := buildcontext.CacheDir(os.UserCacheDir)
	return &deps{
		newRunner: func() (buildx.Runner, error) { return buildxexec.New(exec.LookPath) },
		now:       time.Now,
		rand:      crand.Reader,
		getenv:    os.Getenv,
		goos:      runtime.GOOS,
		home:      home,
		stateDir:  stateDir,
		cacheDir:  cacheDir,
		isTTY:     isCharDevice(stderr),
		git:       gitsource.RunGit,
		scan:      buildcontext.Scan,
	}
}

// checkBuildxVersion runs `docker buildx version` and fails unless buildx
// is at least minimum.
func checkBuildxVersion(ctx context.Context, r buildx.Runner, minimum buildx.Version, command string) error {
	out, _, err := r.Output(ctx, []string{"buildx", "version"})
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("docker buildx is not available; cacheblame needs Docker with the buildx plugin")
	}
	v, err := buildx.ParseVersion(string(out))
	if err != nil {
		return err
	}
	if !v.AtLeast(minimum) {
		return &buildxTooOldError{command: command, minimum: minimum, found: v}
	}
	return nil
}

// buildxTooOldError reports a docker buildx older than a command needs.
type buildxTooOldError struct {
	command        string
	minimum, found buildx.Version
}

func (e *buildxTooOldError) Error() string {
	return fmt.Sprintf("cacheblame %s needs docker buildx %s or later, found %s", e.command, e.minimum, e.found)
}

// project is the local Dockerfile, ignore file and context of a build,
// with the paths cacheblame displays and the real paths it keys on.
type project struct {
	cwd string

	contextDir     string // as given
	contextReal    string // absolute and symlink-free
	contextDisplay string

	dockerfilePath    string
	dockerfileReal    string
	dockerfileDisplay string
	dockerfileBytes   []byte
	file              *dockerfile.File

	ignore          *buildcontext.Ignore
	ignoreBytes     []byte
	ignoreLookedFor []string
}

// openProject reads the Dockerfile at dockerfilePath ("" for the context's
// default) and the ignore file of the context directory contextDir.
func openProject(contextDir, dockerfilePath string) (*project, error) {
	return openProjectSource(contextDir, dockerfilePath, nil)
}

// openProjectSource is openProject with the Dockerfile's contents given:
// when src is not nil, the Dockerfile is not read from dockerfilePath and
// need not exist there (explain parses the Dockerfile a build recorded).
func openProjectSource(contextDir, dockerfilePath string, src []byte) (*project, error) {
	cwd, err := os.Getwd()
	if err != nil {
		cwd = "" // absolute paths are then shown by base name only
	}
	p := &project{cwd: cwd, contextDir: contextDir, contextDisplay: redact.DisplayPath(cwd, contextDir)}
	fi, err := os.Stat(contextDir)
	if err != nil {
		return nil, fmt.Errorf("cannot read the build context %q: %w", p.contextDisplay, pathlessError(err))
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("the build context %q is not a directory", p.contextDisplay)
	}
	if p.contextReal, err = realPath(contextDir); err != nil {
		return nil, fmt.Errorf("cannot resolve the build context %q: %w", p.contextDisplay, pathlessError(err))
	}

	if dockerfilePath == "" {
		dockerfilePath = defaultDockerfile(contextDir)
	}
	p.dockerfilePath = dockerfilePath
	p.dockerfileDisplay = redact.DisplayPath(cwd, dockerfilePath)
	if src == nil {
		if src, err = os.ReadFile(dockerfilePath); err != nil { //nolint:gosec // the user names the Dockerfile to build
			return nil, fmt.Errorf("cannot read Dockerfile %q: %w", p.dockerfileDisplay, pathlessError(err))
		}
		if p.dockerfileReal, err = realPath(dockerfilePath); err != nil {
			return nil, fmt.Errorf("cannot resolve Dockerfile %q: %w", p.dockerfileDisplay, pathlessError(err))
		}
	} else if p.dockerfileReal, err = realPath(dockerfilePath); err != nil {
		// The recorded Dockerfile may be gone: key on its absolute path.
		if p.dockerfileReal, err = filepath.Abs(dockerfilePath); err != nil {
			return nil, fmt.Errorf("cannot resolve Dockerfile %q: %w", p.dockerfileDisplay, pathlessError(err))
		}
	}
	p.dockerfileBytes = src
	if p.file, err = dockerfile.Parse(p.dockerfileDisplay, src); err != nil {
		return nil, err
	}

	p.ignoreLookedFor = buildcontext.IgnoreFileCandidates(p.contextDisplay, p.dockerfileDisplay)
	p.ignore, p.ignoreBytes, err = readIgnore(buildcontext.IgnoreFileCandidates(contextDir, dockerfilePath), p.ignoreLookedFor)
	if err != nil {
		return nil, err
	}
	return p, nil
}

// realPath returns the absolute, symlink-free form of p (design §4.3).
func realPath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

// readIgnore loads the first existing file of paths (slash-separated, as
// IgnoreFileCandidates returns them) and returns it with its bytes. display
// holds the matching display paths. It returns nil when none exists.
func readIgnore(paths, display []string) (*buildcontext.Ignore, []byte, error) {
	for i, p := range paths {
		data, err := os.ReadFile(filepath.FromSlash(p))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, nil, fmt.Errorf("cannot read ignore file %q: %w", display[i], pathlessError(err))
		}
		ig, err := buildcontext.LoadIgnore(display[i], data)
		return ig, data, err
	}
	return nil, nil, nil
}

func (p *project) ignoreDisplay() string {
	if p.ignore == nil {
		return ""
	}
	return p.ignore.File
}

// platformArgs are BuildKit's automatic platform ARGs. Their values are
// not secrets and are not masked unless given with --build-arg.
var platformArgs = map[string]bool{
	"TARGETPLATFORM": true, "TARGETOS": true, "TARGETARCH": true, "TARGETVARIANT": true,
	"BUILDPLATFORM": true, "BUILDOS": true, "BUILDARCH": true, "BUILDVARIANT": true,
}

// maskValues returns the values the progress masker hides (design §7.3):
// the build-arg values and the values every ARG of f takes, with and
// without the build args (so the Dockerfile defaults are included).
func maskValues(f *dockerfile.File, opt dockerfile.BuildOptions) []string {
	vals := slices.Collect(maps.Values(opt.BuildArgs))
	if f == nil {
		return vals
	}
	names := map[string]bool{}
	for _, a := range f.MetaArgs {
		names[a.Name] = true
	}
	for _, st := range f.Stages {
		for _, in := range st.Instructions {
			for _, a := range in.Args {
				names[a.Name] = true
			}
		}
	}
	files := []*dockerfile.File{f}
	if meta := metaArgFile(f); meta != nil {
		files = append(files, meta)
	}
	noArgs := opt
	noArgs.BuildArgs = nil
	for _, df := range files {
		for _, o := range []dockerfile.BuildOptions{opt, noArgs} {
			for i := range df.Stages {
				env := df.StageEnv(i, nil, o)
				for _, k := range env.Keys() {
					if !names[k] || platformArgs[k] {
						continue
					}
					if v, err := env.Expand("${" + k + "}"); err == nil && v != "" {
						vals = append(vals, v)
					}
				}
			}
		}
	}
	return vals
}

// metaArgFile returns f with one more stage that declares every meta ARG
// (the ARGs before the first FROM), so that their values can be read with
// StageEnv. It returns nil when f has no meta ARG.
func metaArgFile(f *dockerfile.File) *dockerfile.File {
	if len(f.MetaArgs) == 0 {
		return nil
	}
	names := make([]string, 0, len(f.MetaArgs))
	for _, a := range f.MetaArgs {
		names = append(names, a.Name)
	}
	src := strings.Join(f.Lines, "\n") + "\nFROM scratch\nARG " + strings.Join(names, " ") + "\n"
	meta, err := dockerfile.Parse(f.Path, []byte(src))
	if err != nil {
		return nil
	}
	return meta
}

// scanResult is the outcome of a context scan.
type scanResult struct {
	table *buildcontext.Table
	err   error
}

// startScan hashes the context of p in a goroutine (design §7.1: the scan
// runs concurrently with the build). The hash cache is used and saved
// unless noHashCache is set or there is no cache directory. wait returns
// the result; cancel stops the scan early.
func startScan(ctx context.Context, p *project, d *deps, noHashCache bool) (wait func() scanResult, cancel func()) {
	ctx, cancel = context.WithCancel(ctx)
	ch := make(chan scanResult, 1)
	go func() {
		var cache *buildcontext.HashCache
		if !noHashCache && d.cacheDir != "" {
			cache, _ = buildcontext.OpenHashCache(d.cacheDir, p.contextReal, d.now)
		}
		scan := d.scan
		if scan == nil {
			scan = buildcontext.Scan
		}
		tbl, _, err := scan(ctx, p.contextReal, buildcontext.ScanOptions{
			Ignore: p.ignore, GOOS: d.goos, Now: d.now, Cache: cache,
		})
		if err == nil && cache != nil {
			_ = cache.Save() // the cache only saves time; a failure costs a rescan
		}
		ch <- scanResult{table: tbl, err: err}
	}()
	var res *scanResult
	wait = func() scanResult {
		if res == nil {
			r := <-ch
			res = &r
		}
		return *res
	}
	return wait, cancel
}

// recordStore is the store a command reads baselines from and records
// builds in, with the digest key of this run.
type recordStore struct {
	loc   store.Location
	st    store.Store // nil when disabled or unusable
	keyer *fingerprint.Keyer
	// problem is set when the store could not be used; the report gets an
	// analysis-incomplete notice.
	problem string
}

// openRecordStore opens the store at loc. --store none and an unusable
// store use a random key that lives in memory only.
func openRecordStore(loc store.Location, d *deps) (*recordStore, error) {
	rs := &recordStore{loc: loc}
	if loc.Kind == store.KindLocal {
		dir := loc.Path
		if dir == "" {
			dir = d.stateDir
		}
		switch dir {
		case "":
			rs.problem = "cacheblame cannot determine its state directory; set --store to keep build records"
		default:
			k, err := store.LoadOrCreateKey(dir)
			if err != nil {
				rs.problem = "the build record store cannot be written (" + pathlessError(err).Error() + ")"
				break
			}
			keyer, err := fingerprint.NewKeyer(k)
			if err != nil {
				return nil, err
			}
			st, err := store.OpenLocal(dir, store.Options{Now: d.now, Rand: d.rand, KeyID: keyer.ID()})
			if err != nil {
				rs.problem = "the build record store cannot be read (" + pathlessError(err).Error() + ")"
				break
			}
			rs.st, rs.keyer = st, keyer
		}
	}
	if rs.keyer == nil {
		key := make([]byte, fingerprint.KeySize)
		if _, err := io.ReadFull(d.rand, key); err != nil {
			return nil, err
		}
		k, err := fingerprint.NewKeyer(key)
		if err != nil {
			return nil, err
		}
		rs.keyer = k
	}
	return rs, nil
}

// baseline selects the baseline of the current build among the stored
// records of keyID.
func (rs *recordStore) baseline(ctx context.Context, keyID string, q store.Query) (store.Selection, []report.Notice) {
	if rs.st == nil {
		return store.Selection{}, nil
	}
	cands, notices, err := rs.st.Candidates(ctx, keyID, q.StartedAt)
	if err != nil {
		return store.Selection{}, []report.Notice{incomplete("earlier build records cannot be read (" + pathlessError(err).Error() + ")")}
	}
	var fps []*fingerprint.Fingerprint
	for _, c := range cands {
		if f, err := c.Load(); err == nil {
			fps = append(fps, f)
		}
	}
	q.KeyID = rs.keyer.ID()
	return store.SelectBaseline(fps, q), notices
}

func incomplete(msg string) report.Notice {
	return report.Notice{Kind: report.NoticeAnalysisIncomplete, Message: msg}
}

// recordID is a fingerprint id: the build's UTC start time and a random
// suffix.
func recordID(started time.Time, r io.Reader) (string, error) {
	var b [4]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return "", err
	}
	return started.UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(b[:]), nil
}

// reportTime formats t as a report timestamp: RFC 3339, UTC, whole seconds.
func reportTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Truncate(time.Second).Format(time.RFC3339)
}

func fingerprintTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

// cacheRefs reduces cache specs to their allow-listed attributes; nil when
// there are none.
func cacheRefs(specs []string) []report.CacheRef {
	var out []report.CacheRef
	for _, s := range specs {
		c := redact.ParseCacheRef(s)
		out = append(out, report.CacheRef{Type: c.Type, Ref: c.Ref, Scope: c.Scope, Name: c.Name, Mode: c.Mode})
	}
	return out
}

// baseDigests maps the stages of f whose FROM names an image to the digest
// the provenance materials record for it.
func baseDigests(f *dockerfile.File, prov *trace.Provenance) map[int]string {
	if prov == nil || len(prov.Materials) == 0 {
		return nil
	}
	byRef := map[string]string{}
	for ref, d := range prov.Materials {
		byRef[normalizeImageRef(ref)] = d
	}
	out := map[int]string{}
	for i, st := range f.Stages {
		if st.Base.Kind != dockerfile.BaseImage || strings.Contains(st.Base.Raw, "$") {
			continue
		}
		if d, ok := byRef[normalizeImageRef(st.Base.Raw)]; ok {
			out[i] = d
		}
	}
	return out
}

// normalizeImageRef drops the Docker Hub prefixes and adds the implied
// "latest" tag, so that "busybox" and "docker.io/library/busybox:latest"
// compare equal.
func normalizeImageRef(ref string) string {
	ref = strings.ToLower(ref)
	for _, p := range []string{"docker.io/", "index.docker.io/", "library/"} {
		ref = strings.TrimPrefix(ref, p)
	}
	name, digest, hasDigest := strings.Cut(ref, "@")
	if hasDigest {
		return name + "@" + digest
	}
	if last := name[strings.LastIndex(name, "/")+1:]; !strings.Contains(last, ":") {
		name += ":latest"
	}
	return name
}

// analysis is one build to explain and record.
type analysis struct {
	command string
	tool    report.Tool
	project *project
	options dockerfile.BuildOptions
	// argOrigins marks build args read from the environment.
	argOrigins map[string]string
	platform   string
	noCache    bool
	failed     bool

	ref                    string
	builder                report.Builder
	cacheImports           []report.CacheRef
	cacheExports           []report.CacheRef
	trace                  *trace.BuildTrace
	traceSource            string
	provenance             *trace.Provenance
	startedAt, completedAt *time.Time

	table   *buildcontext.Table
	notices []report.Notice

	// explain: current, when set, is the build's stored fingerprint, which
	// is reused instead of fingerprinting the working tree and is not
	// stored again; mapping, when set, replaces mapping the trace's
	// vertices; changedSinceBuild lists the context paths modified after
	// the build completed.
	explain           bool
	current           *fingerprint.Fingerprint
	mapping           *trace.Mapping
	changedSinceBuild []string
}

// keyID is the store key of the build (design §4.3).
func (a *analysis) keyID(d *deps) string {
	return store.KeyID(a.project.contextReal, a.project.dockerfileReal, a.options.Target, a.platform, d.goos)
}

// run fingerprints the build, selects its baseline, explains it and
// records it in rs. The result is the finalized report.
func (a *analysis) run(ctx context.Context, d *deps, rs *recordStore) (*report.Report, error) {
	p := a.project
	opt := a.options
	opt.Platform = a.platform
	inputs := report.Inputs{
		Context:    p.contextDisplay,
		Dockerfile: p.dockerfileDisplay,
		IgnoreFile: p.ignoreDisplay(),
		Target:     opt.Target,
		Platform:   a.platform,
		BuildArgs:  slices.Sorted(maps.Keys(opt.BuildArgs)),
	}
	if p.file.Syntax != nil {
		inputs.Syntax = p.file.Syntax.Value
	}
	b := report.Build{
		Ref:          a.ref,
		Builder:      a.builder,
		CacheImports: a.cacheImports,
		CacheExports: a.cacheExports,
		StartedAt:    reportTime(a.startedAt),
		CompletedAt:  reportTime(a.completedAt),
	}
	if a.startedAt != nil && a.completedAt != nil && a.completedAt.After(*a.startedAt) {
		b.DurationMs = a.completedAt.Sub(*a.startedAt).Milliseconds()
		b.Duration = report.FormatDuration(b.DurationMs)
	}
	var src *report.Source
	if a.current != nil {
		src = a.current.Source
	} else {
		var err error
		if src, err = gitsource.Read(ctx, p.contextReal, d.git); err != nil {
			return nil, err
		}
	}
	b.Source = src

	notices := slices.Clone(a.notices)
	if rs.problem != "" {
		notices = append(notices, incomplete(rs.problem))
	}

	plan, err := p.file.Plan(opt)
	if err != nil {
		return nil, err
	}
	var mapping trace.Mapping
	if a.mapping != nil {
		mapping = *a.mapping
	} else {
		mapping = trace.Map(a.trace, plan, a.provenance)
	}
	roots := trace.MissRoots(a.trace, mapping)

	started := d.now()
	if a.startedAt != nil {
		started = *a.startedAt
	}
	keyID := a.keyID(d)
	fp := a.current
	if fp == nil {
		if fp, err = a.fingerprint(d, rs, plan, mapping, started, src); err != nil {
			return nil, err
		}
	}

	firstMiss := 0
	if len(roots) > 0 {
		firstMiss = roots[0].Step
	}
	sel, selNotices := rs.baseline(ctx, keyID, store.Query{
		StartedAt:     started,
		Builder:       a.builder.Name,
		Node:          a.builder.Node,
		CacheImports:  a.cacheImports,
		FirstMissStep: firstMiss,
	})
	notices = append(notices, selNotices...)

	in := analyze.Input{
		Command: a.command, Tool: a.tool, Inputs: inputs, Build: b,
		Current: fp, Baseline: sel,
		Trace: a.trace, Mapping: mapping, Roots: roots, Plan: plan, File: p.file, Ignore: p.ignore,
		Failed: a.failed, NoCache: a.noCache, Notices: notices,
		Explain: a.explain, ChangedSinceBuild: a.changedSinceBuild,
	}
	if sel.Baseline == nil {
		in.Lint, in.LintNotices = a.lint(ctx)
	}
	if rs.st != nil {
		in.Build.Fingerprint = fp.ID
	}
	r := analyze.Run(in)

	if rs.st != nil && a.current == nil {
		if err := rs.st.Put(ctx, fp); err != nil {
			r.Build.Fingerprint = ""
			r.Notices = append(r.Notices, incomplete("this build could not be recorded ("+pathlessError(err).Error()+
				"), so the next build cannot be compared with it"))
		}
	}
	if r.Build.Fingerprint == "" {
		notRecorded(r, rs.loc.Kind == store.KindNone)
	}
	return r, nil
}

// fingerprint fingerprints the build with the store's key.
func (a *analysis) fingerprint(d *deps, rs *recordStore, plan *dockerfile.Plan, mapping trace.Mapping,
	started time.Time, src *report.Source) (*fingerprint.Fingerprint, error) {
	p := a.project
	keyID := a.keyID(d)
	opt := a.options
	opt.Platform = a.platform
	id, err := recordID(started, d.rand)
	if err != nil {
		return nil, err
	}
	outcome := "succeeded"
	if a.failed {
		outcome = "failed"
	}
	return fingerprint.Build(fingerprint.BuildInput{
		File:            p.file,
		Plan:            plan,
		Options:         opt,
		ArgOrigins:      a.argOrigins,
		Table:           a.table,
		IgnoreFile:      p.ignoreDisplay(),
		IgnoreBytes:     p.ignoreBytes,
		DockerfileBytes: p.dockerfileBytes,
		Keyer:           rs.keyer,
		ID:              id,
		Tool:            a.tool.Version,
		Key:             fingerprint.KeyRef{ID: keyID, Target: opt.Target, Platform: a.platform},
		Source:          src,
		Build: fingerprint.BuildMeta{
			Ref:          a.ref,
			StartedAt:    fingerprintTime(a.startedAt),
			CompletedAt:  fingerprintTime(a.completedAt),
			Outcome:      outcome,
			Builder:      a.builder,
			CacheImports: a.cacheImports,
			CacheExports: a.cacheExports,
			NoCache:      a.noCache,
		},
		BaseDigests: baseDigests(p.file, a.provenance),
		Trace:       mapping.Steps,
		TraceSource: a.traceSource,
	})
}

// lint returns the lint findings and notices of the project, which a first
// run reports (D20).
func (a *analysis) lint(ctx context.Context) ([]report.Finding, []report.Notice) {
	p := a.project
	lr, err := lint.Run(ctx, lint.Input{
		Dockerfile:      p.file,
		ContextDir:      p.contextDisplay,
		Context:         os.DirFS(p.contextDir),
		Ignore:          p.ignore,
		IgnoreLookedFor: p.ignoreLookedFor,
	}, lint.Options{Tool: a.tool})
	if err != nil {
		return nil, nil
	}
	return lr.Findings, lr.Notices
}

// Texts of a first run whose build was not recorded.
const (
	storeNoneNote    = "The record store is disabled (--store none): no earlier build is read and this build is not recorded."
	storeNoneMessage = "No earlier build to compare with (baseline: none): the record store is disabled with --store none, " +
		"so builds are neither compared nor recorded."
	notRecordedNote    = "First build of this target, Dockerfile and platform seen by cacheblame on this machine."
	notRecordedMessage = "No earlier build to compare with (baseline: none). This build was not recorded, " +
		"so the next build cannot be compared with it either."
)

// notRecorded rewrites the first-run texts of r, which promise that the
// next build is compared with this one, when the build was not recorded.
func notRecorded(r *report.Report, storeNone bool) {
	note, msg := notRecordedNote, notRecordedMessage
	if storeNone {
		note, msg = storeNoneNote, storeNoneMessage
	}
	if r.Baseline != nil && r.Baseline.Kind == report.BaselineNone {
		r.Baseline.Note = note
	}
	for i := range r.Notices {
		if r.Notices[i].Kind == report.NoticeNoBaseline {
			r.Notices[i].Message = msg
		}
	}
}

// writeReport renders r in format to w; nothing is written when rendering
// fails. With redacted set (--redact on, or auto in CI or without a
// terminal), the text report shows a Dockerfile outside the build context
// of p as <outside-context>/<base>; the JSON report keeps its paths.
func writeReport(w io.Writer, r *report.Report, format string, getenv func(string) string, p *project, redacted bool) error {
	if redacted && format != "json" {
		showOutsideContextPaths(r, p)
	}
	var buf bytes.Buffer
	ropt := render.Options{Color: useColor(isCharDevice(w), getenv("NO_COLOR"))}
	var err error
	switch format {
	case "json":
		err = render.JSON(&buf, r, ropt)
	case "markdown":
		err = render.Markdown(&buf, r, ropt)
	default:
		err = render.Text(&buf, r, ropt)
	}
	if err != nil {
		return err
	}
	_, err = buf.WriteTo(w)
	return err
}

// showOutsideContextPaths replaces, in r, the displayed path of p's
// Dockerfile with <outside-context>/<base> when the Dockerfile lies outside
// the build context (design §8, --redact on).
func showOutsideContextPaths(r *report.Report, p *project) {
	if p == nil || p.dockerfileDisplay == "" || p.dockerfileReal == "" || p.contextReal == "" {
		return
	}
	shown := redact.OutsideContext(p.contextReal, p.dockerfileReal)
	if !strings.HasPrefix(shown, "<outside-context>/") {
		return
	}
	fix := func(f *string) {
		if *f == p.dockerfileDisplay {
			*f = shown
		}
	}
	finding := func(f *report.Finding) {
		fix(&f.Location.File)
		for i := range f.Related {
			fix(&f.Related[i].File)
		}
		if f.Fix != nil {
			fix(&f.Fix.File)
			for i := range f.Fix.Edits {
				fix(&f.Fix.Edits[i].File)
			}
		}
	}
	fix(&r.Inputs.Dockerfile)
	for i := range r.Findings {
		finding(&r.Findings[i])
	}
	for i := range r.Causes {
		finding(&r.Causes[i].Finding)
	}
	for _, s := range []*report.StepRef{r.FirstMiss, r.FailedStep} {
		if s != nil {
			fix(&s.Location.File)
		}
	}
	if r.Consequences != nil {
		for i := range r.Consequences.Steps {
			fix(&r.Consequences.Steps[i].Location.File)
		}
	}
	for i := range r.Notices {
		if l := r.Notices[i].Location; l != nil {
			fix(&l.File)
		}
	}
}

// exitFor maps r to the exit status of build and explain (D27), with a
// message on stderr for every non-zero status.
func exitFor(r *report.Report, pol policy.Policy) error {
	switch code := policy.ExitCode(r, pol); code {
	case policy.ExitOK:
		return nil
	case policy.ExitBuildFailed:
		return &ExitError{Code: code, Err: errors.New("the build failed")}
	default:
		return &ExitError{Code: code, Err: causeViolationError(r, pol)}
	}
}

// causeViolationError summarises the findings and causes that violate pol.
func causeViolationError(r *report.Report, pol policy.Policy) error {
	findings, causes := 0, 0
	for _, f := range r.Findings {
		if pol.Violates(f) {
			findings++
		}
	}
	for _, c := range r.Causes {
		if pol.Violates(c.Finding) {
			causes++
		}
	}
	var parts []string
	if limit, early := pol.MissBefore(r); early {
		parts = append(parts, fmt.Sprintf("the first cache miss at step %d is before step %d (--fail-on miss-before-step:%d)",
			r.FirstMiss.Step, limit, limit))
	}
	if findings > 0 {
		parts = append(parts, plural(findings, "finding"))
	}
	if causes > 0 {
		parts = append(parts, plural(causes, "cause"))
	}
	verb := "violate"
	if findings+causes == 1 {
		verb = "violates"
	}
	if findings+causes == 0 {
		return errors.New(parts[0])
	}
	return fmt.Errorf("%s %s --fail-on", strings.Join(parts, " and "), verb)
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// toolOf is the report's tool for info.
func toolOf(info buildinfo.Info) report.Tool {
	return report.Tool{Name: "cacheblame", Version: info.Version}
}
