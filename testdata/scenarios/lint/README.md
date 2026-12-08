# Lint scenarios

Each directory here is a small project that drives `cacheblame lint` end to
end. `internal/scenario` runs one subtest per directory:

```sh
go test ./internal/scenario/
```

## Layout

```text
<CODE>-<kebab-description>/
  scenario.json   what to run and the expected exit code
  expected.json   golden stdout (the report)
  Dockerfile      the project under test, plus any context files
  _dot_git/       stands in for .git (see below)
```

`scenario.json`:

```json
{
  "description": "What the scenario shows, in one sentence.",
  "args": ["lint", "--format", "json", "."],
  "exitCode": 0
}
```

The runner copies the directory to a temporary directory (without
`scenario.json` and `expected.json`), changes into it, runs `cacheblame` with
`args`, and checks the exit code, an empty stderr and stdout against
`expected.json`. JSON reports are also validated against the report schema.
Paths in the report are therefore relative to the scenario directory.

## `_dot_git`

A nested `.git` directory cannot be committed, so scenarios use `_dot_git`
instead. The runner renames every `_dot_git` path segment to `.git` when it
copies the project.

## Adding a scenario

1. Create `<CODE>-<kebab-description>/` with the project files and
   `scenario.json`. The directory name starts with the code the scenario is
   about.
2. Generate `expected.json`:

   ```sh
   go test ./internal/scenario/ -run 'TestLintScenarios/<directory>' -update
   ```

3. Review `expected.json` before committing it.

Every code needs at least one positive scenario (its `expected.json` has a
finding with that code) and one negative scenario (none);
`TestEveryCodeHasScenarios` enforces this.
