# Security Policy

## Supported versions

Before 1.0, only the latest minor release receives security fixes.

| Version | Supported |
|---|---|
| latest `0.x` minor | ✅ |
| older | ❌ |

## Reporting a vulnerability

Please **do not** open a public issue. Report privately through GitHub:
**Security → Report a vulnerability** on this repository
([private vulnerability reporting](https://docs.github.com/en/code-security/security-advisories/guidance-on-reporting-and-writing-information-about-vulnerabilities/privately-reporting-a-security-vulnerability)).

Include the affected version (`cacheblame version --format json`), a description,
reproduction steps and the impact you expect. Remove secrets and private paths
from any logs or reports you attach.

We aim to acknowledge reports within **7 days** and to agree on a disclosure
timeline with you. Fixes are released as a patch version and announced in a
GitHub Security Advisory.

## Scope

Of particular interest:

- Leaks of build-argument values, environment values, secrets or private paths in
  reports, fingerprints, PR comments or logs.
- The GitHub Action: token permissions, handling of pull requests from forks,
  injection through untrusted input.
- The MCP server and any network listener.
- Handling of BuildKit debug endpoints (cacheblame must only talk to loopback or
  explicitly configured addresses).
- Release integrity: signatures, checksums, SBOMs, container images.
