# RTE-3b Service Session Follow-Up

## Scope

The initial service plugin PR publishes `service-run` adapters only. It does
not advertise `service-session`.

RTE-3b will move service-session lifecycle behavior only after the boundary can
be kept host-safe:

- host owns service leases, ingress claims, auth decisions, package imports,
  ledger mutation, and secret resolution;
- the plugin receives only resolved runtime facts, health/status commands, and
  bounded sandbox/session requests;
- the catalog advertises `service-session` only when the plugin exposes a real
  session lifecycle contract.

## Acceptance

- Add service-session adapter contracts and catalog entries.
- Add tests proving unsupported session routing is impossible before the move.
- Exercise session start, health, and stop through the public plugin path.
- Keep ingress/auth/lease/package/secret authority in the host.
- Remove any replaced in-core session fallback in the consuming host PR.
