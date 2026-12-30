# Design

This document records the design decisions and their trade-offs, so a later
change can argue with the stated reason.

The protocol itself is not designed here. It is already in the installations and
is copied into [CONTRACT.md](CONTRACT.md). This document covers the service on
the receiving end.

## The problem

AmneziaWG Web UI runs one panel per box. An operator with six boxes has six
panels: six logins, six certificates to remember, and six places to look when a
client reports that the VPN is down. A dashboard that calls each box would need
an inbound port per box; for six boxes behind NAT that means six port forwards
and six exposed panels.

The installations already handle the transport half: a box can post its
document to a receiver, register with a join key, and execute the work that
comes back (see [CONTRACT.md](CONTRACT.md)). This service is the receiver.

## What it is for

- See every installation: alive, time since the last beat, and what it holds.
- Act on one: start and stop a server, suspend and activate a client, add a
  server, read a client's `.conf` or QR code.
- Enrol a batch without editing files on six boxes twice.
- Revoke one box without touching the other five.

## What it is deliberately not

| Not this | Because |
|----------|---------|
| A dial-out monitor | The beat carries the state and the reply carries the work. Dialling would require storing usable credentials per box and solving TLS trust per box, with no added capability. |
| A metrics store | There is no history table and no graph over time. The fleet view reports current state; history would require a different storage engine. |
| Multi-tenant | One fleet per panel. Accounts carry roles and optional installation scopes (super administrator, selected functions, server administrator, selected server configurations, viewer), but there is no tenant boundary, per-tenant branding, quota or separate administrator realm. |
| An auto-discovery service | An installation that nobody enrolled stays unknown. Enrolment is the moment an operator proves ownership of a box. |
| A command approval workflow | Commands are issued by the logged-in operator and executed immediately. |
| A tunnel | It never holds a private key, a preshared key or a `.conf` at rest. A `.conf` moves through a command result and is never written to disk. |

## Decisions

### D1 — Push only: the controller never dials

The controller only answers `POST /api/register`. It has no per-installation
HTTP client, no poll schedule, and no address book of boxes to reach.

*Why:* the reply to a beat is already a command channel, so dial-out adds no
capability. It would require storing a working credential per box and
reachability to each box, which is the port-forward problem this service
removes.

*Cost:* nothing arrives between beats, so liveness can only be measured from the
arrival time of the last beat. See D9: the wire has no field for it.

### D2 — Credentials are stored as hashes

The controller issues a credential per installation. It stores `sha256` of the
credential and an eight-character prefix for the operator to recognise, and it
hands the plaintext to the installation exactly once, in the reply to the
enrolment beat. Inbound beats are matched by hashing the presented credential
and looking it up.

*Why:* this service is the operations entry point for the whole fleet. A stolen
volume yields a list of boxes and one hash each, not a working key to every
tunnel.

*Cost:* an existing credential cannot be shown again, only rotated. See D4.

### D3 — Join keys are single-use by default

A join key (`awgj_…`) turns an installation into an enrolled one. It has an
expiry (24 h default) and a use count (1 by default). The operator generates as
many as needed in one action for a batch.

*Why:* a join key travels in a compose file, so it lives wherever the box's
configuration lives. A single-use key that expires leaves no usable secret on
the box. One key shared across twenty boxes would leave a standing secret on
twenty boxes.

*Cost:* two extra clicks per batch, and a table of key-to-box mappings to paste
from.

### D4 — Rotation is a three-step human procedure

The controller cannot re-issue a credential to an installation because it cannot
speak to it. Rotation is: generate a key with `max_uses` 1, put it in the box's
`WEB_UI_CONTROLLER_TOKEN`, restart the container. The installation detects the
environment change and re-enrols, which is what the contract's `env_fingerprint`
is for.

*Why:* one-click rotation would need a command carrying a credential that works
on that box, and the credential gates the box's reply. The three-step procedure
is documented instead.

*Cost:* a restart per box, and the operator must keep the key-to-box mapping.

### D5 — Revocation is deletion, and nothing comes back on its own

Deleting an installation drops its row. The next beat gets `401`. The
installation keeps trying (throttled), forever, and does not fall back to its
join key.

*Why:* a fallback would limit revocation to one interval. The installation's
join key is dead by design (D3), so falling back would fail anyway; this rule
makes any future fallback a visible violation.

*Cost:* restoring an old `state.json` revokes every installation enrolled after
that copy, and each one has to be re-enrolled by hand. Treat the volume as a
credential store.

### D6 — The command vocabulary is the installations' REST API

A command is `{id, method, path, body, expires}`: an ordinary API request. There
is no `server.stop` opcode and no second allow list.

*Why:* one table decides what a credential reaches: the installations'
`controllerRoutes`. Pull and push travel the same code, scopes and audit log. A
new route is picked up by both at once.

*Cost:* the controller needs to know routes, so it links to the API docs rather
than inventing an abstraction. A route that returns 300 KiB of `.conf` must fit
the result cap or be reported as truncated.

### D7 — At-least-once delivery, deduplicated at the installation

Commands are removed from the queue only when their result arrives. A command
that was offered but not confirmed is offered again with the same `id`, and the
installation runs an `id` once.

*Why:* the transport is one HTTP request that can fail in either direction. The
installation already persists the last 128 ids, so resending is safe.

*Cost:* the controller must not treat `offered` as `done`, and the UI shows
`pending` until the result arrives.

### D8 — One waiter per installation

A second beat from an installation releases the first with `204` before it
starts waiting. The wait is `min(wait_seconds, 25 s)`, under the installation's
40 s client timeout.

*Why:* two goroutines on one queue can hand out the same command twice and
strand a reply that can no longer be delivered. One waiter makes the queue's
consumer unambiguous.

