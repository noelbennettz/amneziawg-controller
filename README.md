# AmneziaWG Controller — one panel for a small fleet of AmneziaWG Web UI installations

> This tree documents the current `main`, which is what `latest` and the dated
> image tags point at. There are no numbered releases, so there is no per-version
> documentation; each image records the commit it was built from in its labels.

[![Container image](https://img.shields.io/badge/ghcr.io-amneziawg--controller-blue?logo=github)](https://github.com/noelbennettz/amneziawg-controller/pkgs/container/amneziawg-controller)
[![Go](https://img.shields.io/badge/Go-go.mod-00ADD8?logo=go&logoColor=white)](go.mod)
[![License](https://img.shields.io/badge/license-AGPL--3.0-blue)](LICENSE)

**AmneziaWG Controller** is a self-hosted control panel for a handful of
[AmneziaWG Web UI](https://github.com/noelbennettz/amneziawg-ui) installations —
the kind of fleet an operator runs for a team, not for a company. It shows which
boxes are alive, what they hold, and lets the operator start a server, add a
client or read a client's `.conf` without opening each box's own panel.

It is a single Go binary in an Alpine image with a volume and a port: no
`NET_ADMIN`, no `/dev/net/tun`, no `awg`, no root. It holds no tunnel keys — the
identity of each installation, a hash of its credential, and the commands still
in flight.

More people can sign in beside the first operator: **Users** creates accounts
with a role — super administrator, selected functions, server administrator,
selected server configurations, or view only — optionally limited to chosen
installations. The built-in operator is a super administrator; every page and
action checks the account's permissions and installation scope, and a managed
account changes its own password on **Account**. The full role table is in
[DOCS.md](DOCS.md#accounts-roles-and-installation-scope).

The installations call in. The controller never dials out, which is why a batch
behind NAT needs no forwarded port for it: each installation posts its document
to the controller, enrols with a join key, and then keeps the request open. The
reply carries work — ordinary API requests the installation executes against
itself and reports on the next beat.

Every operation is also exposed through one centralized JSON API under `/api/*`
and as MCP tools at `/mcp`, using the same operation catalogue and validation as
the HTML forms. Scripts authenticate with HTTP Basic (the account username and
password); browser clients use the session cookie plus `X-CSRF-Token`. Read
`/api/openapi.json` or connect an MCP client to `/mcp` with the same credentials.

The panel speaks English, Russian, French, Spanish, Simplified and Traditional
Chinese. The browser's `Accept-Language` picks one; there is no switch to forget.

```
 installation A ─┐
 installation B ─┼─ POST /api/register (beat, long poll) ─► controller ─► operator
 installation C ─┘        ▲                                       │
                          └───────── commands in the reply ────────┘
```

![The fleet: four figures over one row per installation — its standing, its last beat, what it holds and its build](docs/fleet.png)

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
and starts it. The first start has no operator password: it prints a one-time link
to `/setup` in the log, and until that link is used the panel answers nothing but
`/status` and the page. Open `http://127.0.0.1:8443/setup?token=…`, choose the
password (twelve characters or more) and sign in. The page also asks for the login
name, because this compose file sets no `CONTROLLER_USER`: set one and the field
stops appearing. Update with `docker compose pull && docker compose up -d`.

Every published image is signed keylessly with [cosign](https://docs.sigstore.dev/cosign/overview/)
and carries an SPDX software bill of materials; [Verifying a published image](DOCS.md#verifying-a-published-image)
has the commands that check either, against the image digest.

Check it came up:

- `docker compose ps` shows `Up … (healthy)` within a minute.
- `docker compose logs app` prints `version … listening on :8443`.
- `curl -s http://127.0.0.1:8443/status` answers JSON without a login.
- `http://127.0.0.1:8443/` sends you to `/setup` on a first start and `/login`
  after it; signed in, the fleet page opens with four figures at zero.

> [!IMPORTANT]
> The setup link works **once**, for an hour, and a restart of the container prints
> a new one — the log is the only place it appears. Only the argon2id hash of the
> password you choose is stored, in `state.json` on the volume, together with the
> login name; the password itself is never written anywhere. This first account is
> the built-in super administrator. Lose its password and the fix is
> `docker compose run --rm app reset-password` with the panel stopped, which prints
> a new one; further accounts are created on **Users** in the panel.

### Change it, or set your own

```sh
docker compose stop app
docker compose run --rm app reset-password   # prints a new password, ends every session
docker compose start app
```

`CONTROLLER_PASSWORD` in the environment overrides the stored hash: it is hashed on
start, replaced when it differs, and it beats the link. It takes a password or a
hash, and the image produces the hash:

```sh
printf '%s' 'twelve characters or more' | docker run --rm -i \
  ghcr.io/noelbennettz/amneziawg-controller:latest hash-password
```

Write every `$` of the result as `$$`, because compose reads `$` as the start of a
variable. [The first run](DOCS.md#the-first-run-and-the-four-ways-a-password-changes)
covers the precedence between the two, what a change does to open sessions, and why
`reset-password` wants the panel stopped. These change the built-in first
administrator's password; a managed account changes its own on **Account**, or a
super administrator resets it on **Users**.

### Enrol the first box

**Join keys → Issue** a key for each box. On every installation, put this panel's
registration URL and that key in its environment and restart it:

```yaml
    environment:
      WEB_UI_CONTROLLER_PUSH: "true"
      WEB_UI_CONTROLLER_URL: "https://panel.example.com/api/register"
      WEB_UI_CONTROLLER_TOKEN: "awgj_..."     # one key per box, from the table
      WEB_UI_CONTROLLER_HEARTBEAT_SECONDS: "60"
```

What you should see: the box in the fleet table within a beat, `live` in the
standing column; `docker logs` on the installation says it enrolled and stopped
sending the join key. **The URL must be this panel's `/api/register`, spelled out
in full** — the installation posts to exactly the URL it is given.

The default compose file binds the port to loopback and terminates no TLS: put a
reverse proxy in front of it, give the process a certificate pair
(`CONTROLLER_TLS_MODE=cert`), or let it obtain one from Let's Encrypt
(`CONTROLLER_TLS_MODE=acme` with `CONTROLLER_TLS_DOMAIN`, and the port published
as 443 because the challenge arrives there). None is optional for a panel on the
internet; `DOCS.md` has all three.

Removing it is `docker compose down`; `docker compose down -v` also deletes the
volume, and with it every installation row, join key and credential.
[Removal](DOCS.md#removal) lists what each command leaves behind.

## Documentation

| File | What it answers |
|------|-----------------|
| [DOCS.md](DOCS.md) | the operator's handbook: every variable, every page, every procedure, removal |
| [DESIGN.md](DESIGN.md) | why the controller exists, what it deliberately does not do, the order it was built in |
| [ARCHITECTURE.md](ARCHITECTURE.md) | the components, the module tree, the data model, the request pipeline, the diagrams |
| [CONTRACT.md](CONTRACT.md) | the wire protocol as the installations speak it today (`api_version` 4) |
| [SECURITY.md](SECURITY.md) | what this service is trusted with, and the rules that keep that trust earned |
| [AGENTS.md](AGENTS.md) | the conventions an implementation follows, and the stack carried over |
| [PROGRESS.md](PROGRESS.md) | where the work stands today, and the exact next step |

## Licence

AGPL-3.0. See [LICENSE](LICENSE) and [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
