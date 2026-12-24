# The wire contract

Copied from `noelbennettz/amneziawg-ui` at commit `f16f617` (unchanged since
`2ddc79b`), from
`web-ui/api/controller.go` and `web-ui/api/types.go`, where `ControllerAPIVersion`
is **4**. The installation's `DOCS.md` (section *Central control panel*) is the
authoritative prose; this file is the receiver's copy of the shapes, kept here so
that the controller can be read without the other repository open.

When the installation bumps `ControllerAPIVersion`, re-copy this file and record
the new commit at the top. That is the whole update procedure, and it is
deliberate: two implementations that share a struct cannot discover that the
contract is underspecified; a receiver that copies it can.

## One installation's document

`GET /api/instance` answers this on a pull-mode installation, and a push-mode
beat is the same struct flattened, plus a few fields.

| Field | Type | Meaning |
|-------|------|---------|
| `instance_id` | string | stable id generated on the installation's config volume; survives restarts, renames, address changes and backup/restore |
| `api_version` | int | `4` at the time of this copy |
| `version`, `commit` | string | the installation's build |
| `total_servers`, `total_clients`, `active_servers` | int | counts |
| `uptime_seconds` | float64 | how long the installation's process has run |
| `timestamp` | float64 | epoch seconds, when the document was composed |
| `capabilities` | []string | areas the build serves: `servers`, `clients`, `traffic`, `settings`, `diagnostics`, `backup` |
| `controller` | object | see below |
| `inventory` | object | servers and clients; **only** in a beat, never in `GET /api/instance` |

`capabilities` describes the build; `controller.scopes` describes the credential.
They are different questions and the controller must not treat one as the other:
a box with no token still advertises every capability it serves.

## controller

| Field | Type | Meaning |
|-------|------|---------|
| `enabled` | bool | true in any document that was served at all (a disabled installation answers `403`) |
| `mode` | string | `pull`, `push` or `both` |
| `token_auth` | bool | whether `Authorization: Bearer` is accepted inbound |
| `heartbeat` | bool | whether this box posts beats |
| `rpc` | bool | whether the reply to a beat is executed |
| `scopes` | []string | `instance`, `servers`, `clients`, `traffic`, `diagnostics` |

`mode` is what tells the controller whether a call-in is possible at all. In
`push` mode there is no inbound surface, so the controller never dials — see
[DESIGN.md](DESIGN.md).

The inventory is a snapshot of names, addresses, statuses, counters and expiry
times. It has nowhere to put a private key, a preshared key or a `.conf`, which
is what keeps every receiver from becoming a credential store.

## The beat

`POST /api/register`, `Content-Type: application/json`,
`Authorization: Bearer <credential>`. The body is the document above, plus:

| Field | Type | Meaning |
|-------|------|---------|
| `wait_seconds` | int | how long the installation will hold the request; the controller caps at 25 |
| `results` | array | answers to the previous reply's commands, sent until taken |

Body limit on the controller's side: 1 MiB. A beat that exceeds it is refused
with `413`, which is a sign the cap needs raising, not one to accept anything.

## The reply

| Field | Type | Meaning |
|-------|------|---------|
| `token` | string | a credential the controller issued; **only** in the reply to the enrolling beat |
| `commands` | array | work to run, in order |
| `retry_after_seconds` | int | overrides the installation's interval for the next beat; the installation clamps it |

An empty reply is `204`. A reply with `token` or `commands` is `200`.

## A command

| Field | Type | Meaning |
|-------|------|---------|
| `id` | string | chosen by the controller; the installation runs an id once |
| `method` | string | `GET`, `POST`, `PUT`, `DELETE` |
| `path` | string | a path of the installation's own API, e.g. `/api/servers/s1/stop` |
| `body` | string | JSON body, base64; empty when there is none |
| `expires` | float64 | epoch seconds; past it the installation does not run the command |

## A result

| Field | Type | Meaning |
|-------|------|---------|
| `id` | string | the command's id |
| `status` | int | the status the installation's own handler returned |
| `body` | string | response body, base64, capped by the installation (256 KiB) |
| `truncated` | bool | the cap was hit |
| `error` | string | the command **did not run** (expired, unparseable); a request that ran and failed reports its status instead |

## What a credential reaches

The installation keeps one table — `httpapi.ControllerAllowed` — and it decides
both pull calls and command execution. Copied from `internal/httpapi/instance.go`:

| Scope | Routes |
|-------|--------|
| `instance` | `GET /api/instance` |
| `servers` | `GET/POST /api/servers`, `POST /api/servers/import`, `PUT/DELETE /api/servers/{id}`, `POST /api/servers/{id}/start`, `POST /api/servers/{id}/stop`, `GET /api/servers/{id}/info`, `GET /api/servers/{id}/config`, `GET /api/servers/{id}/config/download` |
| `clients` | `GET /api/clients`, `GET/POST /api/servers/{id}/clients`, `PUT/DELETE /api/servers/{id}/clients/{clientId}`, `PUT …/allowed-ips`, `PUT …/i-settings`, `GET …/config`, `GET …/config-both`, `GET …/link`, `POST …/suspend`, `POST …/activate`, `POST …/reset-traffic`, `PUT …/suspend-time` |
| `traffic` | `GET /api/traffic` |
| `diagnostics` | `GET /api/system/status`, `GET /api/system/diagnostics` |

