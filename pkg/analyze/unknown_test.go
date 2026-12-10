package analyze

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/omerozkilic/cacheblame/pkg/dockerfile"
	"github.com/omerozkilic/cacheblame/pkg/report"
)

func TestCB900NoInputChange(t *testing.T) {
	b := icBuild{dockerfile: "FROM alpine\nRUN make\n"}
	r := run(t, icInput(t, b, b, chain(1, 2), 2))
	c := oneCause(t, r, "CB900")
	if c.Step != 2 || c.Location != loc(2, "") || c.Confidence != report.ConfidencePossible || c.Severity != report.SeverityWarning {
		t.Errorf("cause = %+v, want step 2 at line 2, possible warning", c)
	}
	wantEvidence(t, c, `{"reason":"no-input-change"}`)
	if c.Summary == "" {
		t.Error("empty summary")
	}
	if len(r.Causes) != 1 {
		t.Errorf("causes = %+v, want the CB900 only", r.Causes)
	}
	for _, n := range r.Notices {
		if n.Kind == report.NoticeAnalysisIncomplete {
			t.Errorf("notice %+v: the root is explained", n)
		}
	}
}

func TestCB900UnmodelledBuildArg(t *testing.T) {
	df := "FROM alpine\nARG V\nRUN echo $V\n"
	base := icBuild{dockerfile: df, opt: dockerfile.BuildOptions{BuildArgs: map[string]string{"V": "cbsentinel-aaaa"}}}
	cur := icBuild{dockerfile: df, opt: dockerfile.BuildOptions{BuildArgs: map[string]string{"V": "cbsentinel-bbbb"}}}
	r := run(t, icInput(t, base, cur, chain(1, 3), 3))
	c := oneCause(t, r, "CB900")
	if c.Step != 3 {
		t.Errorf("cause step = %d, want 3", c.Step)
	}
	wantEvidence(t, c, `{"reason":"unmodelled-input","inputs":["build-arg"]}`)
	if len(causesOf(r, "CB100")) != 0 {
		t.Errorf("causes = %+v, want no CB100 for a command-line value", r.Causes)
	}
	b, _ := json.Marshal(r)
	if bytes.Contains(b, []byte("cbsentinel")) {
		t.Errorf("report contains a build-arg value: %s", b)
	}
}

func TestCB900NamedContext(t *testing.T) {
	b := icBuild{
		dockerfile: "FROM alpine\nCOPY --from=extra /f /f\n",
		opt:        dockerfile.BuildOptions{NamedContexts: []string{"extra"}},
	}
	r := run(t, icInput(t, b, b, chain(1, 2), 2))
	c := oneCause(t, r, "CB900")
	wantEvidence(t, c, `{"reason":"unmodelled-input","inputs":["named-context"]}`)
}

func TestCB900NotComparable(t *testing.T) {
	b := icBuild{dockerfile: "FROM alpine\nRUN make\n"}
	in := icInput(t, b, b, chain(1, 2), 2)
	in.Baseline.Baseline.DigestKey.ID = "k1:other"
	r := run(t, in)
	wantEvidence(t, oneCause(t, r, "CB900"), `{"reason":"unmodelled-input","inputs":["not-comparable"]}`)
}

func TestCB900OnlyWhenNothingElseExplains(t *testing.T) {
	base := icBuild{dockerfile: "FROM alpine\nRUN make\nRUN make install\n"}
	cur := icBuild{dockerfile: "FROM alpine\nRUN make all\nRUN make install\n"}
	r := run(t, icInput(t, base, cur, chain(1, 2, 3), 2))
	if cs := causesOf(r, "CB900"); len(cs) != 0 {
		t.Errorf("CB900 causes = %+v, want none: CB100 explains the root", cs)
	}
	if len(causesOf(r, "CB100")) != 1 {
		t.Errorf("causes = %+v, want one CB100", r.Causes)
	}
	if fallbackRule != (unknownRule{}) {
		t.Errorf("fallbackRule = %#v, want unknownRule", fallbackRule)
	}
}

func TestCB900BindMountFromContext(t *testing.T) {
	tests := []struct {
		name, run string
		bind      bool
	}{
		{"type bind", "RUN --mount=type=bind,source=app,target=/src cat /src/a.txt", true},
		{"default type", "RUN --mount=target=/src cat /src/a.txt", true},
		{"bind from stage", "RUN --mount=type=bind,from=tools,target=/t cat /t/x", false},
		{"cache mount", "RUN --mount=type=cache,target=/root/.cache make", false},
		{"no mount", "RUN make", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := icBuild{dockerfile: "FROM alpine\n" + tt.run + "\n"}
			r := run(t, icInput(t, b, b, chain(1, 2), 2))
			c := oneCause(t, r, "CB900")
			wantEvidence(t, c, `{"reason":"no-input-change"}`)
			mentions := strings.Contains(c.Summary, "--mount=type=bind")
			if mentions != tt.bind {
				t.Errorf("summary %q mentions the bind mount: %t, want %t", c.Summary, mentions, tt.bind)
			}
			if pruned := strings.Contains(c.Summary, "pruned"); !pruned {
				t.Errorf("summary %q no longer mentions a pruned cache", c.Summary)
			}
		})
	}
}
