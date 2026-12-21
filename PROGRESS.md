# Progress

A handover record for a fresh session: what exists here, where the next commit
starts, and what this machine does differently. It holds **this repository's
state**.

Which is why it does not restate the protocol: the installation's limits, the
routes a credential reaches and the shape of a beat live in
[CONTRACT.md](CONTRACT.md), and a second copy here would be a second thing to
update with nothing to catch it drifting.

## State

| | |
|---|---|
| Repository | `github.com/noelbennettz/amneziawg-controller`, branch `main` |
| Image | `ghcr.io/noelbennettz/amneziawg-controller`, tags `latest` and `YYYY.MM.DD` |
| Licence | AGPL-3.0 |
| Implements | `api_version` 4, copied from `noelbennettz/amneziawg-ui` at `f16f617` — see [CONTRACT.md](CONTRACT.md) |
| Verified against | the published installation image, commit `f16f617a`: enrolment, a beat, a server created from the panel and started, a client added with a quota, a read answered, its `.conf` downloaded, and revocation |
| Parity | all 30 routes of the installation's controller allow list, plus the inventory on every beat. Its own settings, audit log and backup are outside every scope by that repository's decision — see [CONTRACT.md](CONTRACT.md#the-allow-list-verbatim) |
| TLS | `CONTROLLER_TLS_MODE=off` by default; `cert` serves a PEM pair and reloads it on renewal, `acme` obtains and renews a Let's Encrypt certificate over TLS-ALPN-01, cached under the data directory |
| Dependencies | vendored in `vendor/`; the image builds offline with `-mod=vendor` |

The front end is `internal/server/views/` plus one `app.css`: `amneziawg-ui`'s own
panel — a fixed sidebar carrying the fleet's counts, a 52px top bar with the page's
name and a light/dark switch, cards, badges and one data table — copied from that
repository's `internal/panel/assets/app.css`, tokens and all, so the two products
look like one. The mechanism is not copied: every page is rendered on the server,
the theme is a cookie the switch writes and the phone's sidebar is a checkbox, so
no page carries a script and the CSP stays `default-src 'none'`.

Files: the Go module under `cmd/` and `internal/`, `Dockerfile`,
`docker-compose.yml`, `docker-compose.example.yml`, `Makefile`, `scripts/`
(`e2e.sh`, `check-licences.sh`, `prune-runs.sh`), `.github/workflows/` (six),
the eight documents plus this one, `LICENSE`, `THIRD_PARTY_NOTICES.md`.

### Tenth pass, 2026-12-12 — the six findings from the live panel

The operator ran the panel against a real installation and reported six things; all six were real.

- **The sign-in card was off-centre.** `main` carries `max-width: 1160px` and had no
  auto margins, so on a 1280-wide window the card's centre sat at 580; and the
  centring counted the strip under the 52px bar, which reads as low. `margin-inline:
  auto` plus a bottom padding equal to the bar fixed both: the browser measures a
  0/0 offset at 1280 and 0/4 at 390.
- **The DNS list is shown only beside *This list*.** A radio pair replaced the select,
  CSS `:has()` reveals the list, and the handler does not send it while the server
  answers — the installation's own panel applies the same rule, so the operator's
  list survives under the switch.
- **The custom obfuscation block is shown only under an explicit *On*.** *Installation
  default* and *Off* hide it; a leftover number beside either is dropped rather than
  refused, because the operator could not see the field.
- **A client's `.conf` is drawn as a QR code.** `github.com/skip2/go-qrcode` — the
  library the installation already uses — encodes the config into a PNG carried as a
  data URI; past the format's 2953 bytes the card says to download it instead.
- **The I1-I5 fields sit behind an *Apply I-settings* switch**, on both client forms,
  matching the installation's editor; the hidden fields are ignored unless the switch
  is ticked, and a ticked but empty set clears it.
- **Activity folds from its own header**, a `details.fold` whose summary is the card
  head.

Two more defects only the browser showed: the global `input { width: 100% }` rule's
exception named `checkbox` alone, so a radio took the whole line and squeezed its
label into four narrow ones; and the store's clock truncated to whole seconds, so two
commands created in one second had no defined "newest" — `LatestByLabel` returned
whichever the map handed over last. The clock keeps the fraction now.

Verified: `go test ./...` and `-race`, gofmt/vet/staticcheck/gofumpt, `go mod tidy -diff`
silent, the licence gate, `shellcheck`/`shfmt`, actionlint, 266 keys × six languages;
a puppeteer pass over the running container logging in, measuring the card offset and
every reveal (DNS, obfuscation, both I-settings forms), the QR image's box and the
folded Activity, with no console error, page error or 4xx; and the same container
enrolled by the real installation image, which created a server, started it, added a
client and answered a `client.config` read — the QR is that answer.
Staticcheck found one helper the new tests left behind (`normaliseAction`, unused);
`deadcode` reports only the test-only symbols it always has (the harness, `SetClock`,
`Catalog.Keys`). `DOCS.md`, `DESIGN.md` (Cut 3 loses its QR exception) and `AGENTS.md`
follow, and `docs/new-server.png` and `docs/client-more.png` are retaken at 1200×760.

Pushed as `60770c4`: Quality, Licences, End to end and the image build are green on
it. The registry was pruned to one build — nine versions left, one tagged
`2026.12.12,latest` at `sha256:9ea60ebe…`, its two platform manifests, the cosign
bundle and the attestation. `scripts/prune.sh` called a bare `cosign verify`, which
cosign v3 refuses without an identity; it now names the workflow identity and the
issuer for both the signature and the SPDX attestation, and a second `--delete` run
proves the pull, the two platforms, the signature and the attestation. The observe
pair and its volumes, network and tags were removed.



### Eleventh pass, 2026-12-12 — TLS in three modes, ACME like the installation's

A real user asked for ACME support aligned with `amneziawg-ui`. The controller
now has the installation's three modes: `CONTROLLER_TLS_MODE=off|cert|acme`,
`CONTROLLER_TLS_DOMAIN`, `CONTROLLER_TLS_CACHE` (default `<data dir>/acme`) and
`CONTROLLER_TLS_MIN_VERSION`. `CONTROLLER_TLS_CERT`/`_KEY` without a mode still
mean `cert`, so no existing deployment changes behaviour.

`acme` is `autocert` over TLS-ALPN-01 on the panel's own listener — no port 80
and no proxy — with the certificate and account key cached on the volume,
created `0700` before the listener opens. Let's Encrypt validates on 443, so an
ACME deployment publishes `443:8443`; DOCS, both compose files and AGENTS say so.
The listener is now `fiber.NetworkTCP`: fiber's `tcp4` default was failing every
IPv6 client of a name with an AAAA record. `cert` mode reloads through the
installation's loader — two stats per handshake, keep the working certificate
when a renewal is half-written.

The health check is the binary's `healthcheck` subcommand instead of a `wget`
line, which would mark every TLS container unhealthy; it asks loopback `/status`
with the scheme it serves and, under ACME, the domain as SNI. A TLS mode beside
`CONTROLLER_INSECURE_HTTP=true` is refused rather than ignored.

Verified: `go test ./...` and `-race` on `cmd`, vet, gofmt/gofumpt,
staticcheck, deadcode (only the known test-only symbols), `go mod tidy -diff`
silent, the licence gate (exit 0), actionlint, shellcheck/shfmt, and
`scripts/e2e.sh` — 66 checks grew to 74: a cert-mode container answering https
with HSTS, plaintext refused on that port, `docker exec … healthcheck` green and
the startup line naming the certificate; an ACME container printing its
TLS-ALPN-01 line with the cache directory on the volume; three configuration
refusals. **Not verified:** a real issuance against Let's Encrypt, which needs a
public name and port 443; the e2e starts the ACME container with
`--no-healthcheck` so a failed order cannot count against the rate limit.

Committed on 2026-12-12 as `f60df9c8`, with the document reconciliation as
`bc9f888a`. The pair went out in one push event, and the four workflows it
triggers are green on the head: Quality `48992969581`, Licences `48992969709`,
End to end `48992969538`, and Build and Push Docker Image `48992969567` — whose
test job repeats vet, gofmt and `go test ./...` before anything is published.

The published image is the index `sha256:66aaef99bc0c…`, tagged `2026.12.12`
and `latest`, built from `bc9f888a`. The registry was pruned from two builds
(18 versions) to one: the 9 versions left are the index, its amd64 and arm64
manifests, the cosign bundle and the attestation, all created 15:43–15:44Z.
`docker pull` reaches both platforms, cosign v3 verifies the signature and the
SPDX attestation, and a container started from the published image answers
`/status` with commit `bc9f888a`.

The pass that assumes nothing. What it found, in the order it found it:

- **Dead code.** `base64Decode` was production code whose only caller was a test:
  it lives in that test now. `.badge.violet` was a tone nothing emits - gone with
  its two custom properties. `gofumpt` reformatted six files. `deadcode` also
  reports `harness.*`, `Store.SetClock` and `Catalog.Keys`, which are test-only by
  design; that is recorded rather than "fixed".
- **Translations.** 262 keys in each of six dictionaries, and every key is
  reachable: the 37 that a literal search called unused are event kinds and
  standing words looked up by value (`{{t .Kind}}`), which is why the search had
  to be by corpus and not by call site. The only English left in the templates is
  the brand, the product word "controller" and the HTTP verbs the raw console
  prints.
- **Docs against the code.** DOCS said thirteen pages (fifteen: the ten
  installation and server pages, fleet, keys, events, `/login`, `/setup`),
  described 2026.12.09 (2026.12.10), and its Contents table omitted "The wire".
  README was restructured to the installation's shape - the current-`main` note
  and badges, Requirements before Quick start, the first run with an
  `> [!IMPORTANT]` callout, "Check it came up", `### Change it, or set your own`
  (reset-password and hash-password together, as the sibling has them),
  `### Enrol the first box`, and a removal line. README promised a "Verifying a
  published image" section that DOCS did not have; the section exists now, with
  the two cosign v3 commands, **run against the published digest before they were
  written down** (a v2 binary reports "no signatures found": the bundle is a v3
  OCI index).
- **Pictures.** All six retaken at 1200x760 from a live demo - four scripted
  installations (two live, one stale, one silent), two servers, ten clients, one
  suspended by quota - plus `docs/setup.png`, the first-run page of a container
  that has no password, embedded where DOCS explains that flow. The demo is the
  harness beaten over the wire by a throwaway `main` under `internal/harness/cmd`
  (deleted after the shots); the recipe and the standing arithmetic (five-second
  beats, live at two intervals, stale at five, silent beyond) are in AGENTS.
- **Two traps the pass itself hit.** The create panel is a `:target` panel, so a
  browser has to navigate to `#new-server`, not scroll to it; and a screenshot of
  an open client panel clipped the row under the sticky top bar until the row got
  a `scroll-margin-top` in the driver.

Verified: `go test ./...` green, `gofmt`/`vet`/`staticcheck` clean, `go mod tidy`
silent, `scripts/e2e.sh` **66 checks** against the rebuilt image, and a browser
pass over the six pages with no console error, no failed request and no page wider
than the window.

### Eighth pass, 2026-12-10 — the first run is the installation's first run

The panel used to invent a password on its first start and print it to the log.
The installation does something better and this now does the same, because the two
are read next to each other and an operator should not learn two habits.

A panel with no operator password answers nothing but `/status`, `/api/register`
and a one-time `/setup?token=…` page. The token is minted at startup, printed once,
good for an hour, replaced - never extended - by the next start, and only its
digest reaches `state.json`. The page asks for the password (twelve characters, no
`changeme`), and for the login name too when `CONTROLLER_USER` is not configured.
One deliberate difference from the installation: the enrolment route stays
reachable during the first run, because a fleet enrols before an operator has
finished the start and that route carries a credential of its own.

Changing a password now has the same doors: the environment (`CONTROLLER_PASSWORD`
is hashed on start and replaces a hash it does not match, and it beats a pending
first run), the first-run page, and `reset-password` on the container - a generated
password printed once, the session key rotated so every session ends, refused while
`CONTROLLER_PASSWORD` is set, and documented as run with the panel stopped because
a running one holds its copy of `state.json`.

Tests: `internal/server/setup_test.go` (a first start serves the setup page and
nothing else - 303 for a page, 503 for JSON, 403 for a wrong token with the
sentence about the log; the form refuses a short password, a mismatch and a missing
name; the good form stores the pair, spends the link and the login works; the setup
write is limited like the login) and `cmd/awg-controller/config_test.go` (a first
start mints a link and no password, an environment password closes a pending first
run, the floor holds, `reset-password` prints a new password and rotates the session
key). `scripts/e2e.sh` grew the same block against the real image on port 18444:
**61 checks**. A browser pass finished a real first run: `/` → the setup page, the
link without a token says where the current one is, the form stores the password
and lands on `/login`, the chosen name signs in, and the spent link no longer opens
the page.

Docs: README's quick start is now the page flow with `reset-password` beside it;
DOCS has the four ways a password changes and the states a start can be in; the
compose files, AGENTS, SECURITY and the "locked out" entry follow. The pngs are
unchanged; the setup page is the same shell, centred card.

Then the same day, the gap that question found: the installation lets a compose
file carry a hash instead of the plaintext, and this did not. `hash-password`
reads a password from stdin and prints the argon2id hash; `CONTROLLER_PASSWORD`
that begins `$argon2id$` is stored as given - checked first by `server.ValidHash`
(format, the same parameter ceilings a stored hash is held to, and not a hash of
`changeme`), because a string from a file is verified on every login. The parse
moved into `parseHash` and `VerifyPassword`, `ValidHash` and the check share it.
`scripts/e2e.sh` has the real case on port 18445 and **66 checks** now.

### Seventh pass, 2026-12-10 — six languages, the count pass, and what a search found

The panel now speaks the same six languages as `amneziawg-ui` — English, Russian,
French, Spanish, Simplified and Traditional Chinese — because a fleet panel read
next to the installation's own panel should not be the English one. The browser's
`Accept-Language` picks the language; there is no switch and no script, so the
first paint is already in it. `internal/i18n` is a catalog over six embedded
dictionaries keyed by the English sentence, with plural forms for the two counted
keys, and the templates are parsed once per language at startup because a
template's funcs are fixed when it is parsed. Three tests hold it: every language
carries every key, English is its own source, and every `{{t "…"}}` in a template
exists in the dictionary. 249 keys × 6 files; the wording the two panels share (34
keys) is copied from `amneziawg-ui`'s own translations, not retyped.

Performance, measured rather than asserted. The sidebar's figures were filled by
copying the whole fleet and every join key on **every** page, which made a keys
page cost O(fleet): at a thousand installations `Store.Counts` answers the same
figures in 64 µs and 2.7 KB against 520 µs and 462 KB for the copy it replaced. A
fleet row also stopped formatting `Scopes` and `Interval`, which only the summary
page draws. The fleet page at 1000 rows went from 9.7 MB and 114k allocations to
9.0 MB and 104k; at 100 rows it is 4.0 MB → 3.9 MB and 11.8k → 11.7k. In the
container, a fleet of 100 boxes answers the fleet page at p50 2.31 ms / p95 3.54 ms
and the keys page at p50 2.16 ms, on 28 MB of memory, from a 24.2 MB image, with
/status answered 146 ms after a cold start (argon2 hashing the password).

The benchmarks are in the repository now: `BenchmarkPages` (fleet, keys,
installation at 10/100/1000 through the router) and `BenchmarkCounts` against
`BenchmarkSnapshot`. This laptop moves 30% between identical runs, so read the
best of three.

Dead code: `Op.IsRead`, `store.IsJoinKey` and `store.ReplaceCredential` were
carried and called by nothing — the doc comment of the second promised a lookup
order the store does not use. Removed; `deadcode` now reports only test-only
symbols. The CSS and the dictionaries were cross-checked the same way: no class
the templates do not use, no key the source does not ask for.

Docs against the site: the site listed six projects and the controller was not one
of them, while the `amneziawg-ui` page described its controller mode without
naming the panel that is it. The landing page has a seventh entry pointing at this
repository with its own screenshot, and that paragraph links here. `check-links.py`
(7 pages) and `check-contrast.py` (160 pairs) pass; the sitemap is unchanged at six
URLs because no page was added.

### Sixth pass, 2026-12-10 — the operator's four findings

Four things came back from using it on a phone: the sign-in card was pinned under
the top bar, taps and swipes were unreliable, the sidebar repeated "1 of 1 live"
above every page, and the DNS switch and custom obfuscation the installation's own
form has were missing here. All four are fixed, and three of them were one-line
CSS mistakes with a real cause:

- the sign-in card is centred in the window now (`justify-content: center` on the
  signed-out main) rather than hanging 32px under the bar;
- the phone's sidebar checkbox was `position: fixed; left: -9999px`, which is the
  classic way to make a phone allow a horizontal pan and to put an invisible tap
  target a screen away from the thumb — it is clipped instead; a client's
  disclosure was sized to its words, so a tap at the end of the row hit the row
  and opened nothing — a summary is now its whole line, 40px tall on a phone; and
  with `-webkit-tap-highlight-color: transparent` there was no press feedback at
  all, so every pressable thing has an `:active` state and `touch-action:
  manipulation`;
- the live chip in the sidebar is gone. The fleet page's first figure already says
  how much of it is live, and a chip above every page said it again;
- the create panel now matches `amneziawg-ui`'s: **DNS for the clients** is an
  explicit choice between the server's own forwarder and the list beside it, and
  **Use your own obfuscation parameters** carries the eleven numbers, the two 3.x
  switches and the client-side timings. `formObfuscation` is all-or-nothing — it
  names the empty fields rather than letting the installation answer a beat later
  about a number nobody typed — and a set forces `obfuscation: true`, because the
  box drops a parameter set while obfuscation is off, silently. The set is fixed
  once the server exists, and the settings page says so.

Verified: `gofmt`, `vet`, staticcheck, `go test ./...` with `obfuscation_test.go`
(the queued body carries the DNS choice, the list, every number and both
switches; a partial set is a 400 and queues nothing; an empty block leaves the box
to generate), `scripts/e2e.sh` 50 checks against the rebuilt image, a touch pass
that drives a real thumb (a swipe scrolls 743 -> 1004, a tap at the end of a client
row opens it, a nav tap navigates, the theme tap flips the scheme, a sideways swipe
leaves `scrollX` at 0, and the sign-in card lands at the middle), and 13 pages at
1280 and 390 with nothing reported and nothing overflowing.

### Fifth pass, 2026-12-10 — the installation's own shell, and what a picture found

The brief: make the panel look like `amneziawg-ui` as it is now, and make it
simple to use. That repository replaced its canvas front end with a DOM panel on
2026-12-10, so "as it is now" means that panel's shell, tokens and components — a
fixed 232px sidebar with the counts, a 52px top bar with the page's name and a
theme switch, cards, badges, one `table.data`, and `#4f7cff` in two schemes.
`app.css` was rewritten around those values and every template rewritten to that
vocabulary.

The mechanism was not copied, because this panel has no script: the theme is a
cookie (`awgc_theme`) a POST writes and the page reads while rendering, and the
phone's sidebar is a checkbox behind the hamburger. Both are new; both cost zero
JavaScript; the CSP is still `default-src 'none'`.

Two changes are structural rather than cosmetic. **A state is coloured in Go**
(`toneOf`), so no template writes a data value into a class name — the collision
recorded in AGENTS.md cannot happen again. And the fleet page opens with four
figures, which is what makes "is anything wrong" one look instead of a table read.

Four defects came from looking at the screenshots rather than the source: a
hamburger in the desktop top bar (`.hamburger` lost to `.btn` at equal
specificity), an empty 232px drawer on the sign-in page, `:target` panels whose
heading and Cancel sat under the sticky bar (`scroll-margin-top`), and — at 390px
— an action column that fell off the right edge of every table while
`.table-wrap`'s scroll hid the fact. Row actions that cannot fit are `col-hide`d
and kept on the page that owns them; the section links wrap instead of scrolling.

Verified: `gofmt`, `vet`, staticcheck, `go test ./...` (three new tests: the
theme cookie and its return path, a foreign return refused, and every page in the
shell with no `<script>` and no permissive CSP); `scripts/e2e.sh` 50 checks
against the rebuilt image, including the switch; and a browser pass over 27
screenshots at 1280 and 390 - every page, both schemes, the phone's menu, the
`:target` panel and a client's disclosure - with console errors, failed requests,
4xx and horizontal overflow collected and none reported. The four pictures the
documents embed were retaken at 1200x760 from a live demo.

Not done: nothing is pushed. The work is committed locally and the published
image is still the previous build.

### Fourth pass, 2026-12-10 — a review of what the third one shipped

The panel was driven in a browser page by page, which found a navigation bug no
http test could see; the image, the packages and the documents were then checked
against the code.

The bug: every form posted from a section page was answered with a `303` to the
server's summary, so **Add a client** dropped the operator out of the list they
had just added to, and create, import and the raw console went to a page that did
not hold their button. A form now returns to the page that owns it, and
`TestAFormReturnsToThePageItWasOn` in `internal/server/redirects_test.go` holds
all five to it. Found by clicking, not by reading: the http tests asserted the
status and the queued path, never the `Location`.

Two smaller things the same pass found: nothing served `/favicon.ico`, so every
page load logged a 404 — there is now an icon, embedded beside the stylesheet;
and the disclosure under every client was a full-width filled strip, which read
as a section divider in a table and drowned it. It is a muted caption now and
only the opened panel gets a surface.

### Third pass, 2026-12-09

Every route a controller credential reaches has a form, one installation and one
server are five linked pages each, the look is headplane's structure in the
installation's palette, and the pages were checked in a browser rather than
imagined.
## Where the answers are

| Question | File |
|----------|------|
| What may a credential reach, and what does a beat look like? | [CONTRACT.md](CONTRACT.md) |
| What does an operator do, and what does each variable mean? | [DOCS.md](DOCS.md) |
| Why is it push-only, why hashes, why is silence measured? | [DESIGN.md](DESIGN.md), decisions D1–D10, each with its cost |
| Which packages, which tables, which routes, which pipeline? | [ARCHITECTURE.md](ARCHITECTURE.md) |
| Which stack and which conventions? | [AGENTS.md](AGENTS.md) |

The decisions are D1 (push only), D2 (hashes only), D3 (single-use join keys),
D4 (rotation is a manual three-step), D5 (deletion is revocation), D6 (the command
vocabulary is the REST API), D7 (at-least-once, deduplicated by the installation),
D8 (one waiter per installation), D9 (silence is measured, not announced), D10
(mutations travel through forms). A session does not need to relitigate any of
them; it needs to read the cost next to each one before proposing a change.

## Next session starts here

1. **The cross-repository e2e.** Pin the installation image by digest in a file
   the workflow reads, start it in push mode against the controller image, and
   drive a real command. This is the only place where the other repository's
   release can break this one, and today it is verified by hand.
2. **QR codes** on the client card, if an operator asks: the `.conf` and the
   `vpn://` link are already one read away; a QR is one dependency and one `<img>`.
3. **The events ring is not history.** Retention is an open question in
   [DESIGN.md](DESIGN.md); a real store is a different feature.

## Open questions

- Warning on importing an older `state.json`, or a "re-enrol all" helper.
- Retention for the events ring, and whether "who stopped that server last week"
  is ever a question this panel must answer.
- TOTP: not before the service faces the public internet.
- Whether a box that shares one credential and one `instance_id` with another
  (a volume restored onto a second host) can be detected at all. Today the row
  flaps between two addresses and the panel says so; it cannot tell them apart.

## Environment notes

- This machine runs **rootless Docker**. `go mod download` inside a BuildKit step
  hangs here (the Go resolver against the rootless DNS), which is why the module
  is vendored and the image builds with `-mod=vendor`. The same Dockerfile works
  on a GitHub runner either way, and the vendor directory is what makes a build
  here and a build there produce the same binary.
- `amneziawg-ui` at `/home/bro/opencode/repo/amneziawg-ui` is the authoritative
  source for the contract. If its `ControllerAPIVersion` moves past 4, re-copy
  `CONTRACT.md` and record the new commit in its header and in the table above.
- `scripts/e2e.sh` opens `127.0.0.1:18443` and removes its container and volume
  on exit, including on failure. It is the only test that needs Docker.
- **One push adds about nine package versions, not one.** Each build publishes an
  index, a manifest per platform, the SBOM attestation and cosign's bundle
  (tagged `sha256-<subject digest>`), and `latest` moves while the old ones stay.
  Pruning is **not** "delete everything older than the index": a timestamp
  cut-off deleted the platform manifests of the live index, and a set of the
  index's children deleted the manifests *inside* cosign's bundle, which is an
  index of its own. Both left `latest` answering `manifest unknown` or
  `no signatures found`. The keep set is the **transitive closure** of the index
  behind `latest` plus the bundle named after it, and anything created in the
  same minute as that build, because `cosign attest` writes one manifest that is
  not a child of the bundle:
  `gh api 'user/packages/container/amneziawg-controller/versions'` lists them,
  `curl https://ghcr.io/v2/noelbennettz/amneziawg-controller/manifests/<digest>`
  walks them. Verify afterwards with `docker pull`, `docker buildx imagetools
  inspect` (two platforms), `cosign verify` and `cosign verify-attestation`.
  cosign v3 stores bundles as OCI referrers when the registry supports them;
  GHCR answers `MANIFEST_UNKNOWN` there and takes the tag form instead.
