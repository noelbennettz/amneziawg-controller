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
- `amneziawg-ui` at `/home/bro/cline/repo/amneziawg-ui` is the authoritative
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
