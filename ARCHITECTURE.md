# Architecture

The controller is one Go process, one JSON file and a set of templates. There is
no database, no cache server, no queue service, and nothing listens for the
installations other than a single HTTP route.

## Shape

```
                       operator
                          │  HTTPS, argon2id + signed session cookie
                          ▼
 ┌───────────────────────────────────────────────────────────────────────┐
 │ controller process                                                    │
 │                                                                       │
 │  internal/server (fiber v3)                                           │
 │   ├─ pages:   /, /installations/{id}, /keys, /events, /users,          │
 │   │           /account, /login                                          │
 │   ├─ api:     /api/openapi.json, /api/me, /api/installations,          │
 │   │           /api/events, /api/commands/{id}, /api/operations/{name}  │
 │   ├─ mcp:     POST /mcp (streamable HTTP JSON-RPC)                     │
 │   └─ beat:    POST /api/register  ◄── installation credential          │
 │        │                                                              │
 │        ├──► internal/registry: one waiter per installation, long poll  │
 │        ├──► internal/store:    installations, commands, join keys, events │
 │        └──► views:             html/template, embedded, one file per page │
 └───────┬───────────────────────────────────────────────────────────────┘
         │ volume /var/lib/awg-controller
         ▼
   state.json     debounced atomic write, 1 s
   secret.key     session signing key, generated on first start
   acme/          certificate and account key, acme mode only, 0700
```

The installations point at `POST /api/register` and hold it open:

```
 installation          controller
      │                     │
      │ beat + join key     │
      ├────────────────────►│ hash, look up, issue a credential
      │◄────────────────────┤ 200 {"token":"awgn_…","retry_after_seconds":5}
      │                     │
      │ beat + new token    │
      ├────────────────────►│  ── holds the request up to 25 s ──
      │                     │      ▲
      │                     │      └─ operator presses stop
      │◄────────────────────┤ 200 {"commands":[{id,method,path,expires,…}]}
      │                     │
      │ runs the request    │
      │ against itself      │
      │                     │
      │ beat + results      │
      ├────────────────────►│ command settled, event written
      │◄────────────────────┤ 204
```

## Module tree

One responsibility per package, dependency direction downwards only: `server`
depends on `registry`, `store` and `accounts`; `registry` has no upward import;
`store` depends on `accounts` for the account record and validation; `accounts`
is a leaf with no disk, HTTP or store dependency.

```
cmd/awg-controller/main.go     the commands, startup line, graceful shutdown
cmd/awg-controller/config.go   the variables and the password bootstrap
cmd/awg-controller/tls.go      off/cert/acme, validation, the listener
cmd/awg-controller/certloader.go  reload a certificate pair on renewal
cmd/awg-controller/healthcheck.go  loopback /status with the served scheme
internal/server/app.go         the fiber app, routes, middleware, error mapping
internal/server/authz.go       the route allow list, permissions, scope filtering, template flags
internal/server/users.go       /users, /account, login verification against managed accounts
internal/server/beat.go        POST /api/register: verify, upsert, long poll
internal/server/pages.go       login, logout, /status, the stylesheet
internal/server/fleetpages.go  fleet, detail, keys, events, downloads
internal/server/actions.go     rename, revoke
internal/server/queueops.go    queueOp: the one gate every button goes through
internal/server/operations.go  the one operation catalogue: surface, reason, permission, API params
internal/server/forms.go       shared form/API field-to-JSON request builders
internal/server/api_routes.go  the one /api/* route table: method, pattern, handler, access, MCP tool
internal/server/api_auth.go    Basic/session+CSRF auth and API route authorization
internal/server/api_openapi.go public OpenAPI 3.1 document
internal/server/api_rest.go    /api/* handlers and shared operation invocation
internal/server/api_accounts.go /api/me, /api/me/password, /api/users helpers shared with MCP
internal/server/api_mcp.go     stateless MCP JSON-RPC endpoint dispatching tools over the same operations
internal/server/serveractions.go  create, import, start/stop/delete/update
internal/server/clientactions.go  add, edit and the client verbs
internal/server/readviews.go   the named reads, and how an answer is shown
internal/server/activity.go    a command as a sentence, a state as a word
internal/server/refresh.go     the self-reload while work is in flight
internal/server/eventviews.go  the ring, whole or for one box
internal/server/installationpages.go  the installation and server pages
internal/server/keyactions.go  issue keys, rotate, revoke a key
internal/server/password.go    argon2id, with ceilings on a stored hash
internal/server/session.go     the signed session cookie, CSRF, login budget
internal/server/views*.go      the view structs and the template functions
internal/server/views/         html/template: layout, fleet, detail, keys, events, users,
                               account, login, setup, readcard, work
internal/registry/             waiter table, long poll, queue hand-off
internal/accounts/             roles and permissions, principal, account validation, no I/O
internal/store/                state.json, atomic write, debounce, collections
internal/store/accounts.go    managed accounts: create/update/delete, session versions, events
internal/store/installations.go  the beat pipeline and identity
internal/store/join.go         join keys: issue, redeem, revoke
internal/store/queue.go        command queue, states, expiry
internal/contract/             the wire types, copied from the installation
internal/harness/              a scripted installation, for tests only
```

