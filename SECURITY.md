# Security policy

## Reporting a vulnerability

Open a private report with GitHub's *Report a vulnerability* button on this
repository's Security tab. That is a draft security advisory: it reaches the
maintainer, stays private until a fix is out, and gives you a place to attach a
proof of concept. If that form is not available, open an issue whose title is
exactly `Security contact request` and whose body says nothing about the
technical details.

Please do not open a public issue for anything that lets someone in without the
password, that lets one installation act on another, or that makes a credential
recoverable from the volume.

There is no response-time guarantee: this is a one-person project maintained
alongside a full-time job. The advisory is where the timetable lives.

## What this service is trusted with

The controller is the operations entry point for every installation enrolled
with it. Concretely, an attacker who has a super administrator's password (the
built-in operator or a managed account with that role) can:

- see every installation's servers and clients by name and address;
- start and stop servers, add and remove clients, read a client's `.conf` and
  its `vpn://` link — which is to say, hand themselves a working tunnel;
- revoke an installation, which is denial of service for its operator.

An account's REST and MCP requests use the same credentials as the panel
(`Authorization: Basic` for scripts, or a session cookie with `X-CSRF-Token` on
writes) and carry its live role, permissions and scope; disabling or deleting
the account, or changing its password, invalidates its sessions and cached Basic
credentials. Every `/api/*` and `/mcp` answer is `Cache-Control: no-store`.

That is the same authority the installation's own panel gives, multiplied by the
number of boxes. It is the reason for the rules below, not a reason to soften
them. A managed account with a narrower role reaches only its permissions and,
when scoped, only its installations: `users.manage` is reserved to super
administrators, join keys are fleet-wide and closed to scoped accounts, and a
`commands.read` account can queue the named reads (including client `.conf`
bodies) for its own installations, so that permission is the one to leave off a
custom account that should not see configs. Every authenticated page and download
answers `Cache-Control: no-store`; only the two static assets are cacheable.

What the service is **not** trusted with, by construction:

- **Tunnel keys at rest.** A `.conf` travels through a command request or result
  body that lives in memory only and is never written to the volume
  (`state.json` omits both bodies). The inventory in a beat has nowhere to put a
  private key or a preshared key — the types have no such field.
- **Installation credentials in the clear.** Only `sha256` and an eight-character
  prefix are stored. A stolen volume yields a list of boxes and a hash each.
- **Installation settings, audit logs, backups.** No scope reaches them, and a
  command cannot name a route outside the scopes. Restoring an installation from
  a backup through this service is not possible, by design.

## Threat model

Assumed: the controller is reachable from the internet over HTTPS, and the
attacker can guess passwords at the login form, send arbitrary headers, cookies
and bodies, make a victim's browser send cross-site requests, and read every
response they are given.

| Attack | Answer |
|--------|--------|
| Password guessing | argon2id at 19 MiB / t=2 / p=1 for the built-in operator and every managed account, so each attempt costs the attacker time and the service memory; five failures for one source-and-account pair inside fifteen minutes block further guesses for that pair (a different account signing in does not reset it), and thirty failures from one source across any accounts block that source; concurrent derivations are bounded by a four-slot semaphore so a burst cannot exhaust memory; a password `reset-password` or an operator chooses is at least twelve characters, and a setup token is 256 bits; unknown usernames verify a standard-cost dummy hash so timing matches a managed account; only digests and argon2id hashes are stored; current-password checks on `/account/password` and `/api/me/password` share the same per-account budget |
| Login or setup flooding | failed login/setup events are throttled per source and detail like beat refusals, so an unauthenticated flood cannot fill the 5000-line event ring or force an O(5000) copy per request |
| Credential stuffing against the beat | uniform `401`, constant-time hash comparison, per-source throttle, one event per refusal |
| A leaked join key | single use, expires, counted per newly bound `instance_id`; a used key is worthless |
| Cross-site request forgery | double-submit cookie on every session route that changes state; the beat carries no cookie and needs none |
| Clickjacking, injected script | `X-Frame-Options: DENY`, CSP `default-src 'none'` with no script source at all and `style-src 'self'`, no `unsafe-inline` |
| Session theft | `HttpOnly`, `SameSite=Lax`, `Secure` over TLS with `__Host-` cookie names on HTTPS, signed with `secret.key`, 12-hour lifetime; a managed cookie also carries the account id and session version, the built-in cookie carries the operator session version, so logout ends every session of that account, a changed operator password ends the operator's sessions, editing, disabling or deleting an account ends its cookies from the next request, and recreating a username cannot revive an old one |
| Body-flood on the beat | 1 MiB limit, `413`, one event |
| A stolen volume | join-key/credential hashes, account argon2id hashes, account roles/scopes and inventory (names and addresses, no tunnel keys, no command bodies) |
| A CSRF request against `/api/*` or `/mcp` | cookie-authenticated writes require the `X-CSRF-Token` echo header; Basic credentials are non-ambient and exempt, as in the installation panel; forms keep the double-submit CSRF field |
| A stolen cookie / leaked Basic credential | `HttpOnly`, `SameSite=Lax`, `__Host-` names on HTTPS, signed session cookie; session version invalidation on account edit; Basic verification is cached only briefly and the cached principal is tied to the live account/session version |
| Replaying a command | the installation runs an id once; the controller's re-offer is deliberate and harmless |
| One installation impersonating another | the credential maps to one row and one `instance_id`; a mismatch is `409`, not an update |
| Summoning an unknown box | there is nothing to summon: the controller never dials |

