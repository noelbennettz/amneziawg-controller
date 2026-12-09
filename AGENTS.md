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
| Headers | CSP with a nonce, `X-Frame-Options: DENY`, `nosniff`, `no-referrer`, HSTS only over TLS |
| Audit | JSON lines per event, never a request body, never a credential |
| Version | `-X` injected `Version`, `Commit`, `BuildTime`, defaults `dev` / `unknown` |

**One deliberate divergence:** there is no script at all, and the pages are drawn
in the installation's own palette. `script-src` is `'none'`; the tabs are radios
with `:checked`, the fields float their label with `:placeholder-shown`, and a
dialog is a `<details>` element.

Colour, radius, type and the shape of the bar come from `amneziawg-ui`'s
`web-ui/internal/ui/style/style.go` and `widgets/` and are not re-derived: one
palette, dark, whatever the browser reports, with `--primary #a8c7fa` as the only
accent, four tonal steps for page/card/input/floating, the 8/16/24/28 shape
scale, the 36/24/22/20/15/13/12 type scale at regular weight, and one app bar
holding a 22-point title, a status pill and the actions at its right - sections
live in that bar as pills, not in a rail of glyphs. Two products an operator
reads side by side must not have two blues, or two navigation idioms. A value
that needs to change is changed there first, then copied here.

The password rule is not a starting point to tune later: 19 MiB / t=2 / p=1 is
what the ecosystem settled on, and a fleet panel that hashes cheaply is a fleet
panel that has been attacked.

## Module layout

```
cmd/awg-controller/     main.go (environment, TLS, startup line, shutdown)
                        config.go (the variables, the password bootstrap)
internal/contract/      the copied wire types and APIVersion
internal/store/         store.go (file, lock, debounce), model.go, installations.go
                        (the beat pipeline), join.go, queue.go, history.go,
                        fleet.go (staleness), ring.go, credentials.go
internal/registry/      one waiter per installation, long poll, queue hand-off
internal/server/        app.go (routes, middleware), beat.go, pages.go,
                        fleetpages.go, actions.go, keyactions.go, password.go,
                        session.go, views.go, viewfuncs.go
internal/server/views/  layout.html, fleet.html, detail.html, commands.html,
                        keys.html, login.html, app.css
internal/harness/       a scripted installation, for tests only
```

Dependencies point one way: `server → registry → store`, and `server → store`.
`contract` and `harness` depend on nothing above them. A package that needs to
import upwards is a package that is doing two things.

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
| `CONTROLLER_USER` | `admin` | operator login name |
| `CONTROLLER_PASSWORD` | generated | at least 12 characters, `changeme` refused; hashed on start and replaced when the environment differs. Generated on a first start with none, and printed exactly once |
| `CONTROLLER_SESSION_HOURS` | `12` | session lifetime |
| `CONTROLLER_TLS_CERT`, `CONTROLLER_TLS_KEY` | — | terminate TLS in-process |
| `CONTROLLER_TRUST_PROXY` | `false` | read the client address from `X-Forwarded-For` |
| `CONTROLLER_SECURE_COOKIE` | `false` | mark the session cookie `Secure` behind a proxy that terminates TLS |
| `CONTROLLER_INSECURE_HTTP` | `false` | development only; refuse to start without TLS or this |
| `CONTROLLER_ENROL_DEFAULT_USES` | `1` | default use count for a new join key |
| `CONTROLLER_ENROL_HOURS` | `24` | default join-key lifetime |

Two rules on these: a value that changes what the service trusts (TLS, proxy)
is refused if malformed rather than ignored, and the generated password is
printed to the log exactly once, on the start that generated it.

## CI to add with the first code

Same five workflows as the installation, same shape, so that contributing feels
the same in both repositories:

| Workflow | Runs on | Does |
|----------|---------|------|
| `dco.yml` | pull requests | every commit carries `Signed-off-by:` |
| `lint.yml` | push to `main`, PRs touching `.github/` | actionlint over the workflow files |
| `licences.yml` | push to `main`, PRs | a strict dependency-licence allowlist |
| `e2e.yml` | push to `main`, PRs | builds both images, runs the conformance suite |
| `docker.yml` | push to `main` | multi-arch image, SBOM, cosign keyless signature, `latest` plus a dated tag |

All five keep only the newest three runs of themselves (`scripts/prune-runs.sh 3`),
because a workflow that keeps every run spends the repository's Actions budget
on history.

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
| `PROGRESS.md` | where the work stands and where the next session starts |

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
