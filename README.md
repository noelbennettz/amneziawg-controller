# AmneziaWG Controller — one panel for a small fleet of AmneziaWG Web UI installations

> **Status: design only.** This repository holds the plan, not the program.
> Nothing here builds yet; the code arrives in three cuts described in
> [DESIGN.md](DESIGN.md#roadmap), the first of which is the enrolment path.
> The wire contract it implements is already live in the installations, see
> [CONTRACT.md](CONTRACT.md).

**AmneziaWG Controller** is a self-hosted control panel for a handful of
[AmneziaWG Web UI](https://github.com/noelbennettz/amneziawg-ui) installations —
the kind of fleet an operator runs for a team, not for a company. It shows which
boxes are alive, what they hold, and lets the operator start a server or add a
client without opening each box's own panel.

It is a single Go binary with a volume and a port: no Node.js, no VPN, no
`NET_ADMIN`, no `/dev/net/tun`. It holds no tunnel keys — only the identity of
each installation, a hash of its credential, and the commands still in flight.

The installations call in. The controller never dials out, which is why a batch
behind NAT needs no forwarded port for it: each installation posts its document
to the controller at the address it was started with, registers with a join key,
and then keeps the request open. The reply carries work — ordinary API calls the
installation executes against itself and reports on the next beat.

```
 installation A ─┐
 installation B ─┼─ POST /api/register (beat, long poll) ─► controller ─► operator
 installation C ─┘        ▲                                      │
                          └──────── commands for the reply ───────┘
```

## Documentation

| File | What it answers |
|------|-----------------|
| [DESIGN.md](DESIGN.md) | why the controller exists, what it deliberately does not do, and the order to build it in |
| [ARCHITECTURE.md](ARCHITECTURE.md) | the components, the module tree, the data model, the request pipeline, and the diagrams |
| [CONTRACT.md](CONTRACT.md) | the wire protocol as the installations speak it today (`api_version` 4), copied from the installation repository |
| [SECURITY.md](SECURITY.md) | what this service is trusted with, and the rules that keep that trust earned |
| [AGENTS.md](AGENTS.md) | the conventions an implementation has to follow, and the parts of the installation's stack worth carrying over |
| [PROGRESS.md](PROGRESS.md) | where the work stands today, and the exact next step |

## Requirements (when there is code)

- A Linux host with Docker Engine and Compose.
- One volume for `state.json`, the join keys and the events.
- One reachable port, HTTPS: the beats carry credentials.
- No inbound reachability to the installations it manages.

## Licence

AGPL-3.0. See [LICENSE](LICENSE).
