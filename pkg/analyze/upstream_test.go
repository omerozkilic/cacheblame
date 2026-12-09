package analyze

import (
	"testing"

	"github.com/omerozkilic/cacheblame/pkg/report"
)

// upstreamBuilds returns a baseline and a current build with a build stage
// (steps 1-2) whose RUN changed and a runtime stage (steps 3-5) whose step 4
// is downstream.
func upstreamBuilds(downstream string) (icBuild, icBuild) {
	df := func(v string) string {
		return "FROM alpine AS build\nRUN echo " + v + " > /out\nFROM alpine AS runtime\n" + downstream + "\nRUN cat /out\n"
	}
	return icBuild{dockerfile: df("one")}, icBuild{dockerfile: df("two")}
}

// upstreamSpecs: step 2 is the root; step 4 reads steps 3 and 2 and missed
// when downstreamMissed, and step 5 follows it.
func upstreamSpecs(downstreamMissed bool) []vspec {
	return []vspec{
		{step: 1, cached: true, durMs: 10},
		{step: 2, inputs: []int{1}, startMs: 10, durMs: 100},
		{step: 3, cached: true, durMs: 10},
		{step: 4, inputs: []int{3, 2}, cached: !downstreamMissed, startMs: 110, durMs: 10},
		{step: 5, inputs: []int{4}, cached: !downstreamMissed, startMs: 120, durMs: 10},
	}
}

func TestCB101OnlyForObservedDownstreamMiss(t *testing.T) {
	base, cur := upstreamBuilds("COPY --from=build /out /out")

	t.Run("downstream missed", func(t *testing.T) {
		r := run(t, icInput(t, base, cur, upstreamSpecs(true), 2))
		c := oneCause(t, r, "CB101")
		if c.Step != 4 || c.Location != loc(4, "") {
			t.Errorf("cause = step %d at %+v, want step 4 at line 4", c.Step, c.Location)
		}
		if len(c.Related) != 1 || c.Related[0] != loc(2, "upstream-miss") {
			t.Errorf("related = %+v, want line 2 upstream-miss", c.Related)
		}
		if c.Confidence != report.ConfidenceLikely {
			t.Errorf("confidence = %s, want likely", c.Confidence)
		}
		wantEvidence(t, c, `{"upstreamStage":"build","via":"copy-from","upstreamStep":2,"sources":["/out"]}`)
		if c.Summary != "COPY --from=build on line 4 missed because stage build produced different files after its miss at step 2" {
			t.Errorf("summary = %q", c.Summary)
		}
		if got := consequence(t, r, 4).Because; got != (report.Because{Kind: report.BecauseUpstreamStage, Stage: "build", Step: 2, Code: "CB101"}) {
			t.Errorf("step 4 because = %+v", got)
		}
		if oneCause(t, r, "CB100").Step != 2 {
			t.Errorf("CB100 not at the root: %+v", r.Causes)
		}
	})
	t.Run("downstream cached", func(t *testing.T) {
		r := run(t, icInput(t, base, cur, upstreamSpecs(false), 2))
		if cs := causesOf(r, "CB101"); len(cs) != 0 {
			t.Errorf("CB101 causes = %+v, want none: the upstream output was identical", cs)
		}
	})
}

func TestCB101NotWhenOwnInputsChanged(t *testing.T) {
	base, _ := upstreamBuilds("COPY --from=build /out /out")
	_, cur := upstreamBuilds("COPY --from=build /out /copied")
	r := run(t, icInput(t, base, cur, upstreamSpecs(true), 2))
	if cs := causesOf(r, "CB101"); len(cs) != 0 {
		t.Errorf("CB101 causes = %+v, want none: the COPY itself changed", cs)
	}
}

func TestCB101MountFrom(t *testing.T) {
	base, cur := upstreamBuilds("RUN --mount=from=build,source=/out,target=/mnt cat /mnt/out")
	r := run(t, icInput(t, base, cur, upstreamSpecs(true), 2))
	c := oneCause(t, r, "CB101")
	if c.Step != 4 {
		t.Errorf("cause step = %d, want 4", c.Step)
	}
	wantEvidence(t, c, `{"upstreamStage":"build","via":"mount-from","upstreamStep":2,"sources":["/mnt"]}`)
}

func TestFromStageIsConsequenceNotCB101(t *testing.T) {
	df := func(v string) icBuild {
		return icBuild{dockerfile: "FROM alpine AS build\nRUN echo " + v + " > /out\nFROM build AS test\nCOPY --from=build /out /copy\nRUN true\n"}
	}
	// FROM build (step 3) has no vertex; step 4 reads step 2 as its base
	// and as its source.
	specs := []vspec{
		{step: 1, cached: true, durMs: 10},
		{step: 2, inputs: []int{1}, startMs: 10, durMs: 100},
		{step: 4, inputs: []int{2}, startMs: 110, durMs: 10},
		{step: 5, inputs: []int{4}, startMs: 120, durMs: 10},
	}
	r := run(t, icInput(t, df("one"), df("two"), specs, 2))
	if cs := causesOf(r, "CB101"); len(cs) != 0 {
		t.Errorf("CB101 causes = %+v, want none: stage test continues stage build", cs)
	}
	if got := consequence(t, r, 4).Because; got.Kind != report.BecauseUpstreamStage || got.Code != "" {
		t.Errorf("step 4 because = %+v, want upstream-stage without a code", got)
	}
}

// TestCB101RecordedBuild checks CB101 on the recorded multi-stage builds:
// b.txt changed in stage deps (step 7), and COPY --from=deps (step 11)
// missed because the file it copies changed.
func TestCB101RecordedBuild(t *testing.T) {
	for _, c := range captureCases[:3] {
		t.Run(c.name, func(t *testing.T) {
			r := run(t, captureInput(t, c))
			cause := oneCause(t, r, "CB101")
			if cause.Step != 11 || cause.Location.Line != 13 {
				t.Errorf("cause = step %d at %+v, want step 11 at line 13", cause.Step, cause.Location)
			}
			wantEvidence(t, cause, `{"upstreamStage":"deps","via":"copy-from","upstreamStep":7,"sources":["/deps/b.out"]}`)
			if got := consequence(t, r, 11).Because; got.Code != "CB101" {
				t.Errorf("step 11 because = %+v, want code CB101", got)
			}
		})
	}
}
