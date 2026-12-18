# ADR-002: External launch-schedule provider

## Status

Pending — no provider has been selected.

## Context

The project scope requires upcoming launch schedules from one external provider.
The provider's availability, accuracy, access requirements, and update
frequency remain dependencies. No provider integration or selection is
established by the current project evidence.

## Decision

No selection is recorded. Evaluate candidate providers against schedule
coverage and accuracy, freshness, API stability, access/authentication
requirements, rate limits, and suitability for self-managed deployment before
choosing one.

## Alternatives

Candidate providers have not been identified or evaluated in this record.
Selecting or naming one now would imply a decision that has not been made.

## Consequences

- Provider-specific integration and synchronization behavior remain open.
- The project cannot assume a provider's availability, terms, or data quality
  until evaluation is complete.
- This ADR should be updated with the selected provider and rejected
  alternatives after that evaluation.
