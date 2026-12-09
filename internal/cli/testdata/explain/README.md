# explain command fixtures

Each directory is a case for `internal/testutil/fakebuildx` (see
`../build/README.md` for the files a case can hold). explain reads:

| File | Reply to |
|---|---|
| `<b>.history.json` | `docker buildx history inspect <ref> --format json` |
| `<b>.provenance.json` | `docker buildx history inspect attachment <ref> <digest>` |
| `<b>.historylogs.rawjson` | `docker buildx history logs <ref> --progress=rawjson` (the replay buildx writes to stderr) |
| `historyls.json` | `docker buildx history ls --format json`, newest first |

The files are copies of the scrubbed captures in `pkg/trace/testdata` (see its
README): `mstage-docker` is `mstage-docker` b1 and b2 (with the rawjson and
metadata files of `../build/mstage-docker`, so that a test can run `build`
first), `fail-docker` is `fail-docker` b1 and `syntax110-docker` is
`syntax110-docker` b1 and b2 with `contexts/unnamed` as its project. Two edits
were made:

- the `Context` of every record is `.`, as buildx prints the context directory
  relative to its working directory, which is the project in the tests;
- `mstage-docker/other.history.json` is a synthetic copy of b1 with another
  id, newer times and the context `../elsewhere`, and `historyls.json` lists it
  first, then b2 and b1, so that the default ref has to skip a newer build of
  another directory.

Before build 2 of `mstage-docker` and `syntax110-docker`, `b.txt` held `bb`.