Not in any scope, and therefore out of reach for a command as well: the
installation's settings, its audit log, backup and restore, `/api/version`,
`refresh-ip` and the default i-settings. The list is an allowlist: a route added
later is closed until it is added, on purpose.

## Answers the controller must produce

| Situation | Status | Controller event |
|-----------|--------|------------------|
| credential or join key unknown, expired, revoked, exhausted | `401` | `beat-refused` |
| `api_version` above what the controller speaks | `426` | `contract-too-new` |
| known credential, different `instance_id` | `409` | `conflict` |
| body over 1 MiB | `413` | `beat-refused` |
| nothing to say | `204` | — |
| work, or a credential being issued | `200` | `enrolled`, `command-queued` |

`401` never distinguishes "no such credential" from "malformed": the installation
logs one line and retries either way, and the difference is not the
installation's business.

## Rules the controller must not break

- **Never send a command when `rpc` is false.** The installation ignores the
  field, and a queued command would sit until it expired.
- **Never send a command when `api_version` is below 3.** Revisions 1–2 read the
  reply as empty, and the queue would fill with commands nobody runs.
- **Bind `instance_id` once.** It is the primary key for everything after the
  first beat; a row whose `instance_id` changes is a conflict, not an update.
- **Issue a credential only in the enrolling reply**, never in a later one: a
  later reply carrying `token` replaces the stored credential without asking,
  which is a rotation nobody requested.
- **Never trust `timestamp` for staleness.** Use the controller's own clock.
- **Never log a credential, in either direction.** Prefixes only, and only where
  the operator needs to tell two rows apart.
- **Keep the re-offer inside an hour.** The installation remembers executed ids
  for one hour and the last 128 of them; past that a re-delivered command runs
  again. `expires` (at most 15 minutes) is what keeps a re-offer inside the
  window, so the two limits have to be reasoned about together.

## Limits the installation enforces

| Limit | Value | Consequence for the controller |
|-------|-------|--------------------------------|
| one command | 30 s | a slower request comes back as `error`, not as a status |
| result body | 256 KiB | longer bodies arrive `truncated`; ask for less |
| executed ids | 128, remembered 1 h | re-offer only inside the window |
| long poll | 25 s (`wait_seconds` capped) | the controller must answer within it; its own client timeout is that plus 15 s |
| beat body | whatever the controller accepts | 1 MiB is the controller's own cap |

## Conformance checks the controller's e2e must run

1. A beat carrying a join key is answered `200` with `token`, and the next beat
   with that token is accepted.
2. A command with `POST` reaches a real installation and its result carries the
   handler's status and body.
3. The same command id delivered twice runs once.
4. A command past `expires` is not run, and its result carries `error`.
5. A route outside the scopes comes back `403` in the result.
6. A beat with a revoked credential is `401`.
7. A beat with `api_version` 5 is `426`, and the row is left untouched.
8. An installation with `heartbeat: 0` appears once and is never marked offline.

## What the receiver relies on, and what the wire does not say

These are the places where the shape of the document is thinner than a receiver
would like. Each was read out of the installation's source, not out of its prose.

**`controller.heartbeat` means "push mode is on", not "the beats repeat".**
`internal/httpapi/instance.go` fills it from `Controller.Pushes()`, which stays
true for an installation started with `WEB_UI_CONTROLLER_HEARTBEAT_SECONDS=0`. No
field carries "I will not beat again", so a receiver cannot learn it from the
document: silence has to be measured, which is what the controller does
(`observed_interval` and the standing column in `DOCS.md`).

**There is no heartbeat interval on the wire.** `InstanceInfo` has
`uptime_seconds` and `timestamp` and nothing about cadence, and `wait_seconds` is
how long this beat may be held, not how often the next one comes. A receiver that
wants to size staleness or a command's life has to measure the gap between beats,
or steer it with `retry_after_seconds`.

**A credential and a join key have a 32-character floor.**
`internal/config/controller.go` refuses a `WEB_UI_CONTROLLER_TOKEN` shorter than
`MinTokenLength` (32) at startup, before it ever beats. Every secret this service
issues is `prefix + 32 characters of base64url` = 36–37 characters.

**The registration URL is the installation's whole URL.**
`internal/controllerlink/beat.go` posts to `WEB_UI_CONTROLLER_URL` as given, so the
operator has to write this panel's route in full
(`https://panel.example.com/api/register`). The installation's own
`docker-compose.example.yml` shows `/instances/register`, which is an example of a
path, not the path this service serves.

**`id` and `expires` are required in practice, and both are `omitempty`.**
`internal/controllerlink/execute.go` refuses to deduplicate a command with an
empty id and skips the expiry check when `expires` is absent. A command without
the id would run once per delivery; one without the expiry would run whenever it
arrived.

