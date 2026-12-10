# build command fixtures

Each directory is a case for `internal/testutil/fakebuildx`, which replays it
instead of running docker:

| File | Reply to |
|---|---|
| `scenario.json` | `docker buildx inspect` (builder) and the exit code of each build |
| `project/` | the build context the tests copy to a temporary working directory |
| `<b>.rawjson` | the stderr of `docker buildx build --progress=rawjson` |
| `<b>.meta.json` | the metadata file buildx writes (absent for a failed build) |
| `<b>.history.json` | `docker buildx history inspect <ref> --format json` |
| `<b>.provenance.json` | `docker buildx history inspect attachment <ref> <digest>` |

The files are copies of the scrubbed captures in `pkg/trace/testdata` (see its
README): `mstage-docker` is `mstage-docker` b1 and b2 plus `nochange-docker/b3.rawjson`
(a build where every step was cached), `fail-docker` is `fail-docker` b1. The
metadata files have no `buildx.build.provenance` key, as buildx writes them
with `BUILDX_METADATA_PROVENANCE=disabled`. Before build 2, `b.txt` held `bb`.
