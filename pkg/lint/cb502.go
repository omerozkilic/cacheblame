package lint

import (
	"encoding/json"

	"github.com/omerozkilic/cacheblame/pkg/dockerfile"
	"github.com/omerozkilic/cacheblame/pkg/report"
)

// cb502 reports registry images referenced by FROM or COPY --from without a
// digest (design §3, D7–D10). References are shown as written, never
// expanded (D8).
type cb502 struct{}

func (cb502) Code() string { return "CB502" }

func (cb502) Check(in *Input) []report.Finding {
	df := in.Dockerfile
	var out []report.Finding
	for i := range df.Stages {
		st := &df.Stages[i]
		if f, ok := unpinned(st.Base, "FROM ", df.Path, st.Location); ok {
			out = append(out, f)
		}
		for j := range st.Instructions {
			ins := &st.Instructions[j]
			if ins.Copy == nil || ins.Copy.From == "" {
				continue
			}
			ref := df.ResolveRef(ins.Copy.From, st.Index)
			if f, ok := unpinned(ref, "COPY --from=", df.Path, ins.Location); ok {
				out = append(out, f)
			}
		}
	}
	return out
}

// unpinned returns the CB502 finding for ref, located at rg, when ref is a
// registry image without a digest. prefix introduces the reference in the
// summary.
func unpinned(ref dockerfile.BaseRef, prefix, file string, rg dockerfile.Range) (report.Finding, bool) {
	if ref.Kind != dockerfile.BaseImage || ref.Pinned() {
		return report.Finding{}, false
	}
	sev, tag := report.SeverityNote, "other"
	switch ref.TagKind() {
	case dockerfile.TagNone:
		sev, tag = report.SeverityWarning, "none"
	case dockerfile.TagLatest:
		sev, tag = report.SeverityWarning, "latest"
	}
	f := newFinding("CB502", sev, *rangeLocation(file, rg))
	f.Summary = prefix + ref.Raw + " is not pinned by digest; the tag can move to a new image and invalidate the cache"
	ev, err := json.Marshal(struct {
		Reference string `json:"reference"`
		TagKind   string `json:"tagKind"`
	}{ref.Raw, tag})
	if err != nil {
		panic(err) // cannot happen: strings always encode
	}
	f.Evidence = ev
	f.Fix = &report.Fix{
		Kind: report.FixPinBaseImage,
		Description: "Pin the image by digest: run docker buildx imagetools inspect " + ref.Raw +
			" --format '{{json .Manifest.Digest}}' and write the reference as image:tag@sha256:<digest>",
	}
	return f, true
}
