package redact

import (
	"strings"
	"testing"
)

func TestInstructionMasksValues(t *testing.T) {
	tests := []struct {
		kind, in, want string
	}{
		{"ENV", `ENV A=1 B="x y"`, `ENV A=… B=…`},
		{"ENV", `ENV A 1`, `ENV A …`},
		{"ENV", `ENV A 9.9.9-sentinel more words`, `ENV A …`},
		{"env", `env PATH=$PATH`, `env PATH=$PATH`},
		{"ENV", `ENV PATH=${PATH}`, `ENV PATH=${PATH}`},
		{"ENV", `ENV PATH=/opt/bin:$PATH`, `ENV PATH=…`},
		{"ENV", `ENV V=${V:-c0ffee-sentinel}`, `ENV V=…`},
		{"ENV", `ENV A='q r' \` + "\n" + `    B=c0ffee-sentinel`, `ENV A=… \` + "\n" + `    B=…`},
		{"ENV", `ENV A=x\ y B=2`, `ENV A=… B=…`},
		{"ENV", `ENV A=`, `ENV A=`},
		{"ARG", `ARG V=9.9.9-sentinel`, `ARG V=…`},
		{"ARG", `ARG V`, `ARG V`},
		{"ARG", `ARG A=synthetic-default B`, `ARG A=… B`},
		{"LABEL", `LABEL a=b c=d`, `LABEL a=… c=…`},
		{"LABEL", `LABEL "org.example.v"="9.9.9-sentinel"`, `LABEL "org.example.v"=…`},
		{"LABEL", `LABEL maintainer c0ffee-sentinel`, `LABEL maintainer …`},
		{"RUN", `RUN echo $V`, `RUN echo $V`},
		{"RUN", `RUN echo 9.9.9-sentinel`, `RUN echo 9.9.9-sentinel`},
		{"COPY", `COPY a=b /dst`, `COPY a=b /dst`},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got := Instruction(tt.kind, tt.in)
			if got != tt.want {
				t.Fatalf("Instruction(%q, %q) = %q, want %q", tt.kind, tt.in, got, tt.want)
			}
			if tt.kind != "RUN" {
				for _, s := range []string{"9.9.9-sentinel", "c0ffee-sentinel", "synthetic-default"} {
					if strings.Contains(got, s) {
						t.Fatalf("Instruction(%q, %q) = %q leaks %q", tt.kind, tt.in, got, s)
					}
				}
			}
		})
	}
}
