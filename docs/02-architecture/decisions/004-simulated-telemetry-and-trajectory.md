# ADR-004: Simulated telemetry and trajectory for the prototype

## Status

Accepted — user-selected for the prototype.

## Context

The project needs telemetry and trajectory information for its prototype, but
direct telemetry collection from rockets and ground stations is out of scope.

## Decision

Use simulated telemetry and trajectory data in the prototype. Clearly label
all such data as simulated wherever it is presented or distributed. This is a
user-selected product direction, not a claim that the values describe an
actual flight. The simulation method and data-generation details are not
decided here.

## Alternatives

No alternative telemetry source has been selected. Actual flight telemetry is
not part of this prototype decision.

## Consequences

- The prototype can exercise telemetry and trajectory display and messaging
  without rocket hardware or an external telemetry provider.
- Simulated values must not be presented or interpreted as actual flight data.
- Simulation realism and generation details remain open for later design.
