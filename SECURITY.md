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
with it. Concretely, an attacker who has the operator password can:

- see every installation's servers and clients by name and address;
- start and stop servers, add and remove clients, read a client's `.conf` and
  its `vpn://` link — which is to say, hand themselves a working tunnel;
- revoke an installation, which is denial of service for its operator.

That is the same authority the installation's own panel gives, multiplied by the
number of boxes. It is the reason for the rules below, not a reason to soften
them.

What the service is **not** trusted with, by construction:

- **Tunnel keys at rest.** A `.conf` travels through a command result and is
  never written to the volume. The inventory in a beat has nowhere to put a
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
| Password guessing | argon2id at 19 MiB / t=2 / p=1, so each attempt costs the attacker time and the service memory; five failures from one address inside fifteen minutes block it, a password `reset-password` generates is 24 characters of base64url, and a setup token is 256 bits; only its digest is stored |
| Credential stuffing against the beat | uniform `401`, constant-time hash comparison, per-source throttle, one event per refusal |
| A leaked join key | single use, expires, counted per newly bound `instance_id`; a used key is worthless |
| Cross-site request forgery | double-submit cookie on every session route that changes state; the beat carries no cookie and needs none |
| Clickjacking, injected script | `X-Frame-Options: DENY`, CSP `default-src 'none'` with no script source at all and `style-src 'self'`, no `unsafe-inline` |
| Session theft | `HttpOnly`, `SameSite=Lax`, `Secure` over TLS, signed with `secret.key`, 12-hour lifetime |
| Body-flood on the beat | 1 MiB limit, `413`, one event |
| A stolen volume | hashes only, plus inventory (names and addresses, no keys) |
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
   twelve characters, or `changeme`, is refused: this one login reaches the whole
   fleet.
4. **Trust `X-Forwarded-For` only when `CONTROLLER_TRUST_PROXY=true`**, or the
   throttle becomes a way to evade itself.
5. **Hash before comparing, and compare in constant time.**
6. **Bound the parameters of an argon2id verification** read from a stored hash:
   a hash that asks for 4 GiB must be refused, not run.
7. **A failed command is not a retry.** Retrying an action that already ran is
   how a "stop" becomes a "start".
8. **`state.json` is a credential store.** Any export of it is as sensitive as
   the volume; `DOCS.md` says so where an operator backs it up.
9. **A string from the HTTP layer is copied before it is stored.** fiber and
   fasthttp hand out strings that alias the connection's buffer; a queued
   command whose path was not copied was rewritten by the next request on that
   connection, which is a bug this project shipped once and then fixed.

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
