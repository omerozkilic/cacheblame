# 0005. Contributions: no CLA, no DCO

- Status: Accepted
- Date: 2026-12-06

## Context

Projects document the provenance of contributions in different ways: a
Contributor License Agreement (CLA), a Developer Certificate of Origin sign-off
(DCO), or the inbound=outbound rule built into the license.

## Decision

Require neither a CLA nor a DCO sign-off. Contributions are accepted under
Apache-2.0 Section 5 ("inbound = outbound"), stated explicitly in `CONTRIBUTING.md`.

## Alternatives considered

- **CLA:** strongest legal position and allows relicensing, but deters first-time
  contributors and needs tooling.
- **DCO:** common in the container ecosystem and convenient if code is later
  proposed upstream, but adds friction (`git commit -s`) and failed checks for
  new contributors.

## Consequences

Lowest-friction contribution path. If code is later contributed to a project that
requires DCO, the submitter certifies it under DCO clause (b), as permitted for
code received under a compatible open-source licence; this ADR can be superseded
to adopt DCO if that becomes frequent.