| Package | Owns | Never does |
|---------|------|------------|
| `main` | reading the environment, building the app, the one summary line | business logic |
| `server` | HTTP, sessions, CSRF, templates, status codes | goroutines that outlive a request, except the registry's waiters |
| `registry` | "which request is waiting for this installation" | storage, HTML |
| `store` | the file, the lock, the schema, the debounce | HTTP, human-readable time |
| `contract` | the copied structs and `api_version` | I/O |
| `accounts` | role/permission catalogue, principal, account validation | disk, HTTP, the store |
| `harness` | a scripted installation: beat in, work out | being imported by non-test code |

`internal/` throughout: there is no exported API here, because nothing imports
this module. The wire types are copied rather than shared (see
[DESIGN.md](DESIGN.md)), so `internal/contract` exists to make the copy obvious
and its provenance greppable.

## Data model

One `state.json`, schema 2, keyed by id. Sizes are in the order of a few tens of
installations and a few hundred commands, so the whole file is read at start
and held in memory.

### installations

| Field | Type | Notes |
|-------|------|-------|
| `id` | string | the controller's row id, stable across credential rotation |
| `name` | string | from the join key's label; editable, and never overwritten by a beat |
| `instance_id` | string | the installation's own, bound on the first beat and immutable after |
| `token_hash` | string | `sha256` hex of the credential; the lookup key |
| `token_prefix` | string | first 8 characters, so the operator can recognise a row |
| `enrolled_via` | string | the join key id, for "which key made this row" |
| `enrolled_at` | float64 | epoch seconds |
| `api_version` | int | last reported |
| `version`, `commit` | string | last reported build |
| `mode`, `rpc`, `token_auth`, `heartbeat` | string, bool | last reported, as the document describes them |
| `scopes`, `capabilities` | []string | last reported |
| `last_seen` | float64 | **controller's** clock, when the last beat arrived |
| `reported_at` | float64 | the installation's own `timestamp`, informational only |
| `uptime` | float64 | last reported |
| `last_ip` | string | the address the last beat came from |
| `observed_interval` | float64 | measured gap between beats, smoothed; the wire carries no interval, so this is the only source |
| `requested_retry` | int | the `retry_after_seconds` this service last asked for |
| `inventory` | object | servers and clients from the last beat |
| `conflict` | string | set when an identity check fails, for a human |

`last_seen` is the controller's clock on purpose: a box's clock is not something
this service can verify, and staleness is a statement about arrival.

`observed_interval` exists because the contract has no field for the
installation's heartbeat interval. Staleness and command expiry are sized by the
measured gap, falling back to what this service asked for, then to a minute.

### commands

| Field | Type | Notes |
|-------|------|-------|
| `id` | string | also the installation's dedup key; never regenerated |
| `installation` | string | row id |
| `method`, `path` | string | the request |
| `has_body` | bool | whether a memory-only body belonged to the request; lets a restart expire it instead of replaying empty |
| `body` | string | base64; **memory only, never written to `state.json`** |
| `label` | string | what the operator called it; the download's filename |
| `created_at` | float64 | |
| `expires_at` | float64 | `now + 3 × interval`, clamped to 60 s … 15 min |
| `state` | string | `pending`, `offered`, `acked`, `failed`, `expired` |
| `attempts` | int | how many times offered |
| `result` | object | `{status, body, truncated, error, at}`; `body` is **memory only**; `body_present` records that a body existed across a restart |

### accounts

Managed accounts beside the built-in operator; the built-in record stays in
`operator` and is always a super administrator.