## Rules the implementation must keep

1. **Never log a credential.** Not the join key, not the issued token, not the
   bearer header. Prefixes in the operator's UI only.
2. **Never print an issued credential twice.** The enrolment reply is the only
   place it appears; a page reload must not be able to show it again.
3. **Refuse without TLS.** Starting with no certificate pair, no ACME name and
   no proxy requires `CONTROLLER_INSECURE_HTTP=true` and logs a warning on every
   start; the switch is refused beside a TLS mode. A password shorter than
   twelve characters, or `changeme`, is refused: the built-in account reaches
   the whole fleet, and managed accounts use the same floor.
4. **Trust `X-Forwarded-For` and `X-Forwarded-Proto` only when
   `CONTROLLER_TRUST_PROXY=true`**, and read the rightmost hop the proxy
   appended, or the throttle and Secure-cookie decision become ways for a client
   to spoof the source.
5. **Hash before comparing, and compare in constant time.**
6. **Bound the parameters of an argon2id verification** read from a stored hash:
   a hash that asks for 4 GiB must be refused, not run.
7. **A failed command is not a retry.** Retrying an action that already ran is
   how a "stop" becomes a "start".
8. **`state.json` is a credential store.** Any export of it is as sensitive as
   the volume; `DOCS.md` says so where an operator backs it up. Command request
   and result bodies (which can carry `.conf` private keys) stay in memory and
   are excluded from serialization.
9. **A string from the HTTP layer is copied before it is stored.** fiber and
   fasthttp hand out strings that alias the connection's buffer; a queued
   command whose path was not copied was rewritten by the next request on that
   connection, which is a bug this project shipped once and then fixed. Submitted
   login names and path ids written into events are copied for the same reason.
10. **Authorization is an allow list, checked before the handler.** Every
    non-public route has an entry naming its permission, and installation routes
    also check the account's scope; HEAD follows the GET rule; list, JSON, event
    and count answers are trimmed to that scope. Every queued operation comes from the one catalogue in
    `internal/server/operations.go`; forms, `/api/*` and `/mcp` share builders
    and permission checks, so a form or API call cannot bypass its operation's
    permission, and the retired `commands.run` grants nothing new. `/mcp` is a
    protocol endpoint over the same REST route handlers; every tool call checks
    the route permission and installation scope. `users.manage`
    and key management stay with super administrators; managed usernames and
    passwords follow the same validation as the built-in operator's name and
    floor.
11. **Throttle unauthenticated failure events.** Failed login and setup attempts
    share the event throttle with beat refusals, and argon2id work is bounded by
    the login budgets and a small verification semaphore, so a flood cannot bury
    the audit ring or exhaust memory.

## Deletion, revocation and backups

Deleting an installation is revocation: its credential stops being accepted on
the next beat, and the installation does not fall back to its join key (see
`DESIGN.md`, D5). Restoring an older `state.json` therefore revokes every
installation enrolled after that copy, and each one has to be re-enrolled with a
fresh join key. That is the honest consequence of storing hashes only; the
alternative — recoverable credentials — is worse in every scenario that matters.

## Supported versions

The image is published as `ghcr.io/noelbennettz/amneziawg-controller` with
`latest` and a dated tag, like the installation. Only the newest date is
supported. The commit a build came from is in the image labels and in the
startup line.
