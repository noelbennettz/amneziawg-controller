# AmneziaWG Controller

> This tree documents the current `main`, which `latest` and the dated image tags point to. There are no numbered releases and no per-version documentation; each image records its build commit in its labels.

[![Container image](https://img.shields.io/badge/ghcr.io-amneziawg--controller-blue?logo=github)](https://github.com/noelbennettz/amneziawg-controller/pkgs/container/amneziawg-controller)
[![Go](https://img.shields.io/badge/Go-go.mod-00ADD8?logo=go&logoColor=white)](go.mod)
[![License](https://img.shields.io/badge/license-AGPL--3.0-blue)](LICENSE)

**AmneziaWG Controller** is a self-hosted control panel for a small fleet of
[AmneziaWG Web UI](https://github.com/noelbennettz/amneziawg-ui) installations.
It shows which hosts are alive, what they hold, and lets the operator start a
server, add a client or read a client's `.conf` without opening each host's own
panel.

It is a single Go binary in an Alpine image with a volume and a port: no
`NET_ADMIN`, no `/dev/net/tun`, no `awg` and no root. It holds no tunnel keys; it
stores each installation's identity, a hash of its credential, and commands
still in flight.

**Users** creates accounts beside the first operator. An account has a role,
which is super administrator, selected functions, server administrator,
selected server configurations or view only, and can be limited to chosen
installations. The built-in operator is a super administrator. Every page and
action checks the account's permissions and installation scope. A managed
account changes its own password on **Account**. The full role table is in
[DOCS.md](DOCS.md#accounts-roles-and-installation-scope).

Installations call in. The controller never dials out, so a batch behind NAT
needs no forwarded port for it. Each installation posts its document to the
controller, enrols with a join key and keeps the request open. The reply carries
work: ordinary API requests the installation executes against itself and reports
on the next beat.

Every operation is exposed through one centralized JSON API under `/api/*` and
as MCP tools at `/mcp`, using the same operation catalogue and validation as the
HTML forms. Scripts authenticate with HTTP Basic (the account username and
password); browser clients use the session cookie plus `X-CSRF-Token`. Read
`/api/openapi.json` or connect an MCP client to `/mcp` with the same credentials.

The panel speaks six languages: English, Russian, French, Spanish, Simplified
and Traditional Chinese. The browser's `Accept-Language` header selects one;
there is no language switch.

```
 installation A ─┐
 installation B ─┼─ POST /api/register (beat, long poll) ─► controller ─► operator
 installation C ─┘        ▲                                       │
                          └───────── commands in the reply ────────┘
```

![The fleet page: four figures above one row per installation with its standing, last beat, inventory and build](docs/fleet.png)

## Requirements

- A Linux host with Docker Engine and Compose.
- One volume for `state.json`, `secret.key` and, in `acme` mode, the certificate
  cache.
- One reachable port, HTTPS: the beats carry credentials.
- No inbound reachability to the installations it manages.

## Quick start

```sh
git clone https://github.com/noelbennettz/amneziawg-controller.git
cd amneziawg-controller
docker compose up -d
docker compose logs app | grep -A8 'first start'   # the one-time setup link
```

`docker compose up -d` pulls `ghcr.io/noelbennettz/amneziawg-controller:latest`
and starts it. The first start has no operator password: it prints a one-time
link to `/setup` in the log. Until that link is used, the panel answers only
`/status` and the setup page. Open `http://127.0.0.1:8443/setup?token=…`, choose
a password of twelve characters or more and sign in. The page also asks for the
login name because this compose file sets no `CONTROLLER_USER`; set one and the
field is no longer shown. Update with
`docker compose pull && docker compose up -d`.

Every published image is signed keylessly with
[cosign](https://docs.sigstore.dev/cosign/overview/) and carries an SPDX software
bill of materials. [Verifying a published image](DOCS.md#verifying-a-published-image)
has the commands that check either, against the image digest.

Check it came up:

- `docker compose ps` shows `Up … (healthy)` within a minute.
- `docker compose logs app` prints `version … listening on :8443`.
- `curl -s http://127.0.0.1:8443/status` answers JSON without a login.
- `http://127.0.0.1:8443/` redirects to `/setup` on a first start and `/login`
  after it; signed in, the fleet page opens with four figures at zero.

> [!IMPORTANT]
> The setup link works **once** and expires after an hour. A container restart
> prints a new one; the log is the only place it appears. Only the argon2id hash
> of the chosen password is stored, in `state.json` on the volume, together with
> the login name. The password itself is never written anywhere. This first
> account is the built-in super administrator. If its password is lost, run
> `docker compose run --rm app reset-password` with the panel stopped to print a
> new one. Further accounts are created on **Users** in the panel.

### Reset or set the administrator password

```sh
docker compose stop app
docker compose run --rm app reset-password   # prints a new password, ends every session
docker compose start app
```

`CONTROLLER_PASSWORD` in the environment overrides the stored hash: it is hashed
on start, replaced when it differs, and takes precedence over the setup link. It
accepts a password or a hash, and the image produces the hash:

```sh
printf '%s' 'twelve characters or more' | docker run --rm -i \
  ghcr.io/noelbennettz/amneziawg-controller:latest hash-password
```

Write every `$` of the result as `$$`, because compose reads `$` as the start of
a variable. [The first run](DOCS.md#the-first-run-and-the-four-ways-a-password-changes)
covers the precedence between the two, what a change does to open sessions, and
why `reset-password` requires the panel stopped. These change the built-in
first administrator's password. A managed account changes its own on **Account**;
a super administrator resets it on **Users**.

### Enrol the first box

**Join keys → Issue** a key for each box. On each installation, set this panel's
registration URL and that key in its environment and restart it:

```yaml
    environment:
      WEB_UI_CONTROLLER_PUSH: "true"
      WEB_UI_CONTROLLER_URL: "https://panel.example.com/api/register"
      WEB_UI_CONTROLLER_TOKEN: "awgj_..."     # one key per box, from the table
      WEB_UI_CONTROLLER_HEARTBEAT_SECONDS: "60"
```

What you should see: the box in the fleet table within a beat, `live` in the
standing column, and `docker logs` on the installation reporting that it
enrolled and stopped sending the join key. **The URL must be this panel's
`/api/register`, spelled out in full**; the installation posts to exactly the
URL it is given.

The default compose file binds the port to loopback and terminates no TLS. Put
a reverse proxy in front of it, give the process a certificate pair
(`CONTROLLER_TLS_MODE=cert`), or let it obtain one from Let's Encrypt
(`CONTROLLER_TLS_MODE=acme` with `CONTROLLER_TLS_DOMAIN`, and the port published
as 443 because the challenge arrives there). A panel on the internet requires
one of the three; `DOCS.md` covers all three.

Removing it is `docker compose down`; `docker compose down -v` also deletes the
volume, and with it every installation row, join key and credential.
[Removal](DOCS.md#removal) lists what each command leaves behind.

## Documentation

| File | What it answers |
|------|-----------------|
| [DOCS.md](DOCS.md) | the operator handbook: every variable, every page, every procedure, removal |
| [DESIGN.md](DESIGN.md) | design rationale, scope boundaries, build order |
| [ARCHITECTURE.md](ARCHITECTURE.md) | the components, the module tree, the data model, the request pipeline, the diagrams |
| [CONTRACT.md](CONTRACT.md) | the wire protocol the installations use (`api_version` 4) |
| [SECURITY.md](SECURITY.md) | the trust model and security rules |
| [AGENTS.md](AGENTS.md) | implementation conventions and stack |

## Licence

AGPL-3.0. See [LICENSE](LICENSE) and [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