| Field | Type | Notes |
|-------|------|-------|
| `id` | string | random row id; the session cookie binds to it |
| `username` | string | 1-64 chars, no space/colon/`|`; unique case-insensitively |
| `password_hash` | string | argon2id PHC; never a plaintext |
| `role` | string | `super_admin`, `feature`, `server_admin`, `server_config`, `viewer` |
| `permissions` | []string | custom list for `feature` only, normalised with prerequisites |
| `installation_ids` | []string | empty = all; `server_config` requires at least one |
| `disabled` | bool | a disabled account verifies the password, then refuses |
| `session_version` | uint64 | monotonic; any edit bumps it and invalidates old cookies |
| `created_at`, `updated_at` | float64 | epoch seconds |

`account_generation` at the top level is the persisted floor for
`session_version`, so deleting and recreating a username cannot reuse a version.

### join_keys

| Field | Type | Notes |
|-------|------|-------|
| `id`, `name` | string | the label becomes the installation's name |
| `hash`, `prefix` | string | stored the same way as credentials |
| `created_at`, `expires_at` | float64 | 24 h default |
| `max_uses`, `uses` | int | 1 by default, counted per newly bound `instance_id` |
| `bound_instance` | string | set for a rotation key: only this `instance_id` may redeem it |
| `installations` | []string | the `instance_id`s this key enrolled |
| `revoked_at` | float64 | set instead of deleted, so the audit trail survives |

### events

A ring of 5000, newest first: `{at, kind, installation, actor, detail, ip}`.
Kinds: `enrolled`, `rotated`, `beat-refused`, `contract-too-new`, `conflict`,
`command-queued`, `command-acked`, `command-failed`, `command-expired`,
`join-key-issued`, `join-key-revoked`, `login`, `login-failed`, `renamed`,
`revoked`, `setup`, `account-created`, `account-updated`, `account-deleted`,
`store-error`.

## HTTP surface

| Route | Auth | Purpose |
|-------|------|---------|
| `POST /api/register` | Bearer (credential or join key) | the beat; long-polls for work |
| `GET /status` | none | uptime and counts, for `HEALTHCHECK`; no credential |
| `GET /login`, `POST /login` | none + CSRF on the POST | the way in |
| `POST /logout` | session + CSRF | ends every session of the signed-in account |
| `GET /` | session | the fleet table |
| `GET /installations/{id}` | session | one installation: its summary |
| `GET /installations/{id}/{section}` | session | `instance`, `activity`, `diagnostics`, `danger` |
| `GET /installations/{id}/servers/{sid}` | session | one server: its summary |
| `GET /installations/{id}/servers/{sid}/{section}` | session | `clients`, `settings`, `diagnostics`, `danger` |
| `GET /keys`, `GET /events` | session + permission (scope-filtered) | join keys, the ring |
| `GET /users`, `POST /users`, `POST /users/{id}`, `POST /users/{id}/delete` | session + `users.manage` + CSRF on writes | the account table (super administrators) |
| `GET /account`, `POST /account/password` | session (+ CSRF on write) | a managed account's own password |
| `GET /api/openapi.json` | public | OpenAPI 3.1 document and operation catalogue |
| `GET /api/me`, `POST /api/me/password` | Basic or session (+ CSRF on write) | account view / change own password |
| `GET /api/users`, `POST /api/users`, `PUT/DELETE /api/users/{id}` | Basic or session (+ CSRF on write) + `users.manage` | account CRUD (built-in operator read-only) |
| `GET /api/version` | Basic or session | running build information |
| `GET /api/installations`, `GET /api/installations/{id}` | Basic or session + `fleet.view` (scope-filtered) | installations with the last beat's inventory |
| `GET /api/events` | Basic or session + `events.view` (scope-filtered) | audit ring, `limit` 1-5000 |
| `POST /api/operations/{name}` | Basic or session (+ CSRF on write) + operation permission + scope | validate (`dry_run`) or queue one catalogue operation |
| `GET /api/commands/{id}` | Basic or session + `commands.read` + command scope | command state/result; `wait=0-25` holds for settlement |
| `POST /mcp` | Basic or session + CSRF on write | stateless MCP JSON-RPC (initialize, ping, tools/list, tools/call, batches; GET/DELETE 405) |
| `GET /commands/{id}/body` | session + `commands.read` + command scope | a result body as a download |
| `GET /static/app.css` | none | the one stylesheet |
| `POST /installations/{id}/fetch` | session + `commands.read` + scope + CSRF | queue one named read |
| `POST /installations/{id}/servers` | session + `servers.create` + scope + CSRF | create a server |
| `POST /installations/{id}/servers/import` | session + `servers.create` + scope + CSRF | import a .conf |
| `POST /installations/{id}/servers/{sid}/start`, `…/stop`, `…/update` | session + `servers.update` + scope + CSRF | start, stop, edit |
| `POST /installations/{id}/servers/{sid}/delete` | session + `servers.delete` + scope + CSRF | delete a server |
| `POST /installations/{id}/servers/{sid}/clients` | session + `clients.manage` + scope + CSRF | add a client |
| `POST /installations/{id}/servers/{sid}/clients/{cid}/{action}` | session + `clients.manage` + scope + CSRF | suspend, activate, delete, update |
| `POST /installations/{id}/rename` | session + `installations.rename` + scope + CSRF | rename the row |
| `POST /installations/{id}/rotate` | session + `keys.issue` + scope + CSRF | issue a single-use key for it |
| `POST /installations/{id}/delete` | session + `installations.delete` + scope + CSRF | revoke |
| `POST /keys/new` | session + `keys.issue` + unrestricted scope + CSRF | issue N keys with one label prefix |
| `POST /keys/{id}/revoke` | session + `keys.revoke` + unrestricted scope + CSRF | revoke a key |

