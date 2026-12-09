# 0019. Redaction and keyed digests

- Status: Accepted
- Date: 2026-12-09

## Context

Decision IDs (Dn) refer to the [v0.2 design](../plans/v0.2-design.md#10-decisions).

CLAUDE.md rule 8 forbids printing or persisting build-arg and env values in
plain text. The v0.2 research found several ways values could leak:
- BuildKit puts **expanded build-arg values** into vertex names, including
  Dockerfile defaults and heredocs.
- The buildx metadata file contains values unless
  `BUILDX_METADATA_PROVENANCE=disabled` is set.
- Cache flags and URL contexts can carry credentials.

Plain SHA-256 digests of low-entropy values or small files can be enumerated.
One core computes about 10 M digests per second, so a semver space takes about
30 ms. A salt stored next to the digest does not prevent this.
ARCHITECTURE §8 planned keyed hashing in CI. This ADR extends it to every
persisted digest.

## Decision

- **`pkg/redact`** provides value masking, credential masking, masked
  instruction displays, a cache-reference allow-list and display paths. Every
  output path and the fingerprint use it.
- **Unconditional rules.** No flag changes these:
  - Values and value digests never appear in reports, text output or stderr
    written by cacheblame.
  - Vertex names, BuildKit error messages and logs never go into reports or
    fingerprints (D6).
  - These credential patterns are always masked:
    - URL userinfo and query strings;
    - `Bearer …`;
    - `AKIA…`;
    - `gh[pousr]_…`;
    - `glpat-…`;
    - JWT-like strings;
    - PEM private keys;
    - `password|secret|token|api_key` assignments.
  - Cache references keep only allow-listed attributes.
  - Reports contain no absolute paths (ADR-0013).
- **`--redact auto|on|off`** (D25; default `auto`) affects only
  presentation outside the JSON contract:
  - `on` masks known build-arg values in the re-rendered progress and logs,
    and shortens paths and builder endpoints.
  - `off` shows buildx's progress unchanged.
  - `auto` means `on` when `CI` is set or stderr is not a terminal, and
    `off` otherwise.
- **Keyed digests** (D15). Every persisted digest is HMAC-SHA256 with domain
  separation, over kind, name and value. File leaves are HMACs over the plain
  content hash.
  - Locally, the key is 32 random bytes in the store, mode 0600, created
    atomically.
  - In CI, the key comes from `CACHEBLAME_DIGEST_KEY`. Without a key, value
    digests are omitted and value comparisons are reported as not evaluated.
  - Fingerprints record a key id. Records with different key ids are not
    compared for values.

## Alternatives considered

- **Plain or salted digests:** enumerable.
- **Keying values only, with plain file hashes:** small secret files such as a
  `.env` stay guessable. Keying 50k file digests costs about 21 ms.
- **Letting `--redact off` reveal values in reports:** contradicts rule 8.

## Consequences

- Fingerprints are safe to keep as CI artifacts once a key is configured
  (v0.3).
- Losing the key makes older records incomparable; the next build behaves like
  a first run.
- The sentinel privacy tests extend to `build` and `explain` output, to
  stderr with `--redact on`, and to every store file.
- Interactive users see buildx's unmasked progress by default (`auto` on a
  terminal outside CI), as they do without cacheblame.
