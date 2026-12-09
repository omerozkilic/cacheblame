#!/usr/bin/env bash
# Record pkg/trace fixtures with the commands of design Appendix A and scrub
# them with the rules of pkg/trace/testdata/README.md. See README.md next to
# this script.
#
# Usage:
#   hack/trace-fixtures/capture.sh build <case> <context-dir> [docker buildx build flags...]
#       Two builds of a copy of <context-dir> (b.txt changes before build 2, if
#       it exists). Writes <out>/<case>/b{1,2}.{cmdline,rawjson,meta.json,
#       history.json,provenance.json,historylogs.rawjson}.
#   hack/trace-fixtures/capture.sh historyls <case>
#       Writes `docker buildx history ls --format json` of the builder to
#       <out>/historyls/<case>.json.
#
# Environment:
#   CB_OUT              output directory (default: pkg/trace/testdata)
#   CB_BUILDER          builder name (default: cb-dc, created on first use with
#                       the docker-container driver and CB_BUILDKIT_IMAGE)
#   CB_BUILDKIT_IMAGE   BuildKit image (default: moby/buildkit:v0.35.1)
#   CB_BUILDKITD_CONFIG optional buildkitd.toml for a newly created builder
#   CB_REGISTRY         local registry prefix used by the build flags, such as
#                       localhost:18132/x; rewritten to localhost:5000/cb
#   CB_CACHE_DIR        directory of local cache imports/exports; rewritten to
#                       /cache
#
# Pinned versions of the recorded fixtures: docker buildx v0.39.0, BuildKit
# v0.35.1 (docker-container driver). Requires docker, jq and a running daemon.
# Always run `go test ./pkg/trace/ -run TestFixturesAreScrubbed` afterwards and
# review the diff: the scrub only knows the values listed above.
set -euo pipefail

root="$(cd "$(dirname "$0")/../.." && pwd)"
out="${CB_OUT:-$root/pkg/trace/testdata}"
builder="${CB_BUILDER:-cb-dc}"
image="${CB_BUILDKIT_IMAGE:-moby/buildkit:v0.35.1}"

for tool in docker jq; do
	command -v "$tool" >/dev/null || { echo "capture: $tool is required" >&2; exit 1; }
done

usage() {
	sed -n '6,13p' "$0" | sed 's/^# \{0,1\}//' >&2
	exit 2
}

ensure_builder() {
	docker buildx inspect "$builder" >/dev/null 2>&1 && return
	local args=(--name "$builder" --driver docker-container --driver-opt "image=$image" --bootstrap)
	[ -n "${CB_BUILDKITD_CONFIG:-}" ] && args+=(--buildkitd-config "$CB_BUILDKITD_CONFIG")
	docker buildx create "${args[@]}" >/dev/null
}

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# rules prints the [regex, replacement] pairs of the scrub as JSON. Paths are
# made of [A-Za-z0-9/._-] (mktemp, checkouts), so escaping "." is enough.
rules() {
	local reg="${CB_REGISTRY:-}" cache="${CB_CACHE_DIR:-}"
	jq -n --arg work "${work//./\\.}" --arg home "${HOME//./\\.}" \
		--arg reg "${reg//./\\.}" --arg cache "${cache//./\\.}" '
		[
		  ["--metadata-file \\S+", "--metadata-file meta.json"],
		  [$work + "/ctx/", "ctx/"],
		  [$work, "ctx"],
		  (if $reg != "" then
		     [$reg + "/", "localhost:5000/cb/"],
		     [($reg | sub(":"; "%3A")) + "/", "localhost%3A5000/cb/"]
		   else empty end),
		  (if $cache != "" then [$cache, "/cache"] else empty end),
		  ["/[^\\s\"\\\\]*/engine/", "engine/"],
		  [$home, "~"]
		]'
}

