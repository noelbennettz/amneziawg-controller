# Architecture

The controller is one Go process, one JSON file and a set of templates. There is
no database, no cache server, no queue service, and nothing listens for the
installations other than a single HTTP route.

## Shape

```
                       operator
                          │  HTTPS, argon2id + session cookie
                          ▼
 ┌────────────────────────────────────────────────────────────────────────┐
 │ controller process                                                     │
 │                                                                        │
 │  server (fiber v3)                                                     │
 │   ├─ UI:      /, /installations/{id}, /keys, /events, /login           │
 │   ├─ API:     /api/installations, /api/join-keys, /api/events          │
 │   └─ beat:    POST /api/register  ◄── the only unauthenticated route   │
 │        │                                                               │
 │        ├──► registry: one waiter per installation, long poll           │
 │        ├──► store:    installations, commands, join keys, events       │
 │        └──► views:    html/template, one file per page                 │
 └───────┬────────────────────────────────────────────────────────────────┘
         │ volume /var/lib/awg-controller
         ▼
   state.json     debounced atomic write, 1 s
   secret.key     session signing key, generated on first start
```

The installations point at `POST /api/register` and hold it open:

```
 installation          controller
      │                     │
      │ beat + join key     │
      ├────────────────────►│ hash, look up, enrol
      │◄────────────────────┤ 200 {"token":"awgn_…"}
      │                     │
      │ beat + new token    │
      ├────────────────────►│  ── holds the request up to 25 s ──
      │                     │      ▲
      │                     │      └─ operator presses stop
      │◄────────────────────┤ 200 {"commands":[{id,method,path,…}]}
      │                     │
      │ runs the request    │
      │ against itself      │
      │                     │
      │ beat + results      │
      ├────────────────────►│ command acked, event written
      │◄────────────────────┤ 204
```

## Module tree

One responsibility per package, dependency direction downwards only: `server`
depends on `registry` and `store`; `registry` depends on `store`; nothing under
`store` imports anything above it.

```
cmd/awg-controller/main.go    flags, TLS, startup summary, graceful shutdown
internal/server/              fiber app, routes, middleware, session, views
internal/server/views/        html/template: fleet, detail, keys, events, login
internal/registry/            waiter table, long poll, queue hand-off
internal/store/               state.json, atomic write, debounce
internal/store/join.go        join keys: issue, redeem, revoke
internal/store/commands.go    queue, states, expiry sweep
internal/contract/            the wire types, copied from the installation
internal/harness/             a fake installation for tests
```

| Package | Owns | Never does |
|---------|------|-----------|
| `main` | reading the environment, building the app, the one summary line | business logic |
| `server` | HTTP, sessions, CSRF, templates, status codes | goroutines that outlive a request, except the registry's waiters |
| `registry` | "which request is waiting for this installation" | storage, HTML |
| `store` | the file, the lock, the schema, the debounce | HTTP, human-readable time |
| `contract` | the copied structs and `api_version` | I/O |
| `harness` | a scripted installation: beat in, work out | being imported by non-test code |

`internal/` throughout: there is no exported API here, because nothing imports
this module. The wire types are copied rather than shared (see
[DESIGN.md](DESIGN.md)), so `internal/contract` exists to make the copy obvious
and its provenance greppable.

## Data model

One `state.json`, four collections, all keyed by id. Sizes are in the order of a
few tens of installations and a few hundred commands, so the whole file is read
at start and held in memory.

### installations

| Field | Type | Notes |
|-------|------|-------|
| `id` | string | the controller's row id, stable across credential rotation |
| `name` | string | from the join key's label; editable |
| `instance_id` | string | the installation's own, bound on the first beat and immutable after |
| `token_hash` | string | `sha256` hex of the credential; the lookup key |
| `token_prefix` | string | first 8 characters, so the operator can recognise a row |
| `enrolled_via` | string | join key id, for "which key made this row" |
| `enrolled_at` | float64 | epoch seconds |
| `api_version` | int | last reported |
| `version`, `commit` | string | last reported build |
| `mode` | string | `pull`, `push` or `both` |
| `rpc` | bool | whether the reply to its beat is executed |
| `scopes`, `capabilities` | []string | last reported |
| `interval` | int | heartbeat seconds, as configured on the box |
| `last_seen` | float64 | **controller's** clock, when the last beat arrived |
| `reported_at` | float64 | the installation's own `timestamp`, informational only |
| `uptime` | float64 | last reported, for conflict detection |
| `inventory` | object | servers and clients from the last beat |
| `conflict_of` | string | set when two rows share one `instance_id` |

`last_seen` is the controller's clock on purpose: a box's clock is not something
this service can verify, and staleness is a statement about arrival.

### commands

| Field | Type | Notes |
|-------|------|-------|
| `id` | string | also the installation's dedup key |
| `installation` | string | row id |
| `method`, `path`, `body` | string | the request, body base64 |
| `created_at` | float64 | |
| `expires_at` | float64 | `now + 3 × interval`, clamped to 60 s … 15 min |
| `state` | string | `pending`, `offered`, `acked`, `failed`, `expired` |
| `attempts` | int | how many times offered |
| `result` | object | `{status, body, truncated, error}` |

### join_keys

| Field | Type | Notes |
|-------|------|-------|
| `id`, `name` | string | the label becomes the installation's name |
| `hash`, `prefix` | string | stored the same way as credentials |
| `created_at`, `expires_at` | float64 | 24 h default |
| `max_uses`, `uses` | int | 1 by default; counted per newly bound `instance_id` |
| `revoked_at` | float64 | set instead of deleted, so the audit trail survives |

### events

