# Conventions for the implementation

Nothing here is code yet: this file is what the first commit is measured
against.

## Where the project came from

The contract is the one `noelbennettz/amneziawg-ui` already speaks
(`api_version` 4, see [CONTRACT.md](CONTRACT.md)). This service is a separate
repository on purpose: it releases on its own schedule, its image is a different
size, and it has no tunnel. The two are deployed independently — the only thing
they share is the wire, and the wire is copied, not imported.

That means: **do not import anything from the installation's module.** Not
`internal/`, not `web-ui/api`. Copy the shapes into `internal/contract` with a
provenance header and keep the copy honest with the conformance e2e.

## Stack, carried over

Same choices as the installation unless a line says otherwise, because an
operator running both should not have to learn two sets of behaviours.

| Concern | Choice |
|---------|--------|
| Language | Go, the version `go.mod` names (start at 1.26, the installation's) |
| HTTP | `github.com/gofiber/fiber/v3` |
| Templates | `html/template`, embedded with `embed`, one file per page |
| Storage | one JSON file, write-temp-and-rename, debounced |
| Dependencies | vendored: `vendor/` is committed, the image builds with `-mod=vendor`, and a dependency bump is `go get` + `go mod tidy` + `go mod vendor` in one commit |
| Password | argon2id, RFC 9106's second recommended option: 19 MiB, t=2, p=1, 16-byte salt, 32-byte key |
| Password ceilings | refuse to hash or verify above 256 MiB, t=10, p=8 — a hash string can be attacker-supplied |
| Legacy hashes | `base64(sha256)` is refused, not migrated |
| Sessions | `HttpOnly`, `SameSite=Lax`, `Secure` when TLS, signed with `secret.key` |
| CSRF | double-submit cookie on every state-changing route that is not the beat |
| Languages | six: English, Russian, French, Spanish, Simplified and Traditional Chinese. Dictionaries in `internal/i18n/translation/*.json`, keyed by the English sentence; the browser's `Accept-Language` picks one and there is no switch |
| Headers | CSP `default-src 'none'` with `style-src 'self'` and no script source, `X-Frame-Options: DENY`, `nosniff`, `no-referrer`, HSTS only over TLS |
| Audit | JSON lines per event, never a request body, never a credential |
| Version | `-X` injected `Version`, `Commit`, `BuildTime`, defaults `dev` / `unknown` |

**One deliberate divergence:** there is no script at all, and the look is
`amneziawg-ui`'s own panel, not an interpretation of it:

| What | From |
|---|---|
| shell, tokens, components | `amneziawg-ui`'s `internal/panel/assets/app.css`: a fixed 232px sidebar, a 52px top bar, cards with a head and a body, one `table.data`, badges, 30/26px buttons, `#4f7cff` as the only accent, near-black in the dark theme and paper in the light one |
| the two schemes | the same file's `:root` and `[data-theme="light"]` blocks, copied value for value |
| brand mark | `amneziawg-ui`'s blue A (`#4f7cff` → `#7c5cff` rounded square, white A), not AW; the signed-in sidebar shows the mark and `AmneziaWG` with no subtitle and its foot carries only the account and Sign out (no build or contract line) |

The two panels are read side by side, so a colour or a component is changed in the
installation first and copied here second. What is *not* copied is the mechanism:
that panel is drawn by JavaScript modules, and this one is server-rendered. The
gap is closed without a script:

- **the theme** is a cookie (`awgc_theme`) written by a POST from the switch in
  the top bar, read while the page is rendered. The first paint is already the
  right scheme, there is no flash to hide, and `[data-theme]` on `<html>` is the
  only state the stylesheet needs.
- **the phone's sidebar** is a checkbox before `.shell` and a `<label>` in the top
  bar; `:checked ~ .shell .sidebar` slides the panel in and `:checked ~ .shell
  .nav-scrim` dims the page behind it. A `<label>` behind the nav closes it, so the
  only way to open a menu is the hamburger and the only way to leave it is a link
  or the scrim.
- **the CSP stays `script-src`-free** (`default-src 'none'`), and
  `TestEveryPageIsDrawnInTheShellAndWithoutAScript` fails if a `<script>` ever
  appears in a template.

The rules that keep it from turning back into a pile:

- depth is a border and one tonal step, never a shadow except over a floating
  layer
- hierarchy is size and weight; nothing is coloured that is not a state
- **a state is coloured in Go, not in the template.** `toneOf` maps a state word
  to `ok`/`warn`/`bad`/`accent`/`neutral`; a template writes `class="badge
  {{.Tone}}"` and never `class="badge {{.Kind}}"`. A class is global, and the day
  an event kind shares a name with a page class the browser says nothing and the
  page is wrong.
- a page describes itself in one line and explains itself in a `<details>`
- an object is five pages (summary, instance/clients, activity/settings,
  diagnostics, danger), each a route, never one long scroll and never tabs
- a form that opens in place is a `:target` panel, a page with work in flight
  reloads with a `meta refresh` that returns to the page it was on, and a field is
  a native control; `.target-panel` carries a `scroll-margin-top` so the sticky
  bar does not eat its heading

**Looking at the UI.** Never judge it from the HTML. This machine has Chrome
(`/usr/bin/google-chrome`) and node (`tools/node/bin`); `puppeteer-core` drives it
against the running container, logs in, and saves screenshots that are then read
as images. `docs/*.png` come from a live demo, not from an empty panel: issue four
join keys through the panel with the labels you want, then beat scripted documents
at `/api/register` with a throwaway `main` under `internal/harness/cmd/` (it is the
only importer of the internal harness), spacing the beats five seconds apart so
the row's observed interval is five, and let the boxes you want stale or silent go
quiet — `live` is two intervals, `stale` five, `silent` beyond. Delete the throwaway
after the pictures; the recipe is here because it took three attempts to line the
states up. Things that only a screenshot shows:

- the CSP is `style-src 'self'`, so a `style=` attribute in a template is **dead
  code** - the browser drops it silently. Styling lives in `app.css`, spacing
  included (`mt-2`, `mb-3`, `form-grid three`).
- "a section that renders" and "a section that reads" are different results; the
  first has been true of pages that were unusable.
- a class name is global. `.login` was the sign-in card's, and an event kind is
  also called `login`: every event row inherited the card's margins and grew by
  160px. Measure rows with `getBoundingClientRect` when a table looks wrong, and
  keep page-level class names away from data values.
- a layout rule can lose to a later one at equal specificity: `.hamburger {
  display: none }` came before `.btn { display: inline-flex }`, so a hamburger sat
  in the desktop top bar. Name the element the rule is about (`.btn.hamburger`).
- the top bar carries a form (the theme switch) on **every** page, so a
  `page.click('button[type="submit"]')` presses it and not the form under the
  cursor: address a form by its action. It cost two sessions, once on the login
  page and once on the first-run page.
- a `:target` panel scrolled into view lands under the sticky bar unless it
  carries a `scroll-margin-top`; the panel's own heading and Cancel disappear.
- at 390px a table's action column is the first thing to fall off the right edge,
  and `.table-wrap`'s horizontal scroll hides that it did. Actions that cannot fit
  are marked `col-hide` and kept on the page that owns them.
- a **disclosure's target is its line, not its words**: a `<summary>` sized to its
  text is a label a thumb cannot press, and the row around it looks broken.
  `details > summary` is full width, and the phone's rules lift it to 40px anyway.
- a control parked off-screen (`position: fixed; left: -9999px`) is what lets a
  phone pan the page sideways; hide it with the clipped recipe instead.
- `-webkit-tap-highlight-color: transparent` removes the only feedback a touch
  gets; every pressable thing has an `:active` state and
  `touch-action: manipulation`.
- `Input.synthesizeScrollGesture` does nothing in this Chrome (headless 2026);
  a scroll is proven by a real thumb — `Input.dispatchTouchEvent` with a
  touchStart, ten touchMoves and a touchEnd.
- a **full-page** screenshot resolves `position: sticky` at the scroll offset, so
  the top bar appears in the middle of a picture of a scrolled page. That is the
  capture, not the layout: take a viewport shot when the picture is the point.
- the panel has no script, so a control that only applies under one choice is
  shown by CSS `:has()` (`form:has(input[name="dns_via_server"][value="false"]:checked)
  .dns-list`) and **hidden** otherwise. A hidden input is still submitted: the
  handler gates on the switch and drops the field, or a value the operator could
  not see ends up in the request.
- the global `input, select, textarea { width: 100% }` reaches every input. The
  exception named only `checkbox`, so a radio took the whole line and squeezed
  its own label into four narrow ones; every non-text input belongs there, and so
  does the phone's `min-height` rule.

**Performance.** A page is rendered per request, so its cost is the store read
plus the template. Two rules keep the first part small:

- a page that does not draw the table must not copy it: `Store.Counts` answers the
  sidebar's figures in one locked pass, and copying the fleet for them made a keys
  page O(fleet). At a thousand installations the difference was 64 µs and 2.7 KB
  against 520 µs and 462 KB.
- a projection fills only what its page shows. `Scopes` and `Interval` belong to
  the installation summary, so `rowOf` leaves them to the page that draws them
  instead of formatting them for every row of the fleet table.

The measurements live with the code: `go test ./internal/server -bench
BenchmarkPages` renders the fleet, keys, installation and busiest server-clients
pages through the router at 10, 100 and 1000 installations, and `go test
./internal/store -bench 'Counts|Snapshot'` is the count pass against the copy it
replaced. A page reads command labels once (`LatestCommandsByLabel`) and builds
read cards only on the sections that draw them. Measure on an idle machine, or
read the best of three: this laptop moves 30% between runs.


The password rule is not a starting point to tune later: 19 MiB / t=2 / p=1 is
what the ecosystem settled on, and a fleet panel that hashes cheaply is a fleet
panel that has been attacked.

## Module layout

```
cmd/awg-controller/     main.go (startup line, graceful shutdown, the commands)
                        config.go (the variables, the password bootstrap)
                        tls.go, certloader.go (the three TLS modes, reload)
                        healthcheck.go (the image's own /status check)
internal/contract/      the copied wire types and APIVersion
internal/accounts/      roles, permissions, principal, account validation (no I/O)
internal/store/         store.go (file, lock, debounce), model.go, installations.go
                        (the beat pipeline), join.go, queue.go, history.go,
                        fleet.go (staleness), ring.go, credentials.go,
                        accounts.go (managed accounts, session versions, events)
internal/registry/      one waiter per installation, long poll, queue hand-off
internal/server/        app.go (routes, middleware), authz.go (page/form route allow list,
                        scope, template flags), operations.go (the one catalogue:
                        surface, reason, permission and API parameters per contract
                        op), api_routes.go (the one /api/* route table + MCP tools),
                        api_auth.go (Basic/session+CSRF auth, API route access),
                        api_openapi.go, api_rest.go (/api/* handlers + shared
                        invocation), api_accounts.go (/api/me, /api/users helpers),
                        api_mcp.go (/mcp), queueops.go (queueOp), actions.go,
                        users.go (/users, /account, login check), beat.go, pages.go,
                        fleetpages.go, forms.go (shared request builders),
                        serveractions.go, clientactions.go, readviews.go,
                        activity.go, installationpages.go, refresh.go,
                        keyactions.go, password.go, session.go, views.go,
                        viewfuncs.go, eventviews.go
internal/server/views/  layout.html, fleet.html, installation.html, server.html,
                        activity.html, readcard.html, work.html, keys.html,
                        events.html, users.html, account.html, login.html,
                        setup.html, app.css
internal/harness/       a scripted installation, for tests only
```

Dependencies point one way: `server → registry`, `server → store`,
`server → accounts`, `store → accounts`, and `registry` imports no server code.
`contract`, `accounts` and `harness` depend on nothing above them. A package
that needs to import upwards is a package that is doing two things.

## Accounts and permissions

The built-in first operator (`state.Operator`, `CONTROLLER_USER` /
`CONTROLLER_PASSWORD` / `reset-password`) is always a super administrator.
Additional accounts live in `state.json` (`accounts`, `account_generation`,
schema 2) and are created/edited/deleted on `/users` or `/api/users` by
`users.manage`; each managed account can change its own password on `/account`
or `/api/me/password`.

- Roles and permission ids live in `internal/accounts`: `super_admin`, `feature`,
  `server_admin`, `server_config`, `viewer`; `users.manage` is never grantable to
  `feature`, and `fleet.view` plus the keys page are added as prerequisites.
  Installation scope is a list of row ids; empty means every installation,
  `server_config` requires at least one.
- Every non-public request passes `Server.authorize` before its handler. The
  table in `internal/server/authz.go` is an allow list of method, path pattern,
  permission, scoped flag and fleet-wide flag; `TestEveryProtectedRouteHasAnAccessRule`
  fails when a route is added without an entry. Scope is enforced for
  `/installations/:id/...` and resolved for `/commands/:id/body`; fleet, API,
  events and sidebar counts are filtered in their handlers.
- One operation catalogue (`internal/server/operations.go`) declares every
  `contract.Op`: surface, reason, permission and API parameters. `api_routes.go`
  is the single `/api/*` route table: it registers each route, carries its
  access rule and optional MCP tool, and is used by authorization and
  `tools/list`. `queueOp` refuses anything outside the catalogue, and
  `surfaces_test.go` keeps it in step with `contract.Ops` and `readViews`.
  HTML forms, `/api/*` and `/mcp` all use the shared builders in `forms.go`.
  The retired `commands.run` permission is accepted from stored feature
  accounts and normalised to `commands.read`; it is not in the catalogue or
  role presets.
- `/api/*` (except public `/api/openapi.json` and the beat `/api/register`) and
  `/mcp` authenticate with `Authorization: Basic` (CSRF-exempt, verified with a
  short credential cache keyed by hash and tied to the live account/session
  version) or the session cookie, with `X-CSRF-Token` matching the CSRF cookie
  on cookie writes. Errors are `{"error":"sentence"}` with 400/401/403/404/409/
  503 semantics. Every response defaults to `Cache-Control: no-store`; only the
  two static assets opt into caching. `/api/users` and `/api/me/password` share
  their helpers with the MCP user tools, and every MCP tool enforces its route's
  access rule (including `users.manage` for account tools) before dispatch;
  batches are capped at 100 calls.
  `/mcp` is stateless JSON-RPC 2.0: `initialize` (known protocol
  versions 2025-11-25/2025-06-18/2025-03-26/2024-11-05), `ping`, `tools/list`
  (31 tools with JSON Schemas and readOnly/destructive annotations),
  `tools/call` (flattened args; unknown/missing/unexpected -> -32602; REST refusal
  -> isError true text), batches accepted and GET/DELETE answer 405.
- Operation server/client ids must be a single safe path segment (`validPathID`):
  slashes, query/fragment characters, percent escapes and `..` are refused before
  queueing. Rotation keys are bound to their installation's `instance_id`, so a
  scoped `keys.issue` account rotating its own box cannot mint a fleet-wide
  join key, and a rotation response lists no other key for a scoped account.
- Session cookies: built-in `v3|base64url(user)|expiry|version`; managed
  `v2|base64url(user)|expiry|version|id`; names are `__Host-awgc_session` and
  `__Host-awgc_csrf` when secure (TLS or `CONTROLLER_SECURE_COOKIE`), legacy
  names on plain HTTP. Trusted-proxy headers use their rightmost hop. Logout advances the account's session
  version and ends every session of that account; any store `UpdateAccount`
  deletes/edits/password-change bumps the persisted
  `account_generation`/`session_version`, so old cookies fail on the next
  request; a changed operator password also bumps the operator session version;
  `reset-password` rotating `secret.key` ends every session. Usernames forbid
  whitespace, colon, `|` and control characters, for the built-in operator too.
- Authorization follows GET for HEAD; login failures are also capped by a
  per-source aggregate budget (30 per 15 min) and argon2id verification runs
  through a four-slot semaphore.
- Command request and result bodies are memory-only (`json:"-"`), never written
  to `state.json`; opening an older document schedules one rewrite that drops
  any legacy body fields. A restart expires a pending/offered command whose body
  was memory-only rather than replaying it empty, and marks a result whose body
  was dropped as needing a fresh read.
- Templates receive only flags (`scopeFlags`, `fillPermissionFlags`), never a
  role check; a control the middleware would refuse is not rendered.

## Writing rules

- One responsibility per package, one subject per file where a package has
  several (`store/join.go`, `store/commands.go`).
- Comments explain *why*, and are expected on anything a reader would question:
  the wait cap, the debounce, the reason `401` is uniform, the reason a failed
  command is not retried.
- Errors map to status codes in one place, not at each call site.
- No credential, no session value, no `.conf` body in a log line, in an event or
  in an error string.
- Times are epoch seconds in the JSON and formatted for humans only in templates.
- A test that needs the outside world is a test that needs a fake: `harness` is
  the only way a test talks to an installation.

## Configuration to implement

| Variable | Default | Meaning |
|----------|---------|---------|
| `CONTROLLER_PORT` | `8443` | listen port |
| `CONTROLLER_DATA_DIR` | `/var/lib/awg-controller` | `state.json`, `secret.key` |
| `CONTROLLER_USER` | chosen on the first run, else `admin` | the built-in first super administrator's login name; set, the setup page leaves the field out; validated 1–64 chars with no whitespace, colon, `|` or control chars. Managed accounts have their own usernames in `state.json` |
| `CONTROLLER_PASSWORD` | unset | the built-in first super administrator's password: at least 12 characters, `changeme` refused; hashed on start and replaced when the environment differs. A value beginning `$argon2id$` is a hash (`hash-password` prints one) and is stored as given, after `ValidHash` checks the format and the parameter ceilings and refuses a hash of `changeme`. Never generated: a first start with no password prints a one-time `/setup?token=` link instead, and the panel serves only `/status`, `/api/register` and that page until one is chosen |
| `CONTROLLER_SESSION_HOURS` | `12` | session lifetime |
| `CONTROLLER_TLS_MODE` | `off` | `off`, `cert` or `acme`. The pair alone still means `cert` |
| `CONTROLLER_TLS_CERT`, `CONTROLLER_TLS_KEY` | — | the PEM pair for `cert` mode; both or neither |
| `CONTROLLER_TLS_DOMAIN` | — | the name the ACME certificate is issued for; `acme` only |
| `CONTROLLER_TLS_CACHE` | `<data dir>/acme` | the ACME certificate and account key, created `0700` at startup |
| `CONTROLLER_TLS_MIN_VERSION` | `1.2` | `1.2` or `1.3` |
| `CONTROLLER_TRUST_PROXY` | `false` | read the client address from `X-Forwarded-For` |
| `CONTROLLER_SECURE_COOKIE` | `false` | mark the session cookie `Secure` behind a proxy that terminates TLS |
| `CONTROLLER_INSECURE_HTTP` | `false` | development only; refuse to start without TLS or this, and refuse this beside a TLS mode |
| `CONTROLLER_ENROL_DEFAULT_USES` | `1` | default use count for a new join key |
| `CONTROLLER_ENROL_HOURS` | `24` | default join-key lifetime |

Two rules on these: a value that changes what the service trusts (TLS, proxy)
is refused if malformed rather than ignored, and no credential is ever invented
and written to a log - the first run prints a link, and `reset-password` prints
a password once, on the machine that asked for it.

## Serving TLS

The three modes are the installation's (`WEB_UI_TLS_MODE` there,
`CONTROLLER_TLS_MODE` here), and `cmd/awg-controller/tls.go` is where they turn
into a `fiber.ListenConfig`. Four things are load-bearing:

