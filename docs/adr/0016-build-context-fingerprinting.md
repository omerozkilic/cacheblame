# 0016. Build-context fingerprinting and parity with BuildKit

- Status: Accepted
- Date: 2026-12-09

## Context

Decision IDs (Dn) refer to the [v0.2 design](../plans/v0.2-design.md#10-decisions).

Simple mode explains `COPY`/`ADD` misses (CB001 content, CB002 metadata, CB003
added or removed) by diffing fingerprints of the build context. The diff must
change exactly when BuildKit's cache key changes.

BuildKit v0.35.1 source, verified with real builds on v0.34.2, shows the
following.

**What BuildKit hashes**
- A context `COPY`/`ADD` is keyed on a content checksum of the selected
  source paths only.
- Each file contributes a tarsum-v1 header plus its content. The header holds
  the 12-bit mode, size, type, symlink target and filtered xattrs. It has no
  mtime and no name.
- A directory adds its children's names.

**What it ignores**
- uid/gid: the client zeroes them before sending.
- The mode of the context root.
- Source metadata is hashed even with `--chmod` or `--chown`, so those flags
  do not neutralize it.

**Changes that depend on sync history**
- Directory-mode and xattr changes miss only on a fresh sync.
- On an incremental sync, fsutil's differ and disk writer do not propagate them.

ARCHITECTURE §4 said uid/gid are recorded and `--chown`/`--chmod` are
applied before hashing. Both statements are wrong.

**Targets**
- The roadmap requires < 3 s warm for a 50k-file context.
- Fingerprints should stay near 1 MB.

## Decision

1. **Per-path record.** The context table is built after `.dockerignore` and
   holds, per path:
   - type;
   - 12-bit mode, for files and directories but not for symlinks or the context
     root;
   - size;
   - content hash;
   - symlink target;
   - a filtered xattr digest.

   uid/gid and timestamps are not recorded (D7). `--chown`/`--chmod` are not
   applied before hashing (D8).
2. **Per step** (D10). Each `COPY`/`ADD` from the context stores a selector
   and a selection digest that follow BuildKit's rules:
   - a directory source includes its own mode and its subtree;
   - parent directories count only with `--parents`;
   - a trailing source symlink is followed;
   - a local tar is opaque;
   - `--exclude` and wildcards apply.
3. **Classification.**
   - CB001: a content or symlink-target change.
   - CB002: a file-mode change. A directory-mode or xattr-only change is CB002
     with confidence `possible` and a note on sync history (D9).
   - CB003: an addition or removal, including empty directories, renames and
     ignore-file effects.
4. **Hashing** (D12). SHA-256 from the standard library, with content and
   metadata hashed separately, on `GOMAXPROCS` workers.
5. **Hash cache** (D13, D14).
   - Location: `os.UserCacheDir()/cacheblame/hashcache/`.
   - Entries are keyed on size, mtime ns, ctime ns, inode, device and mode.
   - Entries with `max(mtime, ctime)` within 2 s of the scan start are never
     trusted.
   - Each file is checked again after reading.
   - `--no-hash-cache` disables the cache, and an inode of 0 bypasses it
     automatically.
6. **Encoding** (D11): a directory-grouped file table with 64-bit truncated
   keyed per-file hashes and a Merkle root, in the gzip-compressed fingerprint
   (ADR-0018).
7. **Parity tests.** The scenario catalog has a real-BuildKit scenario for each
   parity case that maps to a code, including a fresh-sync directory-mode
   variant. It is pinned to a BuildKit version.

## Alternatives considered

- **Record uid/gid, or apply `--chown`/`--chmod` before hashing:**
  contradicts BuildKit. It produces false CB002s and hides real misses.
- **Ignore directory modes and xattrs:** misses after a fresh sync, which is
  common in CI, would end up as CB900.
- **Treat directory modes like file modes:** overconfident, because an
  incremental sync hides them.
- **Replicate BuildKit's tarsum:** its keys cannot be observed in simple mode,
  and a single digest cannot separate CB001 from CB002.
- **Full SHA-256 per file in the fingerprint:** at least 1.6 MB of
  incompressible data at 50k files.
- **BLAKE3 or xxh3:** a new dependency for less than 1.3× speed-up.
- **mtime + size as the only hash-cache key:** wrong after restored mtimes and
  same-tick edits.

## Consequences

- Measured on 4 vCPU at 50k files (854 MiB):
  - about 0.25 s warm;
  - 0.6 s without the hash cache;
  - 1.7 s from an evicted page cache.
- Directory-mode and xattr causes carry lower confidence.
- Parity depends on BuildKit internals. The scenario catalog detects drift, and
  a behaviour change in a BuildKit upgrade needs a new ADR.
- Windows clients, Docker Desktop file shares, network filesystems, and git,
  URL and named contexts are out of scope for v1.