A ring of 5000, newest first: `{at, kind, installation, actor, detail, ip}`.
Kinds include `enrolled`, `beat-refused`, `contract-too-new`, `conflict`,
`command-queued`, `command-acked`, `command-failed`, `command-expired`,
`join-key-issued`, `join-key-revoked`, `login`, `login-failed`, `revoked`.

## HTTP surface

| Route | Auth | Purpose |
|-------|------|---------|
| `POST /api/register` | Bearer (credential or join key) | the beat; long-polls for work |
| `GET /api/installations` | session | the fleet, as JSON |
| `GET /api/installations/{id}` | session | one row, with its commands |
| `POST /api/installations/{id}/commands` | session + CSRF | queue a request for that box |
| `POST /api/installations/{id}/rotate` | session + CSRF | issue a single-use key for it |
| `DELETE /api/installations/{id}` | session + CSRF | revoke |
| `POST /api/join-keys` | session + CSRF | issue N keys with one label prefix |
| `DELETE /api/join-keys/{id}` | session + CSRF | revoke a key |
| `GET /api/events` | session | the ring |
| `GET /status` | none | uptime, for `HEALTHCHECK` |
| `GET /`, `/installations/{id}`, `/keys`, `/events` | session | the pages |
| `GET /login`, `POST /login`, `POST /logout` | none / session | the way in |

`POST /api/register` is the only route without a session and the only one that
can hold a connection open. Everything it answers is either `200` with work,
`204` with nothing, `401` for a credential it cannot place, `426` for an
`api_version` it does not speak, or `413` for a body over 1 MiB.

## The beat pipeline

1. Body limit and read. A malformed JSON body is `400` and a `beat-refused`
   event; the body is never logged.
2. Credential. Hash the Bearer value, look it up among installations; if it is
   not there, look it up among join keys that are unexpired, unrevoked and under
   their use count.
3. `api_version`. Above what the controller speaks: `426` and
   `contract-too-new`, refused rather than guessed.
4. Identity. A known credential whose `instance_id` differs from the row's is a
   conflict: refuse and mark the row.
5. Upsert. Counts, mode, scopes, inventory, interval, uptime and `reported_at`
   are replaced wholesale — a beat is a snapshot, never a patch. `last_seen` is
   set from the controller's clock.
6. Enrolment. If the credential was a join key, generate `awgn_…`, store its
   hash, bump the key's `uses`, and put the plaintext in `token`. This reply
   carries no commands: the next beat comes immediately with the new credential.
7. Results. Apply every result in the beat to its command: `acked` for a 2xx,
   `failed` for anything else, event either way. Remove it from the queue.
8. Work. Hand the waiter the oldest pending commands, up to 4, marking them
   `offered`. Hold until a result existed, work was found, the installation
   disconnects, or `min(wait_seconds, 25)` elapses.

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

`expired` is reached two ways: a sweep every interval marks commands past
`expires_at`, or the result arrives after expiry, in which case it is recorded
and ignored. A command in `offered` that is never confirmed returns to the
queue — the same `id` is offered again, and the installation answers from its
memory of that id: it runs once and re-sends the answer it gave. That memory
holds 128 ids for an hour, which is why `expires_at` is capped at 15 minutes: a
re-offer always falls inside the window, so a command cannot be run twice by
being retried late. A duplicate result for an id already `acked` is ignored
rather than applied twice. A failed command is never retried: the installation
ran it, and the failure is an answer.

## Durability

- Writes are debounced: the in-memory state is authoritative, a dirty flag is
  set on every change, and a writer goroutine flushes at most once a second with
  the same write-temp-and-rename the installation uses.
- A flush failure (read-only volume, full disk) is logged once per cause and the
  service keeps serving from memory. Refusing requests because the disk is full
  would take the fleet view down for a reason unrelated to the fleet.
- `secret.key` is generated on first start, `0600`, and signs the session
  cookie. Losing it logs operators out; losing `state.json` revokes the fleet
  (see [DESIGN.md](DESIGN.md)).

## Deployment

One container, one volume, one port. TLS is terminated by the process
(`CONTROLLER_TLS_CERT`/`KEY`) or by a reverse proxy in front of it, with
`CONTROLLER_TRUST_PROXY` set so the client address is read from the forwarded
header rather than the proxy's.

```
        operator ──► :443 Caddy/nginx ──► controller :8443 ──► volume
                                            ▲
        installations ──► https://panel.example.com/api/register ──┘
```

The proxy's read timeout must exceed 30 s (nginx: `proxy_read_timeout 75s`).
A proxy that cuts at 15 s turns every idle beat into a reconnect and is the one
deployment mistake this service cannot work around.

There is no `NET_ADMIN`, no `/dev/net/tun`, no privileged port and no host
network. The image runs as a non-root user on a static binary.

## Observability

- One startup line: version, commit, port, data directory, and the counts of
  installations and live waiters.
- `GET /status`: uptime and counts, no credentials.
- The events ring is the audit trail; the operator's page is a view of it.
- A beat that is refused logs one line and one event, throttled per source to
  one per five minutes, so a misconfigured box cannot fill a disk.

## Testing

| Layer | What it proves |
|-------|----------------|
| `internal/store` unit | debounce, atomic write, expiry, rings, join-key use counting |
| `internal/registry` unit | one waiter per installation, FIFO, the 4-command cap, release on reconnect |
| `internal/harness` | a scripted installation: enrol, receive work, report results, time out |
| cross-repo e2e | the real controller image and the real installation image, pinned by digest: enrol, run a command, revoke, and a deliberate `api_version` mismatch |

The e2e pins the installation digest in a file the workflow reads, so bumping it
is a commit that says which contract revision was verified. `latest` is never
used: the contract is a version, and a test that follows `latest` tests nothing
twice.
