#!/usr/bin/env bash
# Re-fetch the vendored DoD corpus fixtures (testdata/corpus) from their
# upstream repositories at the commits pinned in each SOURCE.json.
#
# Usage: hack/corpus-refresh.sh [testdata/corpus/<owner>__<repo> ...]
#
# With no arguments every fixture is refreshed. For each fixture the script
# downloads, from https://raw.githubusercontent.com/<repository>/<commit>/:
#   <path>         -> Dockerfile
#   <ignoreFile>   -> .dockerignore  (only when SOURCE.json lists one)
#   <licenseFile>  -> LICENSE
#   <noticeFile>   -> NOTICE         (only when SOURCE.json lists one)
# It never touches SOURCE.json or expected.json. To move a fixture to a newer
# upstream commit, edit "commit" and "fetched" in SOURCE.json, run this
# script, then regenerate the golden report:
#   go test ./internal/scenario/ -run Corpus -update
# and review the diff.
#
# Requires curl and jq.
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
corpus="$root/testdata/corpus"

for tool in curl jq; do
	command -v "$tool" >/dev/null || { echo "corpus-refresh: $tool is required" >&2; exit 1; }
done

if [ "$#" -gt 0 ]; then
	dirs=("$@")
else
	dirs=("$corpus"/*/)
fi

# fetch <repository> <commit> <upstream path> <destination>
fetch() {
	curl -fsSL --retry 3 -o "$4" "https://raw.githubusercontent.com/$1/$2/$3"
}

for dir in "${dirs[@]}"; do
	dir="${dir%/}"
	src="$dir/SOURCE.json"
	[ -f "$src" ] || { echo "corpus-refresh: $src not found" >&2; exit 1; }

	repository="$(jq -er '.repository' "$src")"
	commit="$(jq -er '.commit' "$src")"
	path="$(jq -er '.path' "$src")"
	license="$(jq -er '.licenseFile' "$src")"
	ignore="$(jq -r '.ignoreFile // empty' "$src")"
	notice="$(jq -r '.noticeFile // empty' "$src")"

	tmp="$(mktemp -d)"
	trap 'rm -rf "$tmp"' EXIT
	fetch "$repository" "$commit" "$path" "$tmp/Dockerfile"
	fetch "$repository" "$commit" "$license" "$tmp/LICENSE"
	[ -z "$ignore" ] || fetch "$repository" "$commit" "$ignore" "$tmp/.dockerignore"
	[ -z "$notice" ] || fetch "$repository" "$commit" "$notice" "$tmp/NOTICE"

	rm -f "$dir/Dockerfile" "$dir/.dockerignore" "$dir/LICENSE" "$dir/NOTICE"
	cp "$tmp"/Dockerfile "$tmp"/LICENSE "$dir/"
	[ ! -f "$tmp/.dockerignore" ] || cp "$tmp/.dockerignore" "$dir/"
	[ ! -f "$tmp/NOTICE" ] || cp "$tmp/NOTICE" "$dir/"
	rm -rf "$tmp"
	trap - EXIT

	echo "corpus-refresh: $(basename "$dir") <- $repository@$commit"
done
