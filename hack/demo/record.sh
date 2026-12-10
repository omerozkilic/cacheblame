#!/usr/bin/env bash
# Re-records docs/assets/demo.gif with VHS (https://github.com/charmbracelet/vhs)
# as a real terminal session. The committed GIF replays the real output of
# these two builds as text; run this script to replace it with a recording.
# Needs vhs, ttyd, ffmpeg, a running Docker daemon with buildx, and cacheblame
# on the PATH. Nothing from your machine appears in the recording: the demo
# project is copied to a temporary directory, HOME and the state and cache
# directories point there too, and the prompt is a plain "$ ".
set -euo pipefail

root="$(cd "$(dirname "$0")/../.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

cp -R "$root/hack/demo/project" "$work/project"
mkdir -p "$work/docs/assets" "$work/home"
cp "$root/hack/demo/demo.tape" "$work/demo.tape"

(
  cd "$work"
  export HOME="$work/home" XDG_STATE_HOME="$work/home/state" XDG_CACHE_HOME="$work/home/cache"
  vhs demo.tape
)

cp "$work/docs/assets/demo.gif" "$root/docs/assets/demo.gif"
size=$(wc -c <"$root/docs/assets/demo.gif")
echo "wrote docs/assets/demo.gif ($size bytes); review it frame by frame before committing"
if [ "$size" -gt 2097152 ]; then
  echo "warning: the GIF is larger than 2 MB; shorten the sleeps in demo.tape" >&2
fi
