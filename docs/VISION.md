# cacheblame — Vision

> **cacheblame tells you why your Docker build cache missed — in a sentence a human can read and a schema an agent can act on.**

## The problem

A Docker build that normally takes 2 minutes suddenly takes 15. BuildKit reports
*which* step was not served from cache, but never *why*:

```
#9 [build 7/12] COPY . /app
#9 DONE 0.4s            ← not CACHED, and every step after it reruns
```

The cause could be any of a dozen things: a file that should have been in
`.dockerignore`, a changed build argument, a base image tag that now points to a
new digest, a different target platform, file permission changes, or a CI cache
that was never imported at all (expired, wrong scope, missing `--cache-from`).
Today engineers find out by trial and error. The request to surface the reason
has been open upstream since 2014 ([moby/moby#9294](https://github.com/moby/moby/issues/9294);
see also moby/buildkit#2567 and #2039).

The problem is getting more expensive. AI coding agents are sharply increasing
the number of pull requests and CI runs per team, and they often work in
ephemeral sandboxes without a shared warm cache. When build volume multiplies,
the cost of every cache miss multiplies with it — and the "author" of the change that broke the
cache is increasingly an agent that also needs to understand and fix it.

## What cacheblame does

```
$ cacheblame build -t myapp .
✗ Cache missed at step 7/12:  COPY . /app
  Cause CB001: 3 files in the build context changed
    • coverage/report.html   ← likely belongs in .dockerignore (CB010)
    • src/main.go
    • .git/index             ← the .git directory is part of the context (CB010)
  Steps 8–12 reran as a consequence (~6m40s lost)
  Introduced by: a1b2c3d (PR #482)
```

1. **Lint** — reads the Dockerfile and `.dockerignore` and flags cache-hostile
   patterns before any build has run. Useful on day one, with no history.
2. **Explain** — after a build, finds the first step that missed and explains the
   cause by comparing input fingerprints with the previous build.
3. **Predict** — on a pull request, compares the proposed change with the last
   successful build of the base branch and warns *before merge* that the cache
   will miss, with the estimated cost and a suggested fix.
4. **Blame** — attributes a miss to the commit and pull request that introduced
   the changed input.
5. **Deep mode** — when the builder runs with BuildKit's `--save-cache-debug`,
   reads the real cache-key inputs and diffs them leaf by leaf, finding causes
   that live outside the build context (environment, permissions, platform).

## Who it is for

cacheblame has two first-class audiences, and every feature is designed for both.

| Audience | What they need |
|---|---|
| **DevOps / platform / application engineers** | A plain-language explanation, the cost in time (and money), a concrete fix, and confidence that the tool is right. |
| **AI coding agents** (and the automation around them) | A stable, versioned JSON contract with machine-readable cause codes, confidence levels, and directly applicable fixes; an MCP server; predictable exit codes. |

Secondary audiences: engineering leads who want to see cache health and its cost
over time, and CI platform maintainers who want to recommend a diagnostic tool.

## Principles

- **Explain, don't just measure.** A cause, the evidence for it, and a fix.
- **Agent-readable by design.** Every human-readable finding has a stable code and
  a structured counterpart. The JSON schema is a public contract.
- **Shift left.** The best cache miss is the one prevented in review.
- **Honest confidence.** Heuristic findings say "likely"; findings proven from
  BuildKit's cache-key data say "confirmed". Never overstate.
- **Works where builds run.** Default Docker builder, any CI, no paid service.
- **Private by default.** No telemetry. Build-argument values and secrets are never
  printed or stored in plain text.
- **Upstream-friendly.** The analysis core is a reusable Go library, so the work
  can be contributed to Docker tooling if that becomes the better home.

## Non-goals

- Making builds faster by itself (no remote builders, no cache hosting).
- Replacing `docker build`, `docker buildx` or BuildKit.
- Performance profiling and build timelines (`docker buildx history trace` covers this).
- Supporting non-BuildKit builders (the legacy builder, Kaniko, Buildah) before 1.0.
- A hosted service or dashboard. cacheblame is a CLI, a library, a GitHub Action
  and an MCP server.

## Anti-goals (what would make it a failure even if it "works")

- Confident but wrong explanations. A wrong cause is worse than "unknown" (CB900).
- Leaking secrets, private paths or build-argument values into PR comments or logs.
- Requiring teams to change their build command or builder to get value. (Deep mode
  is an optional upgrade that needs a configured builder; everything else does not.)
- Breaking agents with silent output changes.

## Success criteria

| Horizon | Signal |
|---|---|
| v0.3 (CI-first) | The GitHub Action runs on cacheblame's own repository and on at least 3 external public repositories. |
| v0.5 (deep mode) | ≥ 90% correct cause attribution on catalog scenarios whose cause is visible in cache-key data; 100% of misses produce either a cause or an explicit CB900. |
| v1.0 | JSON schema v1 frozen with a deprecation policy; compatibility matrix published; ≥ 500 GitHub stars or ≥ 50 public workflows using the Action; at least one external contributor merged. |
| Ongoing | Median time from "my build got slow" to "I know why" under one minute. |