**A reply faster than one second is not a long poll.** `nextDelay` in
`internal/controllerlink/beat.go` treats a reply inside `fastReply` (1 s) as
the sign of a plain endpoint and falls back to the configured interval; a reply
that took longer, even an empty `204`, sends the installation straight back.
`retry_after_seconds` is clamped to 5 s … 1 h (`clampRetry`).

**An empty reply can be `204` with no body at all.** The installation answers a
`204` by decoding nothing and treating the wait as over.

## Where the conformance checks live

| Check | Where it runs |
|-------|----------------|
| a join key is answered `200` with `token`, and the next beat with it is accepted | `internal/server/pipeline_test.go`, `scripts/e2e.sh` |
| a `POST` reaches an installation and the result carries its status and body | `scripts/e2e.sh` (against the image), and by hand against a real installation |
| the same command id delivered twice runs once | `internal/server/command_test.go`, `internal/harness` |
| a command past `expires` is not run and answers with `error` | `internal/harness` (`execute`), `internal/store` expiry sweep |
| a route outside the scopes is refused | `internal/server/pages_test.go`, `scripts/e2e.sh` (400 before it is queued) |
| a revoked credential is `401` | `internal/server/pipeline_test.go`, `scripts/e2e.sh` |
| `api_version` 5 is `426` and the row is untouched | `internal/store/store_test.go`, `internal/server/pipeline_test.go`, `scripts/e2e.sh` |
| an installation with heartbeat `0` appears once | not provable from the wire — see above; it appears and keeps beating |

## The allow list, verbatim

A controller credential is not an administrator of the installation: it reaches
the tunnels and nothing else. The installation keeps that list by hand
(`internal/httpapi/instance.go`, `controllerRoutes`) and the controller keeps a
copy of it in `internal/contract/ops.go`. These are the twenty-eight entries, which is
also the exact ceiling of what a panel button or named read can do:

| Scope | Method | Route |
|---|---|---|
| instance | GET | `/api/instance` |
| servers | GET | `/api/servers` |
| servers | POST | `/api/servers` |
| servers | POST | `/api/servers/import` |
| servers | PUT | `/api/servers/:id` |
| servers | DELETE | `/api/servers/:id` |
| servers | POST | `/api/servers/:id/start` |
| servers | POST | `/api/servers/:id/stop` |
| servers | GET | `/api/servers/:id/info` |
| servers | GET | `/api/servers/:id/config` |
| servers | GET | `/api/servers/:id/config/download` |
| clients | GET | `/api/clients` |
| clients | GET | `/api/servers/:id/clients` |
| clients | POST | `/api/servers/:id/clients` |
| clients | PUT | `/api/servers/:id/clients/:clientId` |
| clients | DELETE | `/api/servers/:id/clients/:clientId` |
| clients | PUT | `/api/servers/:id/clients/:clientId/allowed-ips` |
| clients | PUT | `/api/servers/:id/clients/:clientId/i-settings` |
| clients | GET | `/api/servers/:id/clients/:clientId/config` |
| clients | GET | `/api/servers/:id/clients/:clientId/config-both` |
| clients | GET | `/api/servers/:id/clients/:clientId/link` |
| clients | POST | `/api/servers/:id/clients/:clientId/suspend` |
| clients | POST | `/api/servers/:id/clients/:clientId/activate` |
| clients | POST | `/api/servers/:id/clients/:clientId/reset-traffic` |
| clients | PUT | `/api/servers/:id/clients/:clientId/suspend-time` |
| traffic | GET | `/api/traffic` |
| diagnostics | GET | `/api/system/status` |
| diagnostics | GET | `/api/system/diagnostics` |

`GET /api/instance` is on the list but answers 403 unless the installation's own
pull switch is on, so a push-mode box refuses it. The panel therefore never asks
for it: a beat already carries that document, and the installation page renders it
from the beat.

The controller does not render a button or form for every entry above:
`internal/server/operations.go` names each route as a form, a named read, or not
offered with its reason. The client editor's single `PUT` carries allowed IPs,
I-settings, expiry and the counter reset; instance info and the inventory-backed
lists come from the beat. The free-form request console was removed; the
controller's own centralized JSON API (`/api/*`) and MCP endpoint (`/mcp`) use
the same operation catalogue: all twenty-eight contract operations are exposed,
and the surface field says which of them the HTML panel offers as forms or
named reads.

**Outside every scope, by the installation's decision:** `GET/PUT /api/settings`,
`POST /api/settings/webhook/test`, `GET /api/system/audit-log`,
`POST /api/system/refresh-ip`, `GET /api/system/iptables-test`, `GET /api/version`,
`GET /api/default-i-settings`, `POST /api/backup`, `POST /api/backup/restore`.
That comment in the installation's source says it plainly: a controller token is a
second administrator *for the tunnels*, not for the installation. The panel
inherits the boundary rather than working around it — the alternative is storing
each box's admin password, which is exactly what the scopes exist to avoid.

So "everything the box's own panel can do" is reachable in three ways, and the
third is a limit worth stating once: the inventory on every beat (servers,
clients, counters, expiry), the twenty-eight routes above, and the box's own panel for
the installation's settings, audit log and backup.
