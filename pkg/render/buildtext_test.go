package render_test

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/omerozkilic/cacheblame/internal/testutil/golden"
	"github.com/omerozkilic/cacheblame/pkg/render"
	"github.com/omerozkilic/cacheblame/pkg/report"
)

var ansiEscape = regexp.MustCompile("\x1b\\[[0-9;]*m")

func TestBuildTextGolden(t *testing.T) {
	for _, name := range []string{"build-miss", "build-first-run", "build-failed", "build-hit"} {
		t.Run(name, func(t *testing.T) {
			r := textFixture(t, name)
			plain := renderText(t, r, render.Options{})
			golden.Assert(t, filepath.Join("testdata", "text", name+".golden"), []byte(plain))
			if strings.Contains(plain, "\x1b") {
				t.Errorf("output without colour contains an escape sequence:\n%s", plain)
			}
			colored := renderText(t, r, render.Options{Color: true})
			if got := ansiEscape.ReplaceAllString(colored, ""); got != plain {
				t.Errorf("colour output differs from plain output beyond escapes:\n got: %q\nwant: %q", got, plain)
			}
			if len(r.Causes)+len(r.Findings) > 0 && !strings.Contains(colored, "\x1b[36mnote\x1b[0m  \x1b[1mCB") {
				t.Errorf("colour output does not colour the severity and the code:\n%s", colored)
			}
		})
	}
}

func TestBuildTextLintUnchanged(t *testing.T) {
	for _, name := range []string{"clean", "all-codes"} {
		t.Run(name, func(t *testing.T) {
			r := textFixture(t, name)
			if r.Mode != "" {
				t.Fatalf("lint fixture has mode %q", r.Mode)
			}
			got := renderText(t, r, render.Options{})
			golden.Assert(t, filepath.Join("testdata", "text", name+".golden"), []byte(got))
		})
	}
}

// missReport returns a minimal tied miss whose first miss is step 5 in stage
// build, followed by the given re-run steps.
func missReport(rerun ...report.Consequence) *report.Report {
	r := report.New("build", report.Tool{Name: "cacheblame", Version: "dev"})
	r.Mode = "simple"
	r.Status = report.StatusMiss
	r.Inputs.Dockerfile = "Dockerfile"
	r.Baseline = &report.Baseline{Kind: report.BaselinePreviousLocalBuild, TiedBy: report.TiedBySameBuilder}
	r.FirstMiss = &report.StepRef{
		Step: 5, Of: 9, Stage: "build", StageStep: 5, Instruction: "COPY . .",
		Location: report.Location{File: "Dockerfile", Line: 6, EndLine: 6},
	}
	r.Consequences = &report.Consequences{RerunSteps: []int{}}
	stages := []string{"build"}
	for _, c := range rerun {
		r.Consequences.RerunSteps = append(r.Consequences.RerunSteps, c.Step)
		r.Consequences.Steps = append(r.Consequences.Steps, c)
		if c.Stage != stages[len(stages)-1] {
			stages = append(stages, c.Stage)
		}
	}
	r.Consequences.Stages = stages
	r.Finalize()
	return r
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	return lines[len(lines)-1]
}

func TestBuildTextPlurals(t *testing.T) {
	step := func(n int, stage string) report.Consequence {
		return report.Consequence{StepRef: report.StepRef{Step: n, Of: 9, Stage: stage}}
	}
	for _, tc := range []struct {
		r    *report.Report
		want string
	}{
		{missReport(), "re-ran 1 step in 1 stage (5)"},
		{missReport(step(6, "build")), "re-ran 2 steps in 1 stage (5, 6)"},
		{missReport(step(6, "build"), step(8, "runtime")), "re-ran 3 steps in 2 stages (5, 6, 8)"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			if got := lastLine(renderText(t, tc.r, render.Options{})); got != tc.want {
				t.Errorf("last line = %q, want %q", got, tc.want)
			}
		})
	}
	hit := missReport()
	hit.Status = report.StatusHit
	hit.FirstMiss, hit.Consequences = nil, nil
	for n, want := range map[int]string{1: "all 1 step cached", 8: "all 8 steps cached"} {
		hit.Trace = &report.TraceSummary{Source: report.TraceSourceRawJSON, Steps: n, Cached: n}
		if got := renderText(t, hit, render.Options{}); got != want+"\n" {
			t.Errorf("hit = %q, want %q", got, want+"\n")
		}
	}
}

