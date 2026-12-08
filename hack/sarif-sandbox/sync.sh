#!/usr/bin/env bash
# Populates a checkout of the SARIF sandbox repository
# (omerozkilic/cacheblame-sarif-demo) from this repository: the scenarios
# listed in expected-alerts.json, the sarif-smoke workflow and
# expected-alerts.json itself. See README.md.
set -euo pipefail

if [ "$#" -ne 1 ]; then
  echo "usage: $0 <sandbox checkout>" >&2
  exit 2
fi

here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../.." && pwd)
scenarios_dir="$repo/testdata/scenarios/lint"
sandbox=$1

if [ ! -d "$sandbox/.git" ]; then
  echo "$sandbox is not a git checkout" >&2
  exit 1
fi

scenarios=$(grep -o '"scenario": *"[^"]*"' "$here/expected-alerts.json" | sed 's/.*"\([^"]*\)"$/\1/' | sort -u)
if [ -z "$scenarios" ]; then
  echo "no scenarios in expected-alerts.json" >&2
  exit 1
fi

rm -rf "$sandbox/fixtures"
mkdir -p "$sandbox/fixtures" "$sandbox/.github/workflows"
for s in $scenarios; do
  case "$s" in
    CB[0-9][0-9][0-9]-*) ;;
    *) echo "unexpected scenario name: $s" >&2; exit 1 ;;
  esac
  if [ ! -d "$scenarios_dir/$s" ]; then
    echo "no such scenario: $s" >&2
    exit 1
  fi
  cp -R "$scenarios_dir/$s" "$sandbox/fixtures/$s"
  # Only the project under test, as the scenario runner sees it.
  rm -f "$sandbox/fixtures/$s/scenario.json" "$sandbox/fixtures/$s/expected.json"
  # A nested .git cannot be committed; the scenarios store it as _dot_git
  # and the sandbox as dot_git.
  find "$sandbox/fixtures/$s" -depth -type d -name _dot_git -execdir mv _dot_git dot_git \;
done

cp "$here/sarif-smoke.yml" "$sandbox/.github/workflows/sarif-smoke.yml"
cp "$here/expected-alerts.json" "$sandbox/expected-alerts.json"
echo "synced into $sandbox:" $scenarios
