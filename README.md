# AmneziaWG Controller — one panel for a small fleet of AmneziaWG Web UI installations

**AmneziaWG Controller** is a self-hosted control panel for a handful of
[AmneziaWG Web UI](https://github.com/noelbennettz/amneziawg-ui) installations —
the kind of fleet an operator runs for a team, not for a company. It shows which
boxes are alive, what they hold, and lets the operator start a server, add a
client or read a client's `.conf` without opening each box's own panel.

It is a single Go binary in an Alpine image with a volume and a port: no
`NET_ADMIN`, no `/dev/net/tun`, no `awg`, no root. It holds no tunnel keys — the
identity of each installation, a hash of its credential, and the commands still
in flight.

The installations call in. The controller never dials out, which is why a batch
behind NAT needs no forwarded port for it: each installation posts its document
to the controller, enrols with a join key, and then keeps the request open. The
reply carries work — ordinary API requests the installation executes against
itself and reports on the next beat.

The panel speaks English, Russian, French, Spanish, Simplified and Traditional
Chinese. The browser's `Accept-Language` picks one; there is no switch to forget.

```
 installation A ─┐
 installation B ─┼─ POST /api/register (beat, long poll) ─► controller ─► operator
 installation C ─┘        ▲                                       │
                          └───────── commands in the reply ────────┘
```

![The fleet: four figures over one row per installation — its standing, its last beat, what it holds and its build](docs/fleet.png)

## Quick start

Set the operator's password first. The environment is the only place it is set,
and a start that sees a value the stored hash does not match replaces it — the
same line is how you change it later:

```yaml
    environment:
      CONTROLLER_PASSWORD: "twelve characters or more"
```

```sh
docker compose up -d
```

Leave the variable out and the first start generates a password and prints it
exactly once. Both paths store an argon2id hash in the volume and nothing else:

```sh
docker compose logs app | grep -A6 'generated one'
```

There is no page for it and one operator only: `CONTROLLER_USER` (default
`admin`) is the login name, and changing either variable takes a restart.

Then open <http://127.0.0.1:8443/>, sign in, and **Join keys → Issue** a key for
each box. On every installation, put the panel's registration URL and that key in
its environment and restart it:

```yaml
    environment:
      WEB_UI_CONTROLLER_PUSH: "true"
      WEB_UI_CONTROLLER_URL: "https://panel.example.com/api/register"
      WEB_UI_CONTROLLER_TOKEN: "awgj_..."     # one key per box, from the table
      WEB_UI_CONTROLLER_HEARTBEAT_SECONDS: "60"
```

What you should see: the box in the fleet table within a beat, `live` in the
standing column; `docker logs` on the installation says it enrolled and stopped
sending the join key. **The URL must be this panel's `/api/register`, spelled
out in full** — the installation posts to exactly the URL it is given.

The default compose file binds the port to loopback and terminates no TLS: put a
reverse proxy in front of it, or give the process a certificate
(`CONTROLLER_TLS_CERT`/`CONTROLLER_TLS_KEY`). Neither is optional for a panel on
the internet; `DOCS.md` has both.

## Requirements

- A Linux host with Docker Engine and Compose.
- One volume for `state.json` and `secret.key`.
- One reachable port, HTTPS: the beats carry credentials.
- No inbound reachability to the installations it manages.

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
