# SARIF sandbox

An end-to-end check that GitHub code scanning accepts cacheblame's SARIF and
shows each code as an alert on the right file and line. It runs in the public
sandbox repository
[`omerozkilic/cacheblame-sarif-demo`](https://github.com/omerozkilic/cacheblame-sarif-demo),
not in this repository, so that the test alerts never appear in cacheblame's
own Security tab.

## Files

| File | Copied to the sandbox as | Purpose |
|---|---|---|
| `expected-alerts.json` | `expected-alerts.json` | One alert per code: the scenario, rule, file path and start line it must appear on. |
| `sarif-smoke.yml` | `.github/workflows/sarif-smoke.yml` | Lints each fixture, uploads the SARIF and verifies the alerts. |
| `sync.sh` | — | Populates a sandbox checkout. |

The fixtures are the scenarios under `testdata/scenarios/lint/` that
`expected-alerts.json` names, copied to `fixtures/<scenario>/` without
`scenario.json` and `expected.json`. A nested `.git` cannot be committed, so
`_dot_git` becomes `dot_git`; the CB010 entry therefore uses a candidate other
than `.git`.

`go test ./internal/scenario/ -run Sandbox` checks that every registered code
has an entry, that each entry matches its scenario's `expected.json`, that the
command the workflow runs produces that SARIF result on the sandbox layout,
and that the workflow's matrix lists exactly the scenarios of
`expected-alerts.json`.

## The workflow

`sarif-smoke` runs on `workflow_dispatch` (input `version`, default `latest`)
and on `repository_dispatch` of type `cacheblame-release`, which the `release`
workflow of this repository sends with the release tag as
`client_payload.version` (when the `SARIF_SANDBOX_TOKEN` secret is set).

- `upload` (one job per scenario) installs cacheblame with
  `go install github.com/omerozkilic/cacheblame/cmd/cacheblame@<version>`, runs
  `cacheblame lint --format sarif -f fixtures/<s>/Dockerfile fixtures/<s>` from
  the repository root and uploads the log with `upload-sarif`, waiting for
  processing. Each log has its own `automationDetails.id`, so the uploads do
  not replace each other.
- `verify` lists the open alerts of tool `cacheblame` and fails unless every
  entry of `expected-alerts.json` matches an alert's rule, path and start line.

## Updating the sandbox

After a change to any of these files or to a listed scenario is merged:

```sh
git clone https://github.com/omerozkilic/cacheblame-sarif-demo ../cacheblame-sarif-demo
hack/sarif-sandbox/sync.sh ../cacheblame-sarif-demo
cd ../cacheblame-sarif-demo
git add -A
git commit -m "chore: sync fixtures from cacheblame"
git push
```

Then run the workflow for the latest commit on `main`:

```sh
version=$(go list -m -json github.com/omerozkilic/cacheblame@main | jq -r .Version)
gh workflow run sarif-smoke.yml -R omerozkilic/cacheblame-sarif-demo -f version="$version"
gh run watch -R omerozkilic/cacheblame-sarif-demo \
  "$(gh run list -R omerozkilic/cacheblame-sarif-demo -w sarif-smoke.yml -L 1 --json databaseId -q '.[0].databaseId')"
```

`verify` must pass, and the sandbox's Security tab shows one alert per code.