`POST /api/register` is the installation beat's own credential route and can
hold a connection open. Everything it answers is either `200` with work or a
credential, `204` with nothing, `400` for a body that is not a beat, `401` for a
credential it cannot place, `409` for an identity mismatch, `413` for a body over
1 MiB, or `426` for an `api_version` it does not speak.

The controller's centralized JSON API lives under `/api/*` and `/mcp`. Every
REST route is declared in `api_routes.go` (method, pattern, handler, access rule,
optional MCP tool); registration, authorization and `tools/list` all use that
table. `api_auth.go` accepts `Authorization: Basic` (CSRF-exempt) or a session
cookie, requiring `X-CSRF-Token` on cookie writes; secure responses use
`__Host-` cookie names. Sensitive responses default
to `Cache-Control: no-store` (only the static CSS and icon opt into caching),
covering every page, config download, `/api/*` and `/mcp`. Errors are
`{"error":"sentence"}`. Every contract operation is one entry in
`operationSpecs`; `forms.go` builds its request body for both the HTML form and
`POST /api/operations/{name}` (literal paths in the route table), and `queueOp`
is the final gate to the command queue. Server and client ids are validated as
single path segments before they enter an operation path. `/api/commands/{id}?wait=` polls the
command store for up to 25 seconds; `/mcp` exposes the same operations as
flattened MCP tools with annotations, JSON-RPC batches and the installation
panel's tool names, and returns the same payloads. HTML mutations still use
session cookies plus CSRF and are unchanged.

Every non-public route passes `Server.authorize` before its handler. Session
routes go through the cookie path; `/api/*` and `/mcp` go through `authorizeAPI`,
which accepts Basic or the session cookie with CSRF on cookie writes. Page/form
routes use `enforceAccess` and the
allow list in `internal/server/authz.go`; `/api/*` routes use the access rule in
`api_routes.go`. `/mcp` admits any authenticated account, then applies the
tool's own route access rule (including `users.manage` for account tools), and
operation tools re-check permission and installation scope in the shared
operation handler. The handler then reads the account from request locals;
`scopeFlags` turns the same permissions into the template's button flags, so a
page never offers a form the middleware would refuse. `commandBody` resolves the
command's installation for its scope check; the fleet, API and events handlers
filter by `visibleInstallations` and `filterEventViews`; `fillCountsFor` counts
only the installations in scope. API auth/validation errors use the simple
`{"error":"sentence"}` shape; the beat keeps its original error shape.

## The beat pipeline

1. **Body limit and read.** Over 1 MiB is `413`; a body that is not a beat is
   `400`. Both write one `beat-refused` event, throttled per source, and the body
   is never logged.
2. **Contract.** An `api_version` above what this build speaks is `426` and
   `contract-too-new`, and nothing of the document is written: a revision above
   ours may have redefined any field of it.
3. **Credential.** Hash the Bearer value and look it up among installations; if it
   is not there, look it up among join keys that are unexpired, unrevoked and
   under their use count. One answer for every failure: `401`.
