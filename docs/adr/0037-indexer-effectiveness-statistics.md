# ADR-0037: Durable indexer effectiveness and independent responsibility

- Status: Accepted
- Date: 2026-12-02
- Related: [#309](https://github.com/Ebenderooock/loom/issues/309)

## Context

Connectivity health cannot establish whether an indexer returns relevant
releases or leads to usable imports. Existing search-health counters are
in-memory, query logs do not include matching outcomes, and download/import
events lack consistent provider attribution. Workflow cleanup is shorter
than the desired reporting horizon.

Import failures also have many non-provider causes. Blaming indexers for
application errors, policy/check rejections, or uncertain content identity
would make the comparison actively misleading.

## Decision

Keep health separate. Persist logical per-provider search observations,
raw/usable result counts, and explicit evaluated matching stages through
`internal/indexerstats`. Match receipts contain hashes of evaluation inputs,
not authenticated links or full results. Consuming a receipt once prevents
client replay and changed result payloads from inflating statistics.
Server-side automated searches preserve suppressed providers as transient
source contributions without changing release selection.

Project acquisition outcomes from the existing admission ID, atomically
with admission/submission persistence. Associate client completion and import
outcomes conservatively; ambiguous reused client IDs remain unknown.
Multi-file import counts are per acquisition attempt, not per-file events.
Successful import is independent of download completion and optional cleanup.

Separate import outcome from responsibility. Only structured, independently
verified advertised-versus-delivered discrepancies can count as provider
fault. Existing filename parsers and failed application checks do not provide
that evidence. Until an authoritative verifier exists, those failures remain
neutral. Never infer responsibility from arbitrary error strings.

The attributable import denominator is successful imports plus confirmed
provider-caused failures. Application, policy, unknown, and pending outcomes
are displayed separately. Operational download completion is not a provider
blame score.

Expose 7/30/90-day reports with explicit UTC boundaries and denominators.
Search observations use their observation dates; acquisition outcomes use
admission cohorts updated by later outcomes. No lifetime totals or backfill.
Retain statistics for 90 days, independently of operational history and
workflow retention. Keep last recorded provider identities after deletion.

## Consequences

- Users can compare volume, relevance, quality suitability, completion, and
  import outcomes without conflating them with connectivity.
- SQLite and PostgreSQL have the same new schema and bound-query contract.
- Missing observations produce nullable rates; collection failures are
  visible rather than success-shaped zeroes.
- Collection performs extra database writes, bounded in age by daily pruning.
- Live imports update their latest projection; successful recovery replaces
  neutral/partial failures without inflating successes.
- Manual evaluation reports only sources actually evaluated; it does not
  impute matches to duplicate providers removed from the response.
- Confirmed provider-fault counts can remain empty because an independent
  content verifier is not available. Conservative neutrality is intentional.
- No acceptance, ranking, retry, or automatic indexer-management policy is
  changed.
