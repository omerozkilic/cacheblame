package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/omerozkilic/cacheblame/internal/buildinfo"
	"github.com/omerozkilic/cacheblame/pkg/buildcontext"
	"github.com/omerozkilic/cacheblame/pkg/dockerfile"
	"github.com/omerozkilic/cacheblame/pkg/lint"
	"github.com/omerozkilic/cacheblame/pkg/policy"
	"github.com/omerozkilic/cacheblame/pkg/redact"
	"github.com/omerozkilic/cacheblame/pkg/render"
	"github.com/omerozkilic/cacheblame/pkg/report"
)

// lintFormats are the --format values lint accepts.
var lintFormats = []string{"text", "json", "sarif"}

type lintOptions struct {
	contextArg string   // CONTEXT as given, default "."
	file       string   // --file as given, "" for the default
	format     string   // --format
	failOn     []string // --fail-on values
}

func newLintCmd(info buildinfo.Info) *cobra.Command {
	var opt lintOptions
	cmd := &cobra.Command{
		Use:   "lint [CONTEXT]",
		Short: "Find cache-hostile patterns in a Dockerfile and its build context",
		Long: `Lint finds cache-hostile patterns in a Dockerfile and its build context
without building. CONTEXT defaults to the current directory.

Exit status: 0 when no finding violates --fail-on, 1 on errors, 2 when at
least one finding violates --fail-on.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opt.contextArg = "."
			if len(args) == 1 {
				opt.contextArg = args[0]
			}
			opt.format = formatFlag(cmd)
			out := cmd.OutOrStdout()
			return runLint(cmd.Context(), info, opt, out, isCharDevice(out))
		},
	}
	cmd.Flags().StringVarP(&opt.file, "file", "f", "",
		"path to the Dockerfile, relative to the working directory (default CONTEXT/Dockerfile)")
	cmd.Flags().StringArrayVar(&opt.failOn, "fail-on", nil,
		"exit 2 when a finding matches: never, any, severity:<note|warning|error>, code:CBnnn (repeatable, comma-separated; default never)")
	return cmd
}

// runLint implements "cacheblame lint". The report is written to stdout only
// when it was rendered completely; errors leave stdout empty.
func runLint(ctx context.Context, info buildinfo.Info, opt lintOptions, stdout io.Writer, charDevice bool) error {
	if err := checkFormat("lint", opt.format, lintFormats...); err != nil {
		return err
	}
	pol, err := policy.Parse(opt.failOn)
	if err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		cwd = "" // absolute paths are then shown by base name only
	}

	dfPath := opt.file
	if dfPath == "" {
		dfPath = defaultDockerfile(opt.contextArg)
	}
	dfDisplay := redact.DisplayPath(cwd, dfPath)
	src, err := os.ReadFile(dfPath) //nolint:gosec // the user names the Dockerfile to lint
	if err != nil {
		return fmt.Errorf("cannot read Dockerfile %q: %w", dfDisplay, pathlessError(err))
	}
	df, err := dockerfile.Parse(dfDisplay, src)
	if err != nil {
		return err
	}

	ctxDisplay := redact.DisplayPath(cwd, opt.contextArg)
	lookedFor := buildcontext.IgnoreFileCandidates(ctxDisplay, dfDisplay)
	ig, err := loadIgnore(buildcontext.IgnoreFileCandidates(opt.contextArg, dfPath), lookedFor)
	if err != nil {
		return err
	}

	var ctxFS fs.FS
	if fi, err := os.Stat(opt.contextArg); err == nil && fi.IsDir() {
		ctxFS = os.DirFS(opt.contextArg)
	}

	r, err := lint.Run(ctx, lint.Input{
		Dockerfile:      df,
		ContextDir:      ctxDisplay,
		Context:         ctxFS,
		Ignore:          ig,
		IgnoreLookedFor: lookedFor,
	}, lint.Options{Tool: report.Tool{Name: "cacheblame", Version: info.Version}})
	if err != nil {
		return err
	}

	ropt := render.Options{
		Color:       useColor(charDevice, os.Getenv("NO_COLOR")),
		SourceLines: map[string][]string{df.Path: df.Lines},
	}
	if ig != nil {
		ropt.SourceLines[ig.File] = ig.Lines
	}
	var buf bytes.Buffer
	switch opt.format {
	case "json":
		err = render.JSON(&buf, r, ropt)
	case "sarif":
		err = render.SARIF(&buf, r, ropt)
	default:
		err = render.Text(&buf, r, ropt)
	}
	if err != nil {
		return err
	}
	if _, err := buf.WriteTo(stdout); err != nil {
		return err
	}
	if code := policy.ExitCode(r, pol); code != policy.ExitOK {
		// ADR-0014: a non-zero exit always has a message on stderr.
		return &ExitError{Code: code, Err: violationError(r, pol)}
	}
	return nil
}

// violationError summarises how many findings violate the --fail-on policy.
func violationError(r *report.Report, pol policy.Policy) error {
	n := 0
	for _, f := range r.Findings {
		if pol.Violates(f) {
			n++
		}
	}
	if n == 1 {
		return errors.New("1 finding violates --fail-on")
	}
	return fmt.Errorf("%d findings violate --fail-on", n)
}

// defaultDockerfile returns CONTEXT/Dockerfile, or CONTEXT/dockerfile when
// only the lower-case name exists (BuildKit's fallback).
func defaultDockerfile(contextArg string) string {
	p := filepath.Join(contextArg, "Dockerfile")
	if _, err := os.Lstat(p); errors.Is(err, fs.ErrNotExist) {
		lower := filepath.Join(contextArg, "dockerfile")
		if _, err := os.Lstat(lower); err == nil {
			return lower
		}
	}
	return p
}

// loadIgnore loads the first existing file of paths (slash-separated, as
// IgnoreFileCandidates returns them). display holds the matching display
// paths. It returns nil when none exists.
func loadIgnore(paths, display []string) (*buildcontext.Ignore, error) {
	for i, p := range paths {
		data, err := os.ReadFile(filepath.FromSlash(p))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("cannot read ignore file %q: %w", display[i], pathlessError(err))
		}
		return buildcontext.LoadIgnore(display[i], data)
	}
	return nil, nil
}

// pathlessError strips the path from file system errors, which may be
// absolute, and keeps the reason.
func pathlessError(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}