4. **Identity.** A known credential whose `instance_id` differs from its row's is
   `409` and a `conflict` event, and the row is marked rather than rewritten. A
   join key for an `instance_id` that already has a row is a rotation: the row is
   reused and its hash replaced.
5. **Upsert.** Counts, mode, scopes, inventory, uptime and `reported_at` are
   replaced wholesale — a beat is a snapshot, never a patch. `last_seen` comes from
   the controller's clock, `observed_interval` from the gap since the last beat.
6. **Enrolment.** A join key is exchanged for a fresh `awgn_…`: its hash is
   stored on the row, the key's use count moves, and the plaintext travels in
   `token`, in this reply and nowhere else. The reply asks for
   `retry_after_seconds: 5`, because an installation answered in under a second
   falls back to its configured interval and would idle for a minute first.
7. **Results.** Every result in the beat is applied to its command: `acked` for a
   2xx, `failed` for anything else, an event either way, and a result for an
   already-settled command is ignored rather than applied twice.
8. **Work.** The waiter hands over the oldest four pending commands, marking them
   `offered`, and holds until there is work, the installation goes away, a newer
   beat of the same installation takes the queue, or `min(wait_seconds, 25)`
   elapses. An idle reply is never faster than one second, because the
   installation treats a fast reply as "not a long poll" and drops back to its own
   interval.

## Command lifecycle

```
                      operator presses stop
                               │
                               ▼
                          ┌─────────┐   offered to a beat   ┌─────────┐
                          │ pending ├──────────────────────►│ offered │
                          └────┬────┘                       └────┬────┘
                               │                                 │
                    past expires_at                     result arrives
                               │                          ┌──────┴──────┐
                               ▼                          ▼             ▼
                          ┌─────────┐                 2xx│        other│
                          │ expired │◄─── beat without ───┘             │
                          └─────────┘     confirmation        ┌─────────▼┐
                               ▲                              │  failed  │
                               │                              └──────────┘
                        (nobody ever comes back)
```

`expired` is reached two ways: a sweep every 30 s settles commands past
`expires_at`, or a result arrives after expiry, in which case it is recorded and
ignored. A command in `offered` that is never confirmed returns to the queue — the
same `id` is offered again, and the installation answers from its memory of that
id: it runs once and re-sends the answer it gave. That memory holds 128 ids for
an hour, which is why `expires_at` is capped at 15 minutes: a re-offer always
falls inside the window, so a command cannot be run twice by being retried late.
A duplicate result for an id already settled is ignored. A failed command is
never retried: the installation ran it, and the failure is an answer.

A second beat from the same installation releases the first, which answers with
`retry_after_seconds: 5` rather than a bare `204` — a `204` in a millisecond is
what makes the installation fall back to its interval, and a duplicate process
would then idle for a minute instead of five seconds.

## Durability

- Writes are debounced: the in-memory state is authoritative, a dirty flag is set
  on every change, and a writer goroutine flushes at most once a second with
  write-temp-and-rename, `0600`.
- A flush failure (read-only volume, full disk) is logged once per cause and the
  service keeps serving from memory. Refusing requests because the disk is full
  would take the fleet view down for a reason unrelated to the fleet.
- `state.json` that cannot be parsed stops the process instead of starting empty:
  a fresh file would revoke every installation in the fleet (see
  [DESIGN.md](DESIGN.md), D5).
- `secret.key` is generated on first start, `0600`, and signs the session cookie.
  Losing it logs operators out; losing `state.json` revokes the fleet.
- The operator's password hash is written with a synchronous flush before the
  listener starts, so a crash cannot leave the panel without a way in.

## Deployment

One container, one volume, one port. TLS is terminated by the process — a PEM
pair on disk (`CONTROLLER_TLS_MODE=cert`), or a Let's Encrypt certificate it
obtains and renews itself over TLS-ALPN-01 (`CONTROLLER_TLS_MODE=acme`) — or by a
reverse proxy in front of it, with `CONTROLLER_TRUST_PROXY` set so the client
address comes from the forwarded header, and `CONTROLLER_SECURE_COOKIE` when the
proxy terminates TLS and this build cannot see it.

```
        operator ──► :443 Caddy/nginx ──► controller :8443 ──► volume
                                            ▲
        installations ──► https://panel.example.com/api/register ──┘
```

The proxy's read timeout must exceed 30 s (nginx: `proxy_read_timeout 75s`). A
proxy that cuts at 15 s turns every idle beat into a reconnect and is the one
deployment mistake this service cannot work around.

