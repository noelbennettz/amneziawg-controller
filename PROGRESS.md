# Progress

A handover record for a fresh session: what exists here, where the next commit
starts, and what this machine does differently. It holds **this repository's
state**.

Which is why it does not restate the protocol: the installation's limits, the
routes a credential reaches and the shape of a beat live in
[CONTRACT.md](CONTRACT.md), and a second copy here would be a second thing to
update with nothing to catch it drifting.

## State

**2026-12-09 — design only. No Go code, no `go.mod`, no CI, no remote.**

| | |
|---|---|
| Repository | local, `/home/bro/cline/repo/amneziawg-controller`, branch `main`, never pushed |
| Licence | AGPL-3.0, copied from the installation |
| Implements | `api_version` 4, copied from `noelbennettz/amneziawg-ui` at `2ddc79b` — see [CONTRACT.md](CONTRACT.md) |
| The installation side | finished and live; nothing there changes for this service to exist |

Files: `README.md`, `DESIGN.md`, `ARCHITECTURE.md`, `CONTRACT.md`, `SECURITY.md`,
`AGENTS.md`, `PROGRESS.md`, `LICENSE`, `.gitignore`.

## Where the answers are

| Question | File |
|----------|------|
| What may a credential reach, and what does a beat look like? | [CONTRACT.md](CONTRACT.md) |
| Why is it push-only, and why hashes instead of tokens? | [DESIGN.md](DESIGN.md), decisions D1–D8, each with its cost |
| Which stack, which packages, which environment variables? | [AGENTS.md](AGENTS.md) |
| Which tables, which routes, which port, which volume? | [ARCHITECTURE.md](ARCHITECTURE.md) |

The decisions are D1 (push only, it never dials), D2 (hashes only), D3
(single-use join keys), D4 (rotation is a manual three-step), D5 (deletion is
revocation), D6 (the command vocabulary is the REST API), D7 (at-least-once,
deduplicated by the installation), D8 (one waiter per installation). A session
does not need to relitigate any of them; it needs to read the cost next to each
one before proposing a change.

## Next session starts here

Cut 1 of [the roadmap](DESIGN.md#roadmap), in this order:

1. `go.mod`, `cmd/awg-controller/main.go`, flags, the one startup line.
2. `internal/contract/` — copy the wire types with a provenance header; declare
   the supported `api_version` range.
3. `internal/store/` — `state.json`, debounce, atomic write, installations,
   join keys, the events ring.
4. `internal/server/` — fiber app, operator login (argon2id, session cookie),
   `POST /api/register` (verify → upsert → `204`), join-key issue and revoke.
5. Views: the fleet table, staleness, `registered, silent`.
6. `internal/harness/` — the scripted installation the tests use.
7. CI with the first code: `dco`, `lint`, `licences`, `docker`; `e2e` once
   there is a controller image to start.

Its acceptance conditions are in the roadmap section, not repeated here.

## Open questions

- Warning on importing an older `state.json`, or a "re-enrol all" helper.
- Retention for the events ring: a ring is not history, and history would be a
  different feature with a different store.
- TOTP: not before the service faces the public internet.

## Environment notes

- This machine runs **rootless Docker**, and a container cannot reach a port
  listening on the host through the bridge gateway. Tests that start the
  controller and an installation as separate containers belong in CI; locally,
  skip them and say why in the test's own output.
- `amneziawg-ui` at `/home/bro/cline/repo/amneziawg-ui` is the authoritative
  source for the contract. If its `ControllerAPIVersion` moves past 4, re-copy
  `CONTRACT.md` and record the new commit in its header and in the table above.
- When the GitHub repository is created: **Public**, default branch `main`,
  secret scanning and push protection on, then add the remote and push.
