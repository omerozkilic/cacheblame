# Architecture Decision Records

Significant decisions are recorded here using a lightweight
[MADR](https://adr.github.io/madr/)-style template: context, decision, consequences.
Records are immutable once accepted; a change of mind is a new ADR that supersedes
the old one.

| ADR | Title | Status |
|---|---|---|
| [0001](0001-record-architecture-decisions.md) | Record architecture decisions | Accepted |
| [0002](0002-project-name.md) | Project name: cacheblame | Accepted |
| [0003](0003-implementation-language-go.md) | Implementation language: Go | Accepted |
| [0004](0004-license-apache-2.md) | License: Apache-2.0 | Accepted |
| [0005](0005-no-cla-no-dco.md) | Contributions: no CLA, no DCO | Accepted |
| [0006](0006-two-tier-detection.md) | Two-tier detection: simple mode and deep mode | Accepted |
| [0007](0007-agent-facing-report-contract.md) | Agent-facing report contract | Accepted |
| [0008](0008-cli-framework-cobra.md) | CLI framework: cobra | Accepted |
| [0009](0009-repository-location.md) | Repository location and module path | Accepted |
| [0010](0010-library-first-core.md) | Library-first core | Accepted |
| [0011](0011-deep-mode-on-ephemeral-ci.md) | Deep mode on ephemeral CI runners | Accepted |
| [0012](0012-dockerfile-and-ignore-file-parsing-dependencies.md) | Dockerfile and ignore-file parsing dependencies | Accepted |
| [0013](0013-report-schema-v1.md) | Report schema v1 | Accepted |
| [0014](0014-cli-conventions.md) | CLI conventions | Accepted |
| [0015](0015-build-trace-sources-and-vertex-mapping.md) | Build trace sources and vertex mapping | Accepted |
| [0016](0016-build-context-fingerprinting.md) | Build-context fingerprinting and parity with BuildKit | Accepted |
| [0017](0017-cli-conventions-for-build-and-explain.md) | CLI conventions for build and explain | Accepted |
| [0018](0018-fingerprint-format-and-local-store.md) | Fingerprint format v1 and local store | Accepted |
| [0019](0019-redaction-and-keyed-digests.md) | Redaction and keyed digests | Accepted |
| [0020](0020-markdown-output-cost-estimate-and-miss-before-step.md) | Markdown output, cost estimate and `miss-before-step` | Accepted |

Template for new records: [`template.md`](template.md).
