# Progress

A handover record: what exists, what is decided, where the next session starts.
It is not a changelog — the decisions behind the state are in
[DESIGN.md](DESIGN.md), and the conventions are in [AGENTS.md](AGENTS.md).

## State

**2026-12-09 — design only. No Go code, no `go.mod`, no CI, no remote.**

| | |
|---|---|
| Repository | local, `/home/bro/cline/repo/amneziawg-controller`, branch `main`, no remote (never pushed) |
| Commits | `0ef33da` *Plan a controller that only listens*, plus this record |
| Licence | AGPL-3.0, copied from the installation |
| Contract it implements | `api_version` **4**, copied from `noelbennettz/amneziawg-ui` at commit `2ddc79b` |
| The installation side | finished and live; nothing there needs to change for this service to exist |

Files: `README.md`, `DESIGN.md`, `ARCHITECTURE.md`, `CONTRACT.md`, `SECURITY.md`,
`AGENTS.md`, `LICENSE`, `.gitignore`.

## Decided, so a new session does not relitigate it

1. **Push only.** The controller never dials an installation. It has no inbound
   reachability requirement to any box (D1).
2. **Hashes only.** It stores `sha256` of each credential plus an 8-character
   prefix; the plaintext is shown once, in the reply to the enrolling beat (D2).
3. **Join keys are single-use** by default, 24 h expiry, counted per newly bound
   `instance_id` (D3).
4. **Rotation is manual**: new key → paste into the box's
   `WEB_UI_CONTROLLER_TOKEN` → restart the box. There is no one-click rotation
   and there cannot be (D4).
5. **Deletion is revocation.** The box keeps retrying and never falls back to
   its join key (D5).
6. **The command vocabulary is the installation's REST API**, gated by the
   installation's own `controllerRoutes` allowlist (D6).
7. **At-least-once, deduplicated at the installation**; a command leaves the
   queue only when its result arrives (D7).
8. **One waiter per installation**, long poll capped at 25 s (D8).
9. **Separate repository, no shared code.** The wire types are copied into
   `internal/contract` with a provenance header; `api_version` is a hard gate;
   the e2e pins the installation image by digest. Nothing from the
   installation's module is imported.

## Facts worth not looking up again

Installation limits (verified against the code at `2ddc79b`):

| Limit | Value | Source |
|-------|-------|--------|
| `wait_seconds` cap | 25 s, client timeout 40 s | `internal/controllerlink/link.go` |
| one command | 30 s, then `error` | `link.go`, `commandTimeout` |
| result body | 256 KiB, then `truncated` | `link.go`, `resultLimit` |
| executed-id memory | 128 ids, 1 h | `internal/controllerlink/state.go` |
| beat body | the controller's cap: 1 MiB | our design |
| `api_version` | 4 | `web-ui/api/types.go` |
| scopes | `instance`, `servers`, `clients`, `traffic`, `diagnostics` | `internal/httpapi/instance.go` |
| capabilities | `servers`, `clients`, `traffic`, `settings`, `diagnostics`, `backup` | same file |

Carried-over stack: Go 1.26 (`go.mod` in the installation names 1.26.4), fiber
v3, `html/template`, one JSON file written temp-then-rename and debounced,
argon2id at 19 MiB / t=2 / p=1 with 16-byte salt and 32-byte key and ceilings of
256 MiB / t=10 / p=8, JSON-lines events, `-X` version stamping.

Port and volume: `8443` and `/var/lib/awg-controller` with `state.json` and
`secret.key`.

## Next session starts here

Cut 1 (*visible*), in this order:

1. `go.mod` (Go 1.26), `cmd/awg-controller/main.go`, flags, startup line.
2. `internal/contract/` — copy the wire types from the installation with the
   provenance header; declare the supported `api_version` range.
3. `internal/store/` — `state.json`, debounce, atomic write, installations and
   join keys, events ring.
4. `internal/server/` — fiber app, operator login (argon2id, session cookie),
   `POST /api/register` (verify → upsert → `204`), join-key issue and revoke.
5. Views: the fleet table, staleness, `registered, silent`.
6. `internal/harness/` — the scripted installation the tests use.
7. CI with the first code: `dco`, `lint`, `licences`, `docker`; `e2e` when there
   is a controller image to start.

Acceptance for cut 1 is in [DESIGN.md](DESIGN.md#cut-1--visible): a `curl` beat
makes a row appear, a wrong credential is `401`, `api_version` 9 is `426` and
logged, a deleted row's next beat is `401`, and `heartbeat: 0` shows as
`registered, silent`.

## Open questions

- Warning on importing an older `state.json`, or a "re-enrol all" helper
  ([DESIGN.md](DESIGN.md#open-questions)).
- Retention policy for the events ring — a real store is a separate feature.
- TOTP: not before the service faces the public internet.

## Environment notes

- This machine runs **rootless Docker**, and a container cannot reach a port
  listening on the host through the bridge gateway. Any test that starts the
  controller and an installation in separate containers therefore belongs in CI;
  locally, expect to skip it and say why in the test's own output.
- `amneziawg-ui` (`/home/bro/cline/repo/amneziawg-ui`) is the authoritative
  source for the contract. If its `ControllerAPIVersion` moves past 4,
  re-copy [CONTRACT.md](CONTRACT.md) and record the new commit here.
- The installation's documentation section *Central control panel* is the prose
  version of the same contract and is worth reading before touching
  `internal/contract`.
