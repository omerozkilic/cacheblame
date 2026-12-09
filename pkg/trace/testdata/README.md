# pkg/trace test fixtures

Recorded BuildKit progress streams, history records, provenance attachments and
history log replays. They are replayed by the `pkg/trace` tests (and, from
later v0.2 tasks, by the history, provenance, mapping and miss-root tests).

## Provenance of the captures

Captured once during the v0.2 research (design Appendix A) with:

- Docker Engine 29.9.3, docker buildx v0.39.0;
- `docker` driver: BuildKit v0.34.2 (Dockerfile frontend 1.28.0);
- `docker-container` driver: BuildKit v0.35.1 (Dockerfile frontend 1.29.0);
- one `docker-container` builder on BuildKit v0.27.0 (`mstage-bk0270`).

Per build:

```
docker buildx build --builder <b> --progress=rawjson --metadata-file meta.json \
  --build-arg CB_ARG=synthetic-1 -o type=cacheonly [extra flags] <ctx> 2> bN.rawjson
ref=$(jq -r '."buildx.build.ref"' meta.json)
docker buildx history inspect --builder <b> "${ref##*/}" --format json > bN.history.json
docker buildx history inspect attachment --builder <b> "${ref##*/}" <provenance digest> > bN.provenance.json
docker buildx history logs --builder <b> "${ref##*/}" --progress=rawjson 2> bN.historylogs.rawjson
```

`bN.cmdline` is the exact build command. Build 1 is the baseline; before build 2
`b.txt` changed. The metadata files were written without
`BUILDX_METADATA_PROVENANCE=disabled`, so they hold the metadata provenance and
the live streams end with a `resolving provenance for metadata file` vertex that
the history replays do not have.

The only build-arg value is `synthetic-1`; the only ARG default is
`synthetic-default`.

## Cases

| Directory | Context | What it covers |
|---|---|---|
| `mstage-docker`, `mstage-dc` | `contexts/mstage` | multi-stage, `docker` and `docker-container` drivers, SLSA v1 provenance, shared `FROM` vertex |
| `mstage-bk0270` | `contexts/mstage` | BuildKit v0.27.0, SLSA v0.2 provenance, `--build-context` replacing a `FROM` |
| `nosyntax-docker` | `contexts/nosyntax` | unnamed stages, duplicate instructions, heredoc |
| `syntax110-docker` | `contexts/unnamed` | `# syntax=` gateway frontend (zero `digestMapping` hits) |
| `target386-docker` | `contexts/mstage` | `--target deps`, `--platform linux/386` |
| `fail-docker` | `contexts/fail` | failed `RUN`, canceled siblings, no metadata file, history `Error`; the non-JSON code frame and `ERROR:` lines of buildx stderr are in `b1.rawjson` |
| `noprov-docker` | `contexts/mstage` | `--provenance=false` (history still has provenance) |
| `nochange-docker` | `contexts/mstage` | `b3.rawjson`: a third build with no change after a two-build pair on the `docker` driver (every step cached) |
| `historyls` | `contexts/mstage`, `contexts/fail` | `docker buildx history ls --format json` of a fresh `docker-container` builder (BuildKit v0.35.1) after two `mstage` and two failing `fail` builds, newest first (`hack/trace-fixtures/capture.sh historyls`) |
| `cacheimport` | `contexts/mstage` | present, missing and corrupt registry and local cache imports (`docker-*`: `docker` driver, others: `docker-container`); `WARNING:` lines; `export*.rawjson` are the builds that exported the caches |

New captures are recorded with `hack/trace-fixtures/capture.sh`, which runs the
commands of design Appendix A and applies the scrub rules below.

The files in `contexts/` are the Dockerfiles and ignore files used for the
captures. The small text files were rewritten: at capture time they held random
nonces.

Local-conversion outputs and match notes from the research are not included.

## Scrub rules

Applied to every file before it was committed. Base64 strings (rawjson
`logs[].data`, history `Error.Stack` and `Error.Sources`, provenance source data)
were decoded, scrubbed and re-encoded.

| Capture-time value | Replaced by |
|---|---|
| builder names (docker-container v0.35.1, v0.27.0 and the fresh cache-import builder) | `cb-dc`, `cb-old`, `cb-fresh` (node names gain a `0` suffix) |
| local registry `localhost:<port>/<prefix>/` (also URL-encoded) | `localhost:5000/cb/` |
| context paths | `ctx/<case>`; history `Name` is `<case>` |
| absolute host paths of local cache directories | `/cache/<name>` |
| `--metadata-file` paths in `.cmdline` | `meta.json` |
| Docker Engine build paths in history stack traces | `engine/…` |

`TestFixturesAreScrubbed` walks this directory, decodes base64 strings and fails
on absolute host paths, multi-level `/tmp` paths, session identifiers, proxy
settings, e-mail-like strings, `localhost` ports other than 5000, build-arg values
other than `synthetic-1` and the strings below.

### Forbidden strings

Capture-time names that must never reappear (one per line, checked by
`TestFixturesAreScrubbed`; this file itself is exempt from this list):

- `cbspike`
- `cbtrace-`
- `buildx_buildkit_`

## Size

About 860 KB in total (`cacheimport` about 250 KB, every other case at most
115 KB).
