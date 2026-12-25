# AmneziaWG Controller — operator handbook

This document describes AmneziaWG Controller **2026.12.25** and the wire it
speaks, `api_version` 4. `README.md` is the two-minute version; this is the one
to come back to.

The controller is not a VPN and holds no keys. It receives a beat from each
installation, answers with work, and shows the operator what the fleet holds.
When this document says "installation", it means an
[AmneziaWG Web UI](https://github.com/noelbennettz/amneziawg-ui) container with
`WEB_UI_CONTROLLER_PUSH` on.

## Contents

- [What the panel holds](#what-the-panel-holds)
- [How an installation enrols](#how-an-installation-enrols)
- [The pages](#the-pages)
- [Commands](#commands)
- [API and MCP](#api-and-mcp)
- [Rotation, revocation and restores](#rotation-revocation-and-restores)
- [Environment variables](#environment-variables)
- [docker compose parameters](#docker-compose-parameters)
- [Verifying a published image](#verifying-a-published-image)
- [TLS and the reverse proxy](#tls-and-the-reverse-proxy)
- [Limits](#limits)
- [Troubleshooting](#troubleshooting)
- [Removal](#removal)
- [The wire](#the-wire)

## What the panel holds

One JSON document, `/var/lib/awg-controller/state.json`, holding five things:

| Collection | What is in it |
|---|---|
| installations | one row per enrolled box: its name, its `instance_id`, a `sha256` of its credential and its first eight characters, the last beat's counts and inventory, and when that beat arrived |
| accounts | the additional panel accounts beside the built-in operator: username, argon2id hash, role, permissions, installation scope, disabled flag and session version |
| join keys | `sha256` of each key, its first eight characters, its label, its expiry and its use count |
| commands | every request queued for a box, its method/path, state and result metadata; request and result bodies are held in memory only and are **never written to `state.json`** |
| events | a ring of 5000 lines: enrolments, refusals, commands, logins, account changes, revocations |

The volume is a credential store. It holds no credential in the clear, no
config and no command body, but a copy of it is enough to impersonate this
controller to an operator, and restoring an older copy revokes every
installation enrolled since.

## How an installation enrols

1. **Join keys → Issue a batch.** One action, any number of keys. The table that
   answers is the only time the plaintext keys exist: the panel stores hashes.
   Copy it.
2. **On each installation**, four lines in its environment, then restart:

   ```yaml
   environment:
     WEB_UI_CONTROLLER_PUSH: "true"
     WEB_UI_CONTROLLER_URL: "https://panel.example.com/api/register"
     WEB_UI_CONTROLLER_TOKEN: "awgj_..."
     WEB_UI_CONTROLLER_HEARTBEAT_SECONDS: "60"
   ```

   `WEB_UI_CONTROLLER_URL` is this panel's route spelled out in full; the
   installation posts to exactly that URL. The key must be at least 32
   characters — every key this panel issues is 36 — or the installation refuses
   to start.

3. **The first beat** carries the join key. The panel answers with a credential
   (`awgn_...`), the installation stores it on its own config volume and stops
   sending the join key. The row appears in the fleet table, named after the
   key's label.

What you should see, in order: the key's use count going to 1 on the Join keys
page; the box in the fleet table within one heartbeat; `enrolled` and then
`rotated` or nothing further on the Events page; and in the installation's log,
`controller link: enrolled with https://panel/api/register`.

The join key is single use **per box**: the same box may enrol again with it — a
restored volume, a deliberate rotation — but no other box can.

## The pages

The panel is seventeen pages drawn on the server — fifteen behind the login,
plus `/login` and the first run's `/setup` — and it contains no script: every
control is a form, a link or a native element, so it works with scripting off and
there is nothing to load before the first pixel. Its shell, its components and its
colours are the ones `amneziawg-ui`'s own panel uses — the same blue A mark and
product name, a fixed sidebar carrying the fleet's counts, a top bar with the
page's name and a light/dark switch, cards, badges and one data table on a
near-black page (paper in the light scheme) — so the two panels read as one
product. The sidebar foot names the signed-in account above Sign out; the build
and contract version are shown on the fleet row, an installation's Summary and
`/status`, not repeated in the sidebar. The two things a script would normally do
are the only things this panel does differently: the theme is a cookie the switch
writes, and the phone's sidebar is a checkbox behind the hamburger.

![The sign-in page: the same shell in the dark scheme, asking for the operator name and password](docs/login.png)


**Fleet** (`/`) opens with four figures — installations and how many are live,
servers running, clients on them, join keys still usable — then the table: one row
per installation with its standing, how long ago its last beat arrived, what it
holds, its build and the address it beats from. Standing is measured from arrival:
**live** inside two of the box's own intervals, **stale** to five, **silent**
beyond.

**Installation** is five pages under `/installations/{id}`, with a row of links
between them: **Summary** (`/`), **Instance** (`/instance`, the document the last
beat carried and its servers — open one for its clients), **Activity**
(`/activity`, what was asked and what the box reported), **Diagnostics**
(`/diagnostics`, the three named readers), **Danger** (`/danger`, rotate or
revoke).

**Creating a server** is one panel whose fields are the installation's own create
payload: name, port, subnets, MTU, the endpoint clients dial, and the two choices
that decide what a client's config says about DNS and obfuscation.

- **DNS for the clients.** *The server answers it* is the default: the box becomes
  the clients' resolver, their configs carry its tunnel address, and it forwards
  their queries to the resolver the container already has. *This list* writes the
  addresses beside it into the configs instead — the list is shown only under that
  choice, and is not sent while the server answers, so the operator's list
  survives under the switch.
- **Obfuscation.** *Installation default* leaves the box's own setting in charge.
  *On* shows **Use your own obfuscation parameters**: an empty block means the box
  generates the whole set — Jc/Jmin/Jmax, four separate paddings, four headers,
  random trailers, no cookies — with a header protection key of its own. Filling
  the block means all eleven numbers are required: a half-filled one is refused
  here, before anything is queued, because the installation's answer would name a
  number nobody typed. *Off* hides the block again and the set is not sent. The key
  stays generated with the server either way. The client-side timings take a
  number or an `a-b` range and do not have to match the other end.

The obfuscation set is written into the server's config and every client's, so it
is fixed once the server exists; changing it means creating the server again. The
rest of a server's settings change in place.

![The create panel: the DNS choice with its list, and the obfuscation choice that shows the custom set](docs/new-server.png)

**Server** is five pages under `/installations/{id}/servers/{sid}`:

| Page | What is there |
|---|---|
| `/` | status, port, subnet, public address, the endpoint clients dial, how many clients — from the last beat, with start and stop |
| `/clients` | every client with its address, allowed IPs, counter, quota and expiry; **Config**, which becomes **Download** when the box answers, and the client's QR code under the answer; suspend and activate; behind *More*: the answer card for the single Config trigger, the *Both .conf files* and `vpn://` link readers, the editor with *Apply I-settings* and *Clear the I-settings* (the I1-I5 fields appear only beside Apply), the counter reset and delete |
| `/settings` | endpoint (with a *clear* switch), MTU (disabled while the last beat says the interface runs), the DNS list, a *clear the stored DNS list* switch, the DNS-via-server choice and auto-start. The DNS list is editable independently of the switch; the obfuscation set is fixed at creation and the page says so |
| `/diagnostics` | the three readers about this server: details, config and the clients as the box reports them |
| `/danger` | delete the server, behind typing its name |

One page shows one thing. A section that shares a page with four others cannot be
linked to, keeps a laptop screen showing content nobody asked for, and puts the
thing an operator wants below the thing they do not.

Under a phone the sidebar folds behind the hamburger, the section links wrap
instead of scrolling sideways, and a table drops its side columns — and the row
actions that will not fit are carried by the page they belong to, so nothing is
reachable only by dragging a table sideways.

### The panel speaks six languages

English, Russian, French, Spanish, Simplified and Traditional Chinese, chosen by
the browser's `Accept-Language` header — there is no switch, and no page carries a
script to change one. The dictionaries are embedded in the binary and keyed by the
English sentence the templates are written in, the same shape
[`amneziawg-ui`](https://github.com/noelbennettz/amneziawg-ui) uses, so a wording
change in one panel is a one-line change in the other.

A message that names a value the operator typed — a port that is not a number, a
size in the wrong unit — stays in English: the dictionary holds sentences, not
format strings.

![A server's summary: what the last beat said about it, and the two things to do about it](docs/server.png)

Its clients page is the same idea one level down — the address and the state on
the row, the rest a press away:

![The clients page: one row per client, its config and state on the row, the rest one press away](docs/clients.png)

The panel under a client carries what an operator reaches for once the address is
right — the both-configs and `vpn://` readers, the editor with its I-settings
controls, the counter reset and delete:

![A client's panel, open under its row](docs/client-more.png)

**Join keys** (`/keys`) issues batches and lists every key ever issued, with its
use count and the boxes it enrolled. A revoked key stays in the list, marked.

**Events** (`/events`) is the newest 500 lines of the audit ring.

**Users** (`/users`) is the super administrator's account table: the built-in
operator (read-only here) and every managed account, with a target panel to
create an account and one to edit every managed row except one's own. Each form
carries the username, an optional password, the role, the permission checkboxes
used by *Selected functions*, the installation checkboxes that scope the account,
and a disabled switch. Unticking every installation means all installations,
including future ones; *Selected server configurations* requires at least one.

![The Users page: the built-in operator and a managed account with one installation in scope](docs/users.png)

**Account** (`/account`) lets a managed account change its own password after
giving the current one. Every session of that account then ends and the login
page says why. The built-in operator's page explains that its password belongs to
`CONTROLLER_PASSWORD` and `reset-password` instead.

### Accounts, roles and installation scope

The built-in first operator — `CONTROLLER_USER` or the name chosen on the first
run — is always a super administrator with every permission and every
installation. `/users` adds managed accounts beside it, stored as argon2id hashes
in `state.json` (no plaintext, no separate file). Five roles cover the shapes the
panel offers:

| Role | Permissions | Default scope |
|---|---|---|
| Super administrator (`super_admin`) | everything, including `/users`, join keys and events | all installations |
| Selected functions (`feature`) | exactly the permissions ticked in the form: fleet view, installation rename/remove, server create/update/delete, client manage, read commands, key view/issue/revoke, events — never `users.manage`; `fleet.view` and the keys page are added when a function needs them | all, or the checked installations |
| Server administrator (`server_admin`) | rename/revoke installations; create, import, start, stop, edit and delete servers; manage clients and queue named reads. No join keys, events or accounts | all, or the checked installations |
| Selected server configurations (`server_config`) | edit/start/stop servers, manage clients and queue named reads — only on the selected installations. Cannot create/delete servers or installations, rotate credentials, touch join keys, events or accounts | at least one chosen installation |
| View only (`viewer`) | read the fleet, installation/server pages, configs via named reads, join keys and events; no write, no key issue/revoke, no account management | all, or the checked installations |

The rules that make the split hold:

- **Authorization is an allow list.** Every non-public route is checked before
  its handler runs, against the account's current role, permissions and
  installation scope (`internal/server/authz.go`). A refusal is `403` and never
  reaches the handler. A scoped account's fleet, `/api/installations`,
  `/api/events`, the events ring and sidebar counts only cover its
  installations; the keys page and key issue/revoke are fleet-wide and therefore
  closed to scoped accounts. A scoped *Selected functions* account that carries `keys.issue` may
  still rotate its own installations.
- **Every action is one declared operation.** `internal/server/operations.go`
  assigns every contract operation its surface (form, named read, or not
  offered with a reason), permission and API parameters. Forms, `/api/*` and
  `/mcp` all call the same request builders in `forms.go` and `queueOp`; there is
  no free-form path field or second endpoint list. A form or API call carries
  the operation's permission (`servers.delete` to delete, `servers.update` to
  edit or start, `clients.manage` for clients, `commands.read` for named reads).
  The retired `commands.run` permission is accepted in stored feature accounts
  and normalised to `commands.read`.
- **Account edits end that account's sessions.** A managed account's cookie
  carries its account id and session version; every edit, disable, delete or
  password change advances the version (a persisted monotonic counter, so a
  deleted name recreated later cannot revive an old cookie). A disable or delete
  refuses the next request immediately. `reset-password` still rotates
  `secret.key`, which ends every session, managed accounts included, and the
  built-in password or first-run rules are unchanged.

The second factor is not per account: there is no per-account TOTP secret on
this panel (the installation has the optional `WEB_UI_TOTP_SECRET`). A viewer or
custom account carrying `commands.read` can queue named reads that return server
and client configurations, including a client's `.conf`; scope it to the
installations that should be visible, or leave `commands.read` off a custom
account, when that matters.

### Reads are one beat old, and the page says so

The panel cannot call in (D1), so anything not already in the last beat's
inventory is a *read*: a named GET queued as a command, answered on the next beat,
shown on the card with its age. There are nine: traffic, system status and
diagnostics on an installation's Diagnostics page; server details, the server
config and the client list on a server's Diagnostics page; and the `.conf`, both
`.conf` files and the `vpn://` link on a client row. What the tables already show
is not a read.

The instance document is *not* one of them, because the beat is that document: the
installation page renders it from what the box last said. `GET /api/instance`
answers 403 unless the box's own pull switch is on, so asking for it would have
been a button that always fails.

While work is in flight the page reloads itself every four seconds and comes back
to the same page, so **Config** is one press: the client row returns with a
**Download** button on it. That is a `meta http-equiv=refresh` the server emits
only while a command is pending - still no script.

The set is closed. A card queues a name, the name maps to one route of the
installation's allow list, and a path outside that list is refused before it is
queued — see [CONTRACT.md](CONTRACT.md#the-allow-list-verbatim). The operation
map in `internal/server/operations.go` names which operations are forms, which
are reads, which are not offered, and each one's permission and API parameters;
a test keeps it in step with the contract's allow list and the read table.

### Feedback where the action was pressed

Every installation and server page opens with a status strip for the newest
work: the sentence, the state (`queued`, `sent`, `done`, `failed` or `expired`),
the box's error or HTTP status once answered, and the age. Pending work says it
is waiting for the box's next beat, and stays visible until it settles. A form
returns to its own page, so the strip is already there on the first paint; while
work is in flight the page reloads itself as described below. The Activity page
keeps the complete trail and the request behind each line.

### What the panel cannot do, and why

The installation's own settings, its audit log, its IP refresh and its
backup/restore are outside every scope a controller credential has, by a decision
recorded in that repository. The panel therefore does not offer them: reaching
them would mean storing each box's admin password, which is the thing the scopes
exist to prevent. Use the box's own panel for those four, and the fleet view for
everything else.

### Standing

The panel has no field for "is this box alive" — the wire does not carry one — so
it measures arrival:

| Standing | Meaning |
|---|---|
| `live` | heard from within two expected intervals |
| `stale` | up to five |
| `silent` | beyond five, or never heard from since enrolment |

The expected interval is measured from the gap between the box's own beats, and
is the number shown beside the standing. A box configured with
`WEB_UI_CONTROLLER_HEARTBEAT_SECONDS=0` still posts at its default interval, so
it appears `live`; there is no state for "registered and deliberately quiet".

## Commands

Every button queues an ordinary request against the installation's own API. The
panel checks the route against the allow list and against the scopes the box
reported before anything is queued: a route outside them is refused with the form
rather than failing a minute later.

| Where | Button | Request |
|---|---|---|
| Installation · Instance | Create a server | `POST /api/servers` |
| Installation · Instance | Import a .conf | `POST /api/servers/import` |
| Installation · Instance | Start / Stop on a server row | `POST /api/servers/{id}/start` · `/stop` |
| Server · Summary | Start / Stop | `POST /api/servers/{id}/start` · `/stop` |
| Server · Settings | Save | `PUT /api/servers/{id}` |
| Server · Danger | Delete (typed name) | `DELETE /api/servers/{id}` |
| Server · Clients | Add a client | `POST /api/servers/{id}/clients` |
| Client row | Config (or Download once answered) | `GET …/clients/{cid}/config` |
| Client row | Suspend / Activate | `POST …/clients/{cid}/suspend` · `/activate` |
| Client row · More | Save the changes (allowed IPs, quota, expiry, I-settings, counter reset) | `PUT …/clients/{cid}` |
| Client row · More | Delete | `DELETE …/clients/{cid}` |
| Any read card | Read / Read again | one `GET`, by name |
| Installation · Danger | Issue a rotation key | no command; issues a join key |

There is no free-form request form. The operation surface map declares which
allow-listed routes the panel offers as forms or named reads and which it leaves
to the installation's own panel; the client editor's single `PUT` carries the
capabilities that also exist as separate routes (`allowed-ips`, `i-settings`,
`suspend-time`, `reset-traffic`), so no second write path is rendered.

A command's states are `pending`, `offered`, `acked`, `failed` and `expired`:

- **pending** — queued, not yet handed to a beat.
- **offered** — carried by a reply. Not done: if the installation comes back
  without an answer, the same command is offered again, with the same id.
- **acked** — a 2xx came back. A `download` link appears when the reply carried a
  body, which is how a client's `.conf` leaves this panel; request and result
  bodies are served from memory and never written to the volume. Logging out
  ends every session of the signed-in account, including copied cookies.
- **failed** — a non-2xx, or an `error` in the result (an expired command, a body
  that is not base64). **A failed command is never retried**: the installation ran
  it, and the failure is an answer. Because request and result bodies are
  memory-only, a restart retires or expires a command whose body could not be
  carried instead of replaying an empty request.
- **expired** — nobody came back before its life ran out. Its life is three times
  the expected interval, between one minute and fifteen.

A command id is executed once by the installation, and the panel ignores a result
for a command it has already settled.

## API and MCP

The controller has one JSON API under `/api/*` and one MCP endpoint at `/mcp`;
the HTML pages use the same operation catalogue and request builders, so a
behaviour change applies to both or to neither. `/api/register` remains the
installation beat's own credential route and `/status` remains the public health
check.

**Authentication.** Every `/api/*` route except `GET /api/openapi.json` and the
installation beat, and `/mcp`, needs either:

- `Authorization: Basic` with an account username and password (CSRF-exempt);
  the built-in operator or any enabled managed account works, and disabling,
  deleting or changing an account's password ends its cached Basic credential;
- or a session cookie, with `X-CSRF-Token` matching the session's CSRF cookie on
  every state-changing request (POST/PUT/DELETE). Over TLS (or when
  `CONTROLLER_SECURE_COOKIE=true`) the cookie names carry the `__Host-` prefix
  (`__Host-awgc_session`, `__Host-awgc_csrf`), which makes the browser reject a
  sibling subdomain's Domain cookie of the same name; plain HTTP keeps the
  unprefixed names.

Credentials carry the account's live role, permissions and installation scope.
A token-style JSON `error` is not returned: every failure uses one shape,
`{"error":"sentence"}`, with `400` malformed body/value, `401` missing or wrong
credentials, `403` permission/scope/CSRF refusal, `404` missing object, `409`
state conflict and `503` host capability unavailable. Every response defaults
to `Cache-Control: no-store` (only the two static assets opt into caching),
covering pages, config downloads, `/api/*` and `/mcp`. Failed credentials are
budgeted per source address and account name: five wrong passwords block that
pair for fifteen minutes, and thirty wrong passwords from one address across any
accounts block that address for fifteen minutes; signing in with a different
account does not reset another account's budget. The same per-account budget
covers current-password checks on the Account page and `/api/me/password`.
Trust `X-Forwarded-For` only behind a proxy (`CONTROLLER_TRUST_PROXY=true`);
the controller takes the rightmost hop, the one the proxy appended, so a
client-supplied leftmost entry cannot spoof the source address or
`X-Forwarded-Proto`. Unknown usernames verify a standard-cost dummy hash so
login timing matches a known managed account.

| Method and route | What it does |
|---|---|
| `GET /api/openapi.json` | public OpenAPI 3.1 document |
| `GET /api/me` | the signed-in account: username, user_id, role, effective permissions, installation_ids, all_installations, builtin |
| `POST /api/me/password` | `{"current_password","new_password"}` for a managed account; all its cookies and Basic credentials end |
| `GET /api/users` | built-in operator followed by managed accounts, never password hashes |
| `POST /api/users` | create a managed account (`username`, `password`, `role`, `permissions`, `installation_ids`, `disabled`) |
| `PUT /api/users/{id}` | update supplied fields; omitted fields stay; `password` empty keeps it; built-in `primary` is read-only |
| `DELETE /api/users/{id}` | delete a managed account; its sessions and Basic credential stop at once |
| `GET /api/version` | running version, commit, build time and Go version |
| `GET /api/installations`, `GET /api/installations/{id}` | scope-filtered installations with the last beat's full inventory |
| `GET /api/events?limit=N` | scope-filtered audit ring, newest first, 1–5000 (default 100) |
| `POST /api/operations/{name}` | queue one typed contract operation; `dry_run: true` validates and previews |
| `GET /api/commands/{id}?wait=N` | command state and result; `wait` holds up to 25 s for settlement |
| `POST /mcp` | stateless MCP Streamable HTTP (JSON-RPC 2.0) |

**Operations.** All contract operations are declared in the one table
`internal/server/operations.go` (surface, reason, permission, API parameters);
`POST /api/operations/{name}` queues one and the OpenAPI document lists each
with its parameters. The request envelope is:

```json
{
  "installation_id": "row-id",
  "server_id": "s1",
  "client_id": "c1",
  "params": { "dns": ["9.9.9.9"], "dns_via_server": true },
  "dry_run": false
}
```

`server_id` is required for server/client operations and `client_id` for client
operations; both must be a single safe path segment (letters, digits, `-`, `_`,
`.`, `~`; no `/`, `?`, `#`, `%` or `..`), otherwise the request is refused with
`400` before queueing. Unknown parameters are refused; `i_settings` is a map of `i1`–`i5`.
`server.delete` requires `params.confirm` equal to the server's current name.
Writes queue an ordinary command and return `202` with `command_id`, `state`,
`expires_at` and `status_url`; a dry run returns `200` with the validated
method, path and body without queueing anything. Read operations
(`server.info`, `server.config`, `client.config`, `client.configboth`,
`client.link`, `traffic`, `system.status`, `system.diagnostics`, plus the
inventory-backed `server.list`, `clients.all`, `instance.info` and
`server.config.download`) queue the corresponding GET and return the same
command accepted shape. Results are read with `GET /api/commands/{id}` (poll or
pass `wait` up to 25 seconds).

**MCP.** `POST /mcp` is a stateless Streamable HTTP JSON-RPC 2.0 endpoint behind
the same account credentials and CSRF rule. It supports `initialize`,
`notifications/initialized`, `ping`, `tools/list`, `tools/call` and JSON-RPC
batches; `GET`/`DELETE /mcp` answer `405` with `Allow: POST`; a batch carries at most 100
calls. Protocol revisions
served are `2025-11-25`, `2025-06-18`, `2025-03-26` and `2024-11-05` (an unknown
revision gets the newest), and `initialize` carries instructions. Each tool is
derived from the same route/operation table, with `tools/list` JSON Schemas and
annotations (`readOnlyHint`, `destructiveHint`, `idempotentHint`,
`openWorldHint`). Tool names mirror the installation panel where the operation
matches: `list_servers`, `create_server`, `import_server`, `update_server`,
`delete_server`, `start_server`, `stop_server`, `get_server_config`,
`get_server`, `list_server_clients`, `add_client`, `delete_client`,
`update_client_allowed_ips`, `update_client_i_settings`, `get_client_config`,
`get_client_link`, `update_client`, `suspend_client`, `activate_client`,
`reset_client_traffic`, `set_client_suspend_time`, `list_clients`,
`get_traffic`, `get_system_status`, `get_diagnostics`, `get_me`, `list_users`,
`create_user`, `update_user`, `delete_user`, `get_version`. Arguments are
flattened (installation_id, server_id, client_id, operation parameters,
optional `dry_run`); a missing required or unexpected argument and an unknown
tool are JSON-RPC `-32602`. Every tool enforces its route's access rule before
dispatch: the operation tools use their operation permission and installation
scope, and the account tools (`list_users`, `create_user`, `update_user`,
`delete_user`) require `users.manage`, so a viewer or other non-super
administrator cannot call them through `/mcp`. A successful tool call returns
the same payload as the REST call in `structuredContent` plus JSON text
content; a REST refusal is returned as `isError: true` text with the same
`{"error":"sentence"}` body.
`server.config`, `client.config`, `instance.info` and
`server.config.download` are REST-only operations (no MCP tool).

## Rotation, revocation and restores

**Rotation** is three steps, because the panel cannot speak to an installation to
hand it a new credential:

1. Detail page → **Issue a rotation key**. A single-use key labelled with the
   box's name appears and is bound to that installation's `instance_id`; copy it.
2. Put it in that box's `WEB_UI_CONTROLLER_TOKEN` and restart the container.
3. The box notices its environment changed, sends the key, and receives a new
   credential. The old one stops working the moment the new one is used, because
   the row's hash is replaced rather than a second row added.

**Revocation** is deletion: the row is dropped, the box's next beat is refused
with `401`, and it does not fall back to its join key — that key was spent at
enrolment. The box keeps trying, at its interval, forever; the panel writes one
`beat-refused` event per source per five minutes, not one per beat.

**Restoring an older `state.json`** revokes every installation enrolled after that
copy, because their credentials' hashes are not in it. Each box then needs a fresh
join key. Restore the volume and the fleet together, or not at all.

## Environment variables

| Variable | Default | Meaning |
|---|---|---|
| `CONTROLLER_PORT` | `8443` | listen port |
| `CONTROLLER_DATA_DIR` | `/var/lib/awg-controller` | where `state.json` and `secret.key` live |
| `CONTROLLER_USER` | the name chosen on the first run, else `admin` | the built-in first super administrator's login name; set, the setup page leaves the field out. Validated like a managed username: 1–64 characters, no whitespace, colon, vertical bar or control characters. Additional accounts have their own usernames in `state.json` |
| `CONTROLLER_PASSWORD` | unset | the built-in first super administrator's password: twelve characters at least, `changeme` refused; hashed on start and replaced when it differs. A value beginning `$argon2id$` is taken as a hash (`hash-password` prints one). Unset, the first run is finished on a one-time link. See [The first run](#the-first-run-and-the-four-ways-a-password-changes) |
| `CONTROLLER_SESSION_HOURS` | `12` | how long a login lasts |
| `CONTROLLER_TLS_MODE` | `off` | `off`, `cert` or `acme`: plain HTTP behind a proxy, a PEM pair on disk, or a Let's Encrypt certificate this process obtains and renews. `CONTROLLER_TLS_CERT` and `CONTROLLER_TLS_KEY` alone still mean `cert` |
| `CONTROLLER_TLS_CERT`, `CONTROLLER_TLS_KEY` | — | the PEM pair for `cert` mode; both or neither, and the files must be readable by uid 65532 |
| `CONTROLLER_TLS_DOMAIN` | — | the name the ACME certificate is issued for; `acme` only |
| `CONTROLLER_TLS_CACHE` | `<data dir>/acme` | where an ACME deployment caches its certificate and account key; keep it on the volume |
| `CONTROLLER_TLS_MIN_VERSION` | `1.2` | `1.2` or `1.3` |
| `CONTROLLER_SECURE_COOKIE` | `false` | mark cookies `Secure` and use the `__Host-` names without owning a certificate, for a proxy that terminates TLS |
| `CONTROLLER_TRUST_PROXY` | `false` | read the client address and scheme from the rightmost `X-Forwarded-For` / `X-Forwarded-Proto` hop; only behind a proxy that appends them |
| `CONTROLLER_INSECURE_HTTP` | `false` | development only: start without TLS. Refused unless on, refused beside a TLS mode, and warns on every start |
| `CONTROLLER_ENROL_DEFAULT_USES` | `1` | default use count for a new join key |
| `CONTROLLER_ENROL_HOURS` | `24` | default join-key lifetime |

A value that changes what the service trusts is refused when it is malformed
rather than ignored: a typo in `CONTROLLER_TRUST_PROXY` would otherwise look like
a working deployment whose refusal throttle counts the proxy's address.
`CONTROLLER_PASSWORD` is refused when it is shorter than twelve characters or is
`changeme`, and it replaces the stored hash on the start that differs from it.

### The first run, and the four ways a password changes

The built-in first operator is a super administrator. Its login name is
`CONTROLLER_USER` when the environment sets one, otherwise the name chosen on the
first-run page, otherwise `admin`. Its password is stored in the volume as an
argon2id hash (19 MiB, t=2, p=1). Nothing is ever stored in the clear, and the
panel never invents a password: a credential a server generated and wrote to a log
is a credential in a log that outlives the container. Additional accounts created
on `/users` live beside it in the same document (see [Accounts, roles and
installation scope](#accounts-roles-and-installation-scope)); `CONTROLLER_USER`,
`CONTROLLER_PASSWORD` and `reset-password` manage the built-in operator only.

![The first run: the one-time link's page, with the name field a deployment that set no CONTROLLER_USER is asked for](docs/setup.png)

| State on start | What the panel does |
|---|---|
| a hash in the volume, `CONTROLLER_PASSWORD` unset | nothing: the operator signs in. A leftover first run is closed |
| `CONTROLLER_PASSWORD` set, twelve characters or more | hashes it and stores it, or replaces a hash it does not match. This is how a password is chosen *and* changed from the environment. A value that begins `$argon2id$` is stored as given, so the plaintext need not be in the file |
| no hash, `CONTROLLER_PASSWORD` unset | mints a setup token, prints `/setup?token=…` once, and answers nothing but `/status`, `/api/register` and that page until an operator chooses a password there. The token is good for an hour and every start mints a new one — the old link stops working rather than the operator being locked out |
| `reset-password` on the container | replaces the hash with a generated password, prints it once, and rotates the session key so every session ends |

`reset-password` is run with the panel stopped: a running one holds its copy of
`state.json` and would write over the result.

```sh
docker compose stop app
docker compose run --rm app reset-password
docker compose start app
```

It refuses when `CONTROLLER_PASSWORD` is set, because the next start would replace
what it wrote.

A hash made elsewhere is accepted too, which is how a compose file avoids holding
the plaintext. The hash is checked before it is trusted — the format, the argon2id
parameters (a hash asking for 4 GiB is refused rather than run on every login) and
that it is not a hash of `changeme` — and it is stored byte for byte:

```sh
printf '%s' 'twelve characters or more' | docker run --rm -i amneziawg-controller hash-password
```

Every `$` in a compose file is an interpolation, so the pasted value writes each
one as `$$`. The first-run page is the one write reachable without a session, so
a wrong token there counts against the address exactly as a wrong password does.

Two consequences an operator should know before the first start: the setup link
sits in the container log for up to an hour (only its digest is on the volume), and
a copy of the volume is a copy of the hash — a restored `state.json` restores the
password it had.

## docker compose parameters

`docker-compose.example.yml` is line-annotated. The keys:

| Key | Meaning |
|---|---|
| `image` | `ghcr.io/noelbennettz/amneziawg-controller:latest`, or a dated tag that does not move |
| `ports` | one TCP port. `127.0.0.1:8443:8443` with a proxy in front; `8443:8443` when this process terminates TLS; `443:8443` when it terminates ACME, because the challenge arrives on 443 |
| `environment.*` | the variables above; `CONTROLLER_INSECURE_HTTP: "true"` is what the default file sets for a loopback deployment |
| `volumes` | `data:/var/lib/awg-controller`. A host directory works the same way |
| `restart` | `unless-stopped`; the process drains its connections on `SIGTERM` |
| `cap_add`, `devices`, `sysctls`, `network_mode` | none of them. This service needs no capability, no tunnel device and no host network |

## Verifying a published image

Every image is signed keylessly with cosign by the workflow that built it, and an
SPDX software bill of materials rides along as an attestation. Both are bound to
the digest rather than the tag. cosign v3 is what reads them — a v2 binary reports
"no signatures found", because the bundle is a v3 OCI index:

```sh
IMG=ghcr.io/noelbennettz/amneziawg-controller:latest
ID='^https://github.com/noelbennettz/amneziawg-controller/\.github/workflows/docker\.yml@refs/heads/main$'

cosign verify "$IMG" \
  --certificate-identity-regexp "$ID" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com

cosign verify-attestation --type spdxjson "$IMG" \
  --certificate-identity-regexp "$ID" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

The first prints the claims and the digest they were made over; the second prints
the SBOM inside the attestation. A digest — from `docker buildx imagetools
inspect`, or the one a compose file pins — verifies the same way in place of the
tag.

## TLS and the reverse proxy

**Three ways to serve it.** `CONTROLLER_TLS_MODE=off` is the default: plain
HTTP, with a proxy in front of it or a firewall that keeps the port private.
`cert` serves a PEM pair from disk and re-reads it when either file's
modification time moves, so a certbot renewal takes effect on the next handshake
instead of the next restart; a half-written PEM keeps the certificate already
loaded. `acme` obtains and renews a Let's Encrypt certificate for
`CONTROLLER_TLS_DOMAIN` by itself.

**ACME needs three things.** A public name resolving to the host; the panel's
port published as **443**, because the TLS-ALPN-01 challenge arrives there
(`"443:8443/tcp"` in compose); and outbound HTTPS to Let's Encrypt. No port 80
and no proxy: the answer is given during the TLS handshake on this listener. The
certificate and the account key are cached in `<data dir>/acme` on the volume,
created `0700` at startup — a cache on the container's scratch layer would
request a new certificate on every restart, which is how a deployment reaches
Let's Encrypt's rate limits. The cache is part of the volume, so a copy of the
volume is a copy of the account key.

`CONTROLLER_TLS_MIN_VERSION` is `1.2` (default) or `1.3`. HSTS goes out on any
TLS answer, and the session cookie is marked `Secure` whenever the process
terminates TLS itself.

**The health check** is the image's own `healthcheck` subcommand, not a `wget`
line: it asks `/status` over loopback with the scheme the process serves, the
certificate unverified (the connection never leaves the container), and, under
ACME, the certificate's own name as SNI — autocert refuses a hello without one,
so a name-less check would mark every ACME container unhealthy.

**In front.** Any proxy that passes a request body and does not time out early.
The one setting that matters:

```nginx
proxy_read_timeout 75s;
```

The panel holds a beat for up to 25 seconds waiting for work, and the installation
waits 40. A proxy that cuts at 15 turns every idle beat into a reconnect: nothing
breaks, but a command then waits for the next beat. With the proxy terminating
TLS, set `CONTROLLER_SECURE_COOKIE=true`, and `CONTROLLER_TRUST_PROXY=true` if it
appends `X-Forwarded-For` and `X-Forwarded-Proto`; the controller reads the last
hop those headers carry.

## Limits

| Limit | Value | Why |
|---|---|---|
| a beat's body | 1 MiB | larger is `413` and one event |
| a held beat | 25 s | under the installation's 40 s client timeout, and above its 1 s "answered at once" floor |
| commands per reply | 4 | the installation runs them in order |
| a command's life | `3 × interval`, 60 s to 15 min | under the installation's one-hour memory of executed ids |
| result body | 256 KiB | the installation's cap; longer arrives marked truncated |
| events ring | 5000 lines | not history; if it is not enough, that is a different feature |
| command history | 24 h, 200 per installation | settled commands only; request/result bodies are memory-only |
| login failures | 5 per source+account per 15 min | another account's success does not reset it |
| managed accounts | 256 | additional accounts in `state.json`; the built-in operator is separate |
| account password | 12–4096 bytes | same floor as the built-in operator; `changeme` refused |

## Troubleshooting

**The box never appears.** Check `docker logs` on the installation: it prints the
URL it beats to on startup, and `controller link to ... failed` with the reason.
The usual causes are a URL that is not this panel's `/api/register` spelled in
full, a key that was already used by another box, and a key shorter than 32
characters (the container refuses to start and says so).

**`401` on every beat.** The box's credential is not in this panel's `state.json`:
its row was deleted, or an older `state.json` was restored. Issue a fresh key, put
it in `WEB_UI_CONTROLLER_TOKEN` and restart the box. Leaving the old key there does
nothing — it was spent at enrolment.

**`426` on every beat.** The installation speaks a newer contract than this build.
Upgrade the panel; the row is left untouched in the meantime.

**A row says `conflict`.** One credential was presented with a different
`instance_id`, which usually means a volume was copied from another box. The row is
marked and not rewritten; delete the copy, or enrol it with its own key.

**A row flaps between two addresses.** Two boxes share one credential and one
`instance_id` — a volume restored onto a second host. The panel cannot tell which
is which; it shows the last address that beat. Delete the row and re-enrol one of
them with a fresh key.

**A command sits at `pending`.** No beat is arriving: check the standing column. If
it is `live` and the command still does not leave, a proxy in front is cutting the
hold — see [TLS and the reverse proxy](#tls-and-the-reverse-proxy).

**`docker compose ps` says `unhealthy`.** The image's health check asks loopback
`/status` with the scheme the process serves. Under `acme` it also triggers the
first certificate order if none is cached, so an unhealthy container that serves
nothing is usually a name that does not resolve to the host, port 443 not
published, or no outbound HTTPS to Let's Encrypt — `docker logs app` has the ACME
error. With `cert`, check that uid 65532 can read both files.

**The start says `no TLS`.** No certificate, no ACME name and no proxy:
`CONTROLLER_TLS_MODE=acme` with `CONTROLLER_TLS_DOMAIN`, a `cert` pair, or
`CONTROLLER_INSECURE_HTTP=true` for a deployment behind a proxy that terminates
TLS. The switch is refused beside a TLS mode, because it would only suppress a
warning the deployment no longer earns.

**Locked out of the login.** The password is in the volume as a hash and cannot be
recovered. Two ways back: set `CONTROLLER_PASSWORD` in the environment and restart
(the panel replaces the stored hash on the start that differs from it), or run
`docker compose run --rm app reset-password` with the panel stopped and it prints
a new one.

## Removal

| Command | What it deletes |
|---|---|
| `docker compose stop` | the container process. The volume and `state.json` stay; every installation's credential survives, so restarting brings the fleet back as it was |
| `docker compose down` | the container. The named volume stays. `up -d` again is the same panel |
| `docker compose down -v` | the container **and the volume**: `state.json`, `secret.key`, every installation row, join key and command. Every enrolled box now beats into a `401`; re-enrol them with fresh keys. An ACME cache goes with it, so the next start requests a new certificate and counts against Let's Encrypt's rate limit |
| `docker image rm ghcr.io/noelbennettz/amneziawg-controller:latest` | the image cache only; nothing in the volume is touched |
| host firewall / reverse proxy rules | not touched. If a proxy rule forwards to this container, remove it by hand |

Removing the panel does not touch the installations: they keep beating into a
closed port, log one line per failure every five minutes, and keep serving their
own operator. Nothing on a box has to change to stop using a controller except
`WEB_UI_CONTROLLER_PUSH`, which can be set to `false`.

## The wire

`CONTRACT.md` is the copied protocol: the shape of a beat, the reply, a command
and a result, the status code for each refusal, and the limits the installation
enforces. That document is the reference for anything a page does not explain.
