# cacheblame

> Explain why your Docker build cache missed — in a sentence a human can read and a schema an agent can act on.

[![CI](https://github.com/omerozkilic/cacheblame/actions/workflows/ci.yml/badge.svg)](https://github.com/omerozkilic/cacheblame/actions/workflows/ci.yml)
[![OpenSSF Scorecard](https://api.securityscorecards.dev/projects/github.com/omerozkilic/cacheblame/badge)](https://securityscorecards.dev/viewer/?uri=github.com/omerozkilic/cacheblame)
[![Release](https://img.shields.io/github/v/release/omerozkilic/cacheblame?include_prereleases&sort=semver)](https://github.com/omerozkilic/cacheblame/releases)
[![Go Reference](https://pkg.go.dev/badge/github.com/omerozkilic/cacheblame.svg)](https://pkg.go.dev/github.com/omerozkilic/cacheblame)
[![License](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)

**Status: pre-alpha — v0.0.x contains the project foundations only.** See the [roadmap](docs/ROADMAP.md).

## Why

A Docker build that normally takes 2 minutes suddenly takes 15. BuildKit tells you
*which* step was not served from cache, but never *why*: a file that should have
been in `.dockerignore`, a changed build argument, a moved base-image tag, or a CI
cache that was never imported. cacheblame finds the input that changed, the commit
that changed it, and the fix.

## What it will look like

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

Every finding is also available as versioned JSON with stable cause codes, so
AI coding agents and CI automation can act on it.

## Install

> v0.0.x only provides `cacheblame version`; analysis arrives in later releases.

Pre-built binaries for Linux, macOS and Windows (amd64, arm64) are on the
[releases page](https://github.com/omerozkilic/cacheblame/releases).

```bash
go install github.com/omerozkilic/cacheblame/cmd/cacheblame@latest
```

```bash
docker run --rm ghcr.io/omerozkilic/cacheblame:latest version
```

### Verify a download

Every release publishes `checksums.txt`, signed keylessly with
[cosign](https://github.com/sigstore/cosign) by the release workflow, and an SBOM
for each archive.

```bash
VERSION=v0.0.1
cosign verify-blob \
  --bundle checksums.txt.sigstore.json \
  --certificate-identity "https://github.com/omerozkilic/cacheblame/.github/workflows/release.yml@refs/tags/${VERSION}" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  checksums.txt
sha256sum --ignore-missing -c checksums.txt
```

Container images are signed as well:

```bash
cosign verify ghcr.io/omerozkilic/cacheblame:v0.0.1 \
  --certificate-identity "https://github.com/omerozkilic/cacheblame/.github/workflows/release.yml@refs/tags/v0.0.1" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

## Learn more

- [Vision](docs/VISION.md) · [Architecture](docs/ARCHITECTURE.md) · [Roadmap](docs/ROADMAP.md) · [Decision records](docs/adr/)

## Contributing

Contributions are welcome — see [CONTRIBUTING.md](CONTRIBUTING.md).

## License

Apache License 2.0 — see [LICENSE](LICENSE) and [NOTICE](NOTICE).