# scrub rewrites one recorded file: JSON documents (.json) as a whole, every
# other file line by line (JSON lines are walked, other lines are text). Base64
# strings are decoded, scrubbed and re-encoded.
scrub() {
	local src=$1 dst=$2
	local prog='
		def text: reduce $rules[] as $r (.; gsub($r[0]; $r[1]));
		def b64: if test("^[A-Za-z0-9+/]{16,}={0,2}$") and (length % 4 == 0)
		         then ((try @base64d catch null) as $d
		               | if $d != null and ($d | text) != $d then ($d | text | @base64) else . end)
		         else . end;
		def doc: walk(if type == "string" then (b64 | text) else . end);'
	mkdir -p "$(dirname "$dst")"
	if [[ "$src" == *.json ]] && jq -e . "$src" >/dev/null 2>&1; then
		jq --indent 2 --argjson rules "$(rules)" "$prog doc" "$src" >"$dst"
	else
		jq -R -r --argjson rules "$(rules)" \
			"$prog . as \$l | try (fromjson | doc | tojson) catch (\$l | text)" "$src" >"$dst"
	fi
}

newest_ref() {
	docker buildx history ls --builder "$builder" --format json | head -n 1 | jq -r '.ref | split("/") | last'
}

capture_build() {
	local case=$1 ctx=$2
	shift 2
	[ -d "$ctx" ] || { echo "capture: $ctx is not a directory" >&2; exit 2; }
	ensure_builder
	mkdir -p "$work/ctx" "$work/raw"
	cp -R "$ctx" "$work/ctx/$case"
	local c="$work/ctx/$case" i rc ref att
	for i in 1 2; do
		if [ "$i" = 2 ] && [ -f "$c/b.txt" ]; then
			echo "b changed" >"$c/b.txt"
		fi
		local cmd=(docker buildx build --builder "$builder" --progress=rawjson
			--metadata-file "$work/raw/b$i.meta.json" --build-arg CB_ARG=synthetic-1
			-o type=cacheonly "$@" "$c")
		echo "${cmd[*]}" >"$work/raw/b$i.cmdline"
		rc=0
		(cd "$work" && BUILDX_METADATA_PROVENANCE=disabled "${cmd[@]}" 2>"$work/raw/b$i.rawjson" >/dev/null) || rc=$?
		echo "capture: $case build $i exited $rc" >&2
		ref=""
		[ -s "$work/raw/b$i.meta.json" ] && ref=$(jq -r '."buildx.build.ref" // "" | split("/") | last' "$work/raw/b$i.meta.json")
		[ -n "$ref" ] || ref=$(newest_ref)
		docker buildx history inspect --builder "$builder" "$ref" --format json >"$work/raw/b$i.history.json"
		att=$(jq -r '[.Attachments[]? | select(.Type | startswith("https://slsa.dev/provenance/")) | .Digest][0] // ""' "$work/raw/b$i.history.json")
		[ -n "$att" ] && docker buildx history inspect attachment --builder "$builder" "$ref" "$att" >"$work/raw/b$i.provenance.json"
		docker buildx history logs --builder "$builder" "$ref" --progress=rawjson 2>"$work/raw/b$i.historylogs.rawjson" >/dev/null || true
	done
	local f
	for f in "$work"/raw/*; do
		scrub "$f" "$out/$case/$(basename "$f")"
	done
	echo "capture: wrote $out/$case" >&2
}

capture_historyls() {
	local case=$1
	ensure_builder
	mkdir -p "$work/raw"
	docker buildx history ls --builder "$builder" --format json >"$work/raw/historyls.jsonl"
	scrub "$work/raw/historyls.jsonl" "$out/historyls/$case.json"
	echo "capture: wrote $out/historyls/$case.json" >&2
}

[ $# -ge 2 ] || usage
mode=$1
shift
case "$mode" in
build)
	[ $# -ge 2 ] || usage
	capture_build "$@"
	;;
historyls)
	[ $# -eq 1 ] || usage
	capture_historyls "$1"
	;;
*) usage ;;
esac
