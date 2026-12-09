# Trace fixture capture

`capture.sh` records the BuildKit progress streams, history records, provenance
attachments, history log replays and history lists that the `pkg/trace` tests
replay, and scrubs them so that they hold only synthetic values.

It runs the commands of design Appendix A
([docs/plans/v0.2-design.md](../../docs/plans/v0.2-design.md#appendix-a-reproducing-the-research))
with `--build-arg CB_ARG=synthetic-1` and then the scrub rules of
[pkg/trace/testdata/README.md](../../pkg/trace/testdata/README.md#scrub-rules).

## Requirements

- docker buildx v0.39.0 and a running Docker Engine;
- `jq`;
- network access for the builder to pull `moby/buildkit:v0.35.1` and the base
  images of the context.

The builder (`cb-dc` by default) is created on first use with the
`docker-container` driver and BuildKit v0.35.1. Remove it with
`docker buildx rm cb-dc` to start from an empty history.

## Usage

```
# two builds of a copy of the context; b.txt changes before build 2
hack/trace-fixtures/capture.sh build <case> <context-dir> [docker buildx build flags...]

# the builder's `docker buildx history ls --format json`
hack/trace-fixtures/capture.sh historyls <case>
```

Output goes to `pkg/trace/testdata/<case>/` and
`pkg/trace/testdata/historyls/<case>.json`; set `CB_OUT` to write elsewhere.
The other settings (`CB_BUILDER`, `CB_BUILDKIT_IMAGE`, `CB_BUILDKITD_CONFIG`,
`CB_REGISTRY`, `CB_CACHE_DIR`) are described at the top of the script.

`testdata/historyls/mstage-fail-dc.json` was recorded on a fresh builder with:

```
CB_OUT=<scratch> hack/trace-fixtures/capture.sh build mstage pkg/trace/testdata/contexts/mstage
CB_OUT=<scratch> hack/trace-fixtures/capture.sh build fail pkg/trace/testdata/contexts/fail
hack/trace-fixtures/capture.sh historyls mstage-fail-dc
```

## After a capture

The scrub replaces only the values it knows: the temporary context directory,
the metadata file path, `$HOME`, engine build paths in stack traces and, when
set, the registry prefix and the local cache directory. Always run

```
go test ./pkg/trace/ -run TestFixturesAreScrubbed
```

and review the diff before committing. Add any new capture-time name to the
forbidden strings of `pkg/trace/testdata/README.md`.
