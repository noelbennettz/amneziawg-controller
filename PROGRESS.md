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

The front end is `internal/server/views/` plus one `app.css`: dense tables, 52px
bar with underlined sections, panels instead of modals, and a layout that holds at
390px wide. Colour, radius and type are copied from `amneziawg-ui`'s
`web-ui/internal/ui/style/style.go` - one dark palette, `#a8c7fa` as the only
accent, 8/16/24/28 corners, a 36/24/22/20/15/13/12 type scale at regular weight -
so the two products look like one. No script anywhere, so the CSP is
`script-src 'none'`.

Files: the Go module under `cmd/` and `internal/`, `Dockerfile`,
`docker-compose.yml`, `docker-compose.example.yml`, `Makefile`, `scripts/`
(`e2e.sh`, `check-licences.sh`, `prune-runs.sh`), `.github/workflows/` (six),
the eight documents plus this one, `LICENSE`, `THIRD_PARTY_NOTICES.md`.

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