There is no `NET_ADMIN`, no `/dev/net/tun`, no privileged port and no host
network. The image runs as uid 65532 on a static binary; its only executables are
busybox (the base image's) and this program.

## Observability

- One startup line: version, commit, port, data directory, and the counts of
  installations, keys and live waiters. The generated password is the one thing
  printed once and never again.
- `GET /status`: uptime, counts, the contract version. No credentials.
- The events ring is the audit trail; the operator's page is a view of it.
- A refused beat writes one event per source per five minutes, so a revoked box
  beating forever cannot fill a disk.

## Testing

| Layer | What it proves |
|-------|----------------|
| `internal/store` unit | debounce, atomic write, restart, join-key use counting, the command lifecycle, expiry, staleness |
| `internal/server` in process | the whole pipeline through the real router and middleware: enrol, refuse, 426, 409, revoke, a command reaching a held beat and its result settling it, the login form and CSRF, the pages rendering |
| `internal/harness` | a scripted installation: beat in, work out, an id runs once, an expired command is not run |
| `scripts/e2e.sh` | the real image over TCP: enrol, beat, every refusal, queue, acknowledge, revoke, and the page showing it settled |

The harness is the only way a test talks to an installation; a test that needs
the outside world is a test that needs a fake. `scripts/e2e.sh` is the only place
a port is opened, and it cleans up after itself.


## Reads: how a page shows something it has not been told

The beat carries an inventory - servers, clients, counters, expiry - and nothing
else. Everything a page needs beyond that is a *read*: a named GET, queued as a
command like any other, answered on the next beat.

```
 page            POST /fetch {view=server-info, sid=s9}
   │                        │
   │                        ├─ label = "view:server-info:s9"
   │                        └─ command GET /api/servers/s9/info
   │                                   │
   │                                   ▼   next beat
   │                        result body, base64 (memory only)
   │                                   │
   └──── page renders ────────────────►│  json.Indent if it is JSON,
        the newest command with        │  as-is if it is a .conf or a link,
        that label, plus its age       │  a download link always
```

`LatestCommandsByLabel` is the whole lookup: a page calls it once for the row
and gets the newest command per label, so every read card and every client on
that page shares one locked pass instead of scanning the store per card. The
label *is* the key, and a fresh read replaces the one before it. That is why no
new collection was needed for reads - they are commands that happen to carry a
body someone wants to look at. The installation instance page and the server
pages that do not draw read cards skip the lookup entirely.

Replacing the read with a stored answer would have been wrong twice: it would be
a cache with no invalidation (the box changes its own state), and it would grow
the state file with copies of configs that carry private keys.

## Why the pages know so little

Every action the panel offers is one entry in `contract.Ops` - copied from the
installation's `controllerRoutes`. A page names an operation (`server.start`),
`queueOp` looks it up, checks the scope, substitutes the ids and queues it. There
is no second list of endpoints in the templates and no route built from strings in
a handler, so "what may a button do" is answerable by reading one table.
`internal/server/operations.go` is the companion table for the contract: every
operation is a form, a named read, or explicitly not offered, with its permission
and API parameters, and `queueOp` refuses anything outside it. Forms, `/api/*`
and `/mcp` all consume this one catalogue and the shared builders in `forms.go`.
`commands.run` was retired with the free-form console; stored feature accounts
carrying it are normalised to `commands.read`.


## Five pages per object, not one long page

One installation and one server each answer five different questions - is it
healthy, what does it hold, what was asked, what does the API say, how do I remove
it - and each answer is a route of its own. The row of links under the title is a
set of pages, the current one marked `aria-current`.

Tabs were the first attempt and a single long page the second. A tab hides a
section from everybody who does not already know it is there; one long page keeps
four sections of noise under the one that was asked for, and cannot be linked to.
The person this panel is for opens it twice a month. The same reasoning moves the readers - the
`GET`s the panel cannot make on its own - below the content they describe and
labels them **Read** / **Read again**, and it turns a queued command into a sentence
(`internal/server/activity.go`: "Stop hk-01 · done · 2m ago") rather than a
method, a path and the word `acked`.

A page with a pending command carries a `meta http-equiv=refresh` built in Go
(`refreshFor`): it reloads every four seconds and comes back to the same page,
so pressing **Config** ends with the file one press away instead of with an
operator guessing when to reload. The tag is emitted only while something is
pending, which is what keeps it from fighting somebody who is typing.
