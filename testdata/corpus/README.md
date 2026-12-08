# DoD corpus

Real Dockerfiles from open-source projects, plus cacheblame's own
`Dockerfile.release`, vendored at pinned upstream commits. They prove that
`cacheblame lint` runs on real-world files without crashing and that its
output stays stable (ROADMAP v0.1 Definition of Done; design Appendix A, D28).
Rule positives and negatives are covered by the scenario catalog in
`testdata/scenarios/lint/`, not here.

```sh
go test ./internal/scenario/ -run Corpus
```

## Layout

```text
<owner>__<repo>/
  Dockerfile      the upstream Dockerfile, unmodified
  .dockerignore   the upstream ignore file, when the upstream build uses one
  LICENSE         the upstream licence
  NOTICE          the upstream NOTICE file, when the repository has one
  SOURCE.json     where the files come from
  expected.json   golden report of `cacheblame lint --format json .`
```

`SOURCE.json`:

```json
{
  "repository": "owner/repo",
  "path": "path/to/Dockerfile",
  "commit": "<full commit SHA>",
  "licence": "<SPDX identifier>",
  "fetched": "YYYY-MM-DD",
  "ignoreFile": "upstream path of the ignore file (optional)",
  "licenseFile": "upstream path of the licence file",
  "noticeFile": "upstream path of the NOTICE file (optional)"
}
```

## Tests

`internal/scenario/corpus_test.go`:

- `TestCorpus` changes into each fixture directory, runs `cacheblame lint
  --format json .` in-process and expects exit code 0, an empty stderr, a
  schema-valid report and stdout equal to `expected.json`.
- `TestCorpusExpectations` pins what the fixtures were chosen for (for
  example: no CB503 for Airflow's late volatile ARGs, no CB502 for
  Home Assistant's unresolvable `FROM ${BUILD_FROM}`, no findings for
  cacheblame's own Dockerfile).
- `TestCorpusGoldensHaveNoArgValues` and `TestCorpusReportsHideArgValues`
  check that no `ARG` default value reaches a report: the first scans the
  goldens, the second replaces every default with a sentinel and lints the
  result in every output format.
- `TestCorpusSources` checks `SOURCE.json`, the vendored files and the
  licence allow-list.

## Degraded context

The build context of a fixture is its own directory, which holds no source
tree. Context-dependent checks therefore see almost nothing: CB010 finds no
candidate paths, and the CB500 manifest lookup and the CB501 candidate list
find no files. Findings in the goldens come mostly from the Dockerfile
alone (CB502, CB503, CB501 when there is no ignore file).

## Licences

Only projects under licences compatible with Apache-2.0 are vendored
(Apache-2.0, MIT, BSD-2-Clause, BSD-3-Clause, ISC; ADR-0004). Projects under
AGPL, BUSL or other source-available licences are never added. Each fixture
keeps the upstream `LICENSE` (and `NOTICE`, when there is one) next to the
vendored files for attribution. The vendored files remain under their
upstream licences.

## Refreshing

`hack/corpus-refresh.sh` re-downloads the Dockerfile, ignore file, licence
and NOTICE of every fixture (or of the fixture directories given as
arguments) from `raw.githubusercontent.com` at the commit in `SOURCE.json`.
It needs `curl` and `jq` and never touches `SOURCE.json` or `expected.json`.

To move a fixture to a newer upstream commit:

1. Edit `commit` and `fetched` in its `SOURCE.json` (and `ignoreFile`,
   `licenseFile` or `noticeFile` if upstream renamed or added them).
2. Run `hack/corpus-refresh.sh testdata/corpus/<owner>__<repo>`.
3. Run `go test ./internal/scenario/ -run Corpus -update` and review the
   diff of `expected.json` for false positives before committing.
