# 0020. Markdown output, cost estimate and `miss-before-step`

- Status: Accepted
- Date: 2026-12-12

## Context

v0.3 puts cacheblame in pull requests and CI job summaries. Three small pieces
are needed first: a Markdown form of the report, a money figure next to the
time estimate, and a policy term for "the first miss is too early in the build"
(reserved in ADR-0014).

## Decision

- **`--format markdown`** for `lint`, `build` and `explain`. It carries the same
  facts as `text`, in the same order, with no colour. Text that comes from a
  build or a repository (paths, instructions, titles, summaries) is shown in code
  spans or escaped, so a comment cannot add headings, links or HTML, break a
  list or mention a user.
- **`--price-per-minute N` and `--currency LABEL`** (`build`, `explain`). When
  the price is given, `estimatedLoss.cost` is added:
  `{ "amount", "currency", "pricePerMinute" }`. `amount` is `durationMs` at the
  price, rounded to 6 decimals, and is an upper bound like the duration.
  The currency is a label (default `USD`); nothing is converted. Without a price
  the field is absent. This is the field ADR-0013 reserved; the change is
  additive within `schemaVersion` 1.
- **`--fail-on miss-before-step:N`** (N ≥ 1) exits 2 when the first cache miss
  is at a step earlier than N. It applies to `build` and `explain` reports;
  `lint` reports and cache hits never match. A miss early in the build re-runs
  more of it.

## Alternatives considered

- *A separate Markdown renderer per command.* Rejected: one renderer keeps the
  three commands consistent.
- *Prices from a config file or environment.* Deferred: flags are enough for the
  Action, which passes them from workflow inputs.
- *Currency conversion or a runner price table.* Rejected: prices change and a
  wrong built-in figure is worse than none.
- *`miss-before-step` as "at or before N".* Rejected: "before step 3" reads as
  steps 1 and 2.

## Consequences

- The Action and the PR comment can reuse the Markdown renderer.
- Reports gain an optional field; consumers that ignore unknown fields are
  unaffected.
- A policy term now depends on the report, not only on one finding; `Violates`
  stays per finding and `Policy.MissBefore` covers the report-level term.