- **ACME is TLS-ALPN-01 through `autocert`**, not HTTP-01: no port 80, and the
  cache is `autocert.DirCache` under the data directory because a cache on the
  scratch layer re-issues on every restart. Let's Encrypt validates on **443**,
  so the deployment publishes `443:8443`; the domain is checked against
  `autocert.HostWhitelist`, never a wildcard.
- **cert mode reloads through `certLoader`**, which stats both files per
  handshake and keeps the certificate in hand when a renewal is half-written. A
  failed reload must not take a working panel down.
- **the listener is `fiber.NetworkTCP`** (dual-stack). Fiber's `tcp4` default
  silently fails every IPv6 client of a name with an AAAA record.
- **the health check is the binary's `healthcheck` subcommand**, because a
  `wget http://…` marks every TLS container unhealthy. It asks loopback with the
  certificate unverified, and under ACME it sends the domain as SNI: autocert
  answers nothing for an empty server name.

A TLS mode beside `CONTROLLER_INSECURE_HTTP=true` is refused rather than
ignored: the switch would only suppress a warning the deployment no longer
earns.

## CI to add with the first code

Six workflows, the installation's five plus one for the code itself, so that
contributing feels the same in both repositories:

| Workflow | Runs on | Does |
|----------|---------|------|
| `dco.yml` | pull requests | every commit carries `Signed-off-by:` |
| `lint.yml` | push to `main`, PRs touching `.github/` | actionlint over the workflow files |
| `licences.yml` | push to `main`, PRs | a strict dependency-licence allowlist |
| `quality.yml` | push to `main`, PRs | `gofmt`, `vet`, staticcheck, `go test -race`, shellcheck and shfmt |
| `e2e.yml` | push to `main`, PRs | builds both images, runs the conformance suite |
| `docker.yml` | push to `main` | multi-arch image, SBOM, cosign keyless signature, `latest` plus a dated tag |

