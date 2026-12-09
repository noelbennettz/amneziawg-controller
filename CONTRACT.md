# The wire contract

Copied from `noelbennettz/amneziawg-ui` at commit `2ddc79b`, from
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