func TestBuildTextLossDurations(t *testing.T) {
	for ms, want := range map[int64]string{
		0:       "under 1s",
		499:     "under 1s",
		500:     "up to 1s",
		38920:   "up to 39s",
		65000:   "up to 1m5s",
		3602000: "up to 1h0m2s",
	} {
		r := missReport()
		r.EstimatedLoss = &report.Loss{Duration: report.FormatDuration(ms), DurationMs: ms, Method: report.LossMethodRerunStepDurations}
		if got, w := lastLine(renderText(t, r, render.Options{})), "re-ran 1 step in 1 stage (5); estimated loss "+want; got != w {
			t.Errorf("%d ms: last line = %q, want %q", ms, got, w)
		}
	}
}

func TestBuildTextBaselineNotTied(t *testing.T) {
	r := textFixture(t, "build-miss")
	r.Baseline.TiedBy = ""
	want := "  compared with the previous build of this target on builder default (4e5f6a7, 2026-12-08 10:15 UTC) (not tied to the imported cache)\n"
	if got := renderText(t, r, render.Options{}); !strings.Contains(got, want) {
		t.Errorf("output lacks %q:\n%s", want, got)
	}
}

// TestBuildTextFailedStepDiffersFromFirstMiss checks that a failed build names
// the step that failed in its headline and the first cache miss on its own
// line when the two differ.
func TestBuildTextFailedStepDiffersFromFirstMiss(t *testing.T) {
	r := textFixture(t, "build-failed")
	r.FirstMiss = &report.StepRef{
		Step: 1, Of: 2, Stage: "stage-0", StageStep: 1, Instruction: "COPY a.txt /",
		Location: report.Location{File: "Dockerfile", Line: 1, EndLine: 1},
	}
	got := renderText(t, r, render.Options{})
	head := strings.SplitN(got, "\n", 3)
	want := []string{
		"build failed at step 2 of 2 (stage stage-0), Dockerfile:2  RUN exit 3",
		"  first cache miss at step 1 of 2 (stage stage-0), Dockerfile:1  COPY a.txt /",
	}
	if head[0] != want[0] || head[1] != want[1] {
		t.Errorf("headline =\n%s\n%s\nwant\n%s\n%s", head[0], head[1], want[0], want[1])
	}

	r.FailedStep = nil
	got = renderText(t, r, render.Options{})
	head = strings.SplitN(got, "\n", 3)
	if head[0] != "build failed" || head[1] != want[1] {
		t.Errorf("without failedStep, headline =\n%s\n%s\nwant\nbuild failed\n%s", head[0], head[1], want[1])
	}
}

// TestBuildTextFirstRunNotRecorded checks that a first run whose build was
// not recorded (--store none, an unwritable store, an unsupported context)
// does not promise a comparison with the next build, and keeps the notice
// that says why.
func TestBuildTextFirstRunNotRecorded(t *testing.T) {
	r := textFixture(t, "build-first-run")
	r.Build.Fingerprint = ""
	r.Notices = []report.Notice{{Kind: report.NoticeNoBaseline, Message: "the store is disabled with --store none"}}
	got := renderText(t, r, render.Options{})
	if head, _, _ := strings.Cut(got, "\n"); head != "no baseline: this build was not recorded, so the next build cannot be compared with it" {
		t.Errorf("headline = %q", head)
	}
	if !strings.Contains(got, "notice: the store is disabled with --store none\n") {
		t.Errorf("output lacks the no-baseline notice:\n%s", got)
	}
}

func TestRerunLineShowsCost(t *testing.T) {
	r := missReport()
	r.EstimatedLoss = &report.Loss{Duration: "PT1M30S", DurationMs: 90_000, Method: "rerun-step-durations"}
	r.EstimatedLoss.Price(0.008, "USD")
	want := "estimated loss up to 1m30s (up to 0.012 USD at 0.008 USD per minute)"
	if got := renderText(t, r, render.Options{}); !strings.Contains(got, want) {
		t.Errorf("text does not contain %q:\n%s", want, got)
	}
	if got := renderMarkdown(t, r); !strings.Contains(got, want) {
		t.Errorf("markdown does not contain %q:\n%s", want, got)
	}
}