All six keep only the newest three runs of themselves (`scripts/prune-runs.sh 3`),
because a workflow that keeps every run spends the repository's Actions budget
on history.

`quality.yml` exists apart from `e2e.yml` because nearly everything that breaks
here breaks on a laptop: an unused import, a template that reads a field a
handler stopped setting, a script whose quoting only shellcheck notices. A
failure there reads "fix the code" and takes 90 seconds; the same mistake found
by the conformance run reads "fix the container" and takes five minutes.

The licence workflow needs the allowlist script from the first dependency that
is not the standard library, not later.

## Repository settings

- **Public**, so that an operator can read the protocol before running the
  image, and so that the e2e's pinned digests are checkable.
- Default branch `main`, no `develop`.
- Tag pattern `YYYY.MM.DD` for images, matching the installation; the contract
  version lives in `internal/contract`, not in the tag.
- Dependabot for the Go module and the Actions pins.
- Secret scanning and push protection on: the one thing this repository must
  never carry is a real credential.

## Documentation map

| File | Owner of |
|------|----------|
| `README.md` | what the service is, how to run it |
| `DESIGN.md` | why it exists, what it refuses to do, the order of work |
| `ARCHITECTURE.md` | components, data model, pipeline, deployment |
| `CONTRACT.md` | the copied wire protocol and the conformance list |
| `SECURITY.md` | the trust model and the rules that keep it |
| `AGENTS.md` | this file: stack, layout, conventions, CI |

The installation's `DOCS.md` stays authoritative for the protocol itself. When
the two disagree, the installation is right and this repository is behind.

## Definition of done for a release

- `go build ./...`, `go vet ./...`, `go test ./...` clean, `gofmt -l cmd internal`
  empty.
- `scripts/e2e.sh` passes against the built image: enrolment, every refusal in
  `CONTRACT.md`, a command reaching a held beat, its result settling it, and
  revocation.
- The suite covers the negative table from
  [CONTRACT.md](CONTRACT.md#answers-the-controller-must-produce), including the
  `api_version` mismatch and the row it must leave untouched.
- `internal/harness` enrols, receives work and reports it, all in process.
- `scripts/check-licences.sh` passes: no dependency outside the allowlist, and no
  exception list unless one is written down with its reason.
- docs updated in the same commit as the behaviour: this repository's rule is that
  a behaviour change without its documentation is an unfinished change.
