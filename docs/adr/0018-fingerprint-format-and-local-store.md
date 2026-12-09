# 0018. Fingerprint format v1 and local store

- Status: Accepted
- Date: 2026-12-09

## Context

Decision IDs (Dn) refer to the [v0.2 design](../plans/v0.2-design.md#10-decisions).

Simple mode compares each build with a stored baseline (ARCHITECTURE §3, rule
2). It therefore needs two things:
- a versioned fingerprint that is self-describing, small and contains no values;
- a store that is safe under crashes and concurrent builds on Linux, macOS and
  Windows.

Go has no state-directory function. A fingerprint of a 50k-file context is
about 10 MB in the shape ARCHITECTURE §4 sketched. With the encoding of
ADR-0016 it is about 1 MB.

## Decision

- **Format** (D11). A gzip-compressed JSON document,
  `kind: "cacheblame.fingerprint"`, `schemaVersion: 1`, versioned
  independently of the report. It contains:
  - an id (UTC start time plus random), the digest-key id and per-kind
    algorithm ids;
  - the build identity: target, platform, builder, credential-free cache
    references, commit;
  - the context table (ADR-0016);
  - per-stage steps with keyed instruction digests, masked instruction
    displays, selectors and the normalized trace.
- **Never stored:** values, vertex names, errors, logs, absolute paths in the
  data, uid/gid, mtime.
- **Compatibility.** Fields are additive within `schemaVersion: 1`. A record
  is skipped with a notice, never deleted, when it has a newer version, a
  different key id or cannot be read.
- **Location** (D18). The store's directory is:
  - `$XDG_STATE_HOME/cacheblame`, default `~/.local/state/cacheblame`;
  - on macOS, `~/Library/Application Support/cacheblame` unless
    `XDG_STATE_HOME` is set;
  - on Windows, `%LocalAppData%\cacheblame`.

  `--store PATH|file://…|none` and `CACHEBLAME_STORE` override it.
  `gha://` and `oci://` are reserved for v0.3 and v0.6.
- **Layout and concurrency** (D19).
  - Records are grouped under a key computed from (real context path, real
    Dockerfile path, target, platform).
  - Each build writes one immutable record: temp file, fsync, rename to a
    unique name. There are no locks.
  - 20 records are kept per key. Keys idle for 90 days are removed, and so are
    temp files older than 1 h.
- **Baseline.** The baseline is the newest record of the same key that
  completed before this build started, chosen in this order:
  1. same builder, and the record reached the first-miss step
     (`tiedBy: same-builder`);
  2. its cache exports overlap this build's cache imports
     (`tiedBy: cache-export`);
  3. any record, with causes downgraded to `possible` and a
     `baseline-not-tied` notice;
  4. none, which is a first run.

## Alternatives considered

- **`os.UserCacheDir()` only:** the OS may purge it, and baselines cannot be
  regenerated.
- **File locks or an embedded database:** stale locks, or a new dependency.
- **A single mutable "latest" file:** races between builds, and no history for
  CB011 (v0.4).
- **A global version bump whenever any digest changes:** would invalidate every
  baseline. Per-kind algorithm ids limit the effect to one comparison.
- **The plain ARCHITECTURE §4 shape:** about 10 MB at 50k files.

## Consequences

- Concurrent builds never block each other.
- Records are self-describing, so the v0.3 remote backends can store the same
  bytes.
- Disk use is bounded at about 20 MB per key for large contexts.
- Moving a repository starts a new key, which behaves like a first run.