### D9 - Silence is measured, not announced

The controller stores its own arrival time for every beat and the gap between
the last two beats, and decides `live` / `stale` / `silent` from those.

*Why:* the wire has no heartbeat interval and no "I will stop beating" field.
`controller.heartbeat` reports that push mode is on, which stays true for a box
with `WEB_UI_CONTROLLER_HEARTBEAT_SECONDS=0`; the installation's code keeps
beating at its default interval in that case. A receiver that trusted either
field would show a dead box as live.

*Cost:* the first beats of a new installation have no measured gap, so the
fallback is a minute and the first minutes of standing are approximate. A box
that goes quiet is called `silent` five intervals late; a late alarm is
preferred to a false one.

### D10 - One operation catalogue, forms for people and a REST/MCP API for scripts

Every contract operation has one declaration in `internal/server/operations.go`:
its surface (form, named read, or not offered in the panel), permission, API
parameters and optional MCP tool name. HTML mutations are form POSTs with a
double-submit CSRF token; scripts and AI agents use the same operations through
`/api/*` with HTTP Basic or a session cookie plus `X-CSRF-Token`, or through
`/mcp`. All call the same body builders and `queueOp`, so validation, scope
checks, command states and audit rows are shared.

*Why:* one catalogue removes the drift that a second free-form request console
or a second API for AI clients would introduce. The API is an operation call,
not a method/path/body envelope, so it cannot name a route outside the
contract's allow list; server and client ids must be single path segments so an
id cannot redirect the request to another route; and every MCP tool applies the
same route access rule (including `users.manage` for account tools) before it
runs. The panel cannot dial an installation, so every write waits for the box's
next beat. Command request and result bodies stay in memory only, never in
`state.json`. `dry_run` validates without queueing, and
`GET /api/commands/{id}?wait=` gives a near-synchronous read without hiding the
eventual timeout or failure.

*Cost:* a new operation must be added to the catalogue (and its parameters
documented) before a form or API client can use it. There is no free-form
console: one write surface avoids maintaining two vocabularies. REST and MCP
routes stay in one table (`api_routes.go`); a route without an MCP tool is
REST-only by explicit choice (download/config/instance routes).

## The operator's flows

**Enrol a batch.** Generate N join keys in one action, each with a label. Copy
the table, put one key per box's `WEB_UI_CONTROLLER_TOKEN`, then `up -d`. Each
box appears in the fleet table when its first beat lands; the row binds to its
`instance_id` at that moment and its label becomes the name.

**Act on one box.** Pick it from the fleet table. The detail page shows servers
and clients from the last beat, and only the buttons the credential's scopes
allow. A button queues a command; the row shows `pending` until the result
arrives, then the outcome, including a failed one, which is not retried.

**Rotate.** Generate a key for that one box, paste it, restart. The old
credential stops working the moment the new one is used, because the row is
replaced rather than appended.

**Revoke.** Delete the row.

## Roadmap

The build is split into three cuts, each usable on its own. Cuts 1 and 2 are
part of the first release; Cut 3 is built except for the item named below.

### Cut 1 - visible (built)

Store, operator login, `POST /api/register` (verify, upsert, `204`), join keys,
the fleet table, and the standing column.

*Acceptance:* all of it is in `scripts/e2e.sh` and the in-process suite, except
the `heartbeat: 0` case, which the wire cannot express (D9).

### Cut 2 - operable (built)

Command queue, long poll, `start`/`stop` and `suspend`/`activate` buttons, the
`token` field in the enrolment reply, the events page.

*Acceptance:* a command reaches an installation and comes back with its status;
a resent command does not run twice; an expired command never runs; a failed
command is shown as failed and not retried. Verified against the real
installation image (`f16f617a`) as well as in the suite.

### Cut 3 - legible (built, except one item)

Detail page with servers and clients, `.conf` retrieval through command results,
conflict detection, rotation guidance on the row, and a client's `.conf` drawn
as a QR code: `github.com/skip2/go-qrcode` encodes it into a PNG the page embeds,
capped at the format's 2953 bytes so a config past the limit says to download it
instead.

Not built: the **contract-version matrix in a cross-repository e2e**. The
conformance suite runs against this image and the wire; pinning the
installation's digest is the next step and the one place where the other
repository's release can break this one.

## Risks

| Risk | Mitigation |
|------|------------|
| A stolen controller can operate the fleet | Hash-only storage (D2), single-use join keys (D3), deletion is revocation (D5), every command and result in the events log |
| A reverse proxy cuts the long poll | Documented ceiling: proxy read timeout must exceed 30 s. The installation reconnects and re-sends, so a cut costs a round trip, not a command |
| Two boxes share one `instance_id` (a volume copied with its backup) | Not resolved automatically: the later row is marked `conflict` with both source addresses and first-seen times, for a human |
| `state.json` rewritten every beat | Debounced writes (1 s) and a dirty flag; a read-only or full disk keeps serving from memory and logs one event instead of failing requests |
| Contract drift between two implementations | The wire types are copied with a provenance header, `api_version` is a hard gate, and the e2e pins the installation image by digest |

## Open questions

- **Backup of the controller's own state.** `state.json` holds hashes and
  inventory; restoring it is a normal operation, but restoring an older copy
  revokes later enrolments (D5). Whether the UI should warn on import, or offer
  a "re-enrol all" helper, is undecided.
- **Whether the events page needs a retention policy.** A ring of 5000 events
  covers recent queries such as "who stopped that server yesterday" and is not
  history. If that is insufficient, a real store is needed.
- **Whether TOTP belongs here.** Not in cuts 1-3. The service is intended for
  an operator network or behind TLS; public internet exposure would likely
  require TOTP.
