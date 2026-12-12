# Third-party notices

AmneziaWG Controller is AGPL-3.0-only; see [LICENSE](LICENSE). This file records
what else is in the image and in the binary, and where its licence text lives.

The rule is the one the licence workflow enforces: every Go module is on the
allowlist in `scripts/check-licences.sh` — Apache-2.0, BSD-2-Clause,
BSD-3-Clause, ISC, MIT — and there is no exception list yet. A module that needs
an exception is a decision written down here first.

## In the binary

Every module below is vendored under `vendor/` and compiled into
`/usr/bin/awg-controller`. Each one's licence text ships inside its `vendor/`
directory, which is part of the source release.

| Module | Version | Licence | What it does here |
|---|---|---|---|
| github.com/gofiber/fiber/v3 | v3.7.0 | MIT | the HTTP server and router |
| github.com/gofiber/schema | v1.9.3 | BSD-3-Clause | request binding, pulled in by fiber |
| github.com/gofiber/utils/v2 | v2.6.4 | MIT | fiber's helpers |
| github.com/google/uuid | v1.6.0 | BSD-3-Clause | id generation for fiber |
| github.com/klauspost/compress | v1.20.3 | Apache-2.0, BSD-3-Clause, MIT | fiber's compression support |
| github.com/mattn/go-colorable | v0.1.16 | MIT | fasthttp's logging helpers |
| github.com/mattn/go-isatty | v0.0.24 | MIT | as above |
| github.com/molecule-man/go-brrr | v1.3.1 | MIT | fiber's byte-buffer pool |
| github.com/philhofer/fwd | v1.2.1 | MIT | msgp's reader |
| github.com/skip2/go-qrcode | v0.0.0-20200617195104-da1b6568686e | ISC | a client's `.conf` drawn as the QR code the panel shows and a phone scans |
| github.com/tinylib/msgp | v1.6.5 | MIT | fiber's msgpack support |
| github.com/valyala/bytebufferpool | v1.0.0 | MIT | fasthttp's buffer pool |
| github.com/valyala/fasthttp | v1.78.0 | MIT | the HTTP engine under fiber |
| golang.org/x/crypto | v0.58.0 | BSD-3-Clause | argon2id for the operator password, and ACME (autocert) for TLS |
| golang.org/x/net | v0.62.0 | BSD-3-Clause | pulled in by x/crypto and fasthttp |
| golang.org/x/sys | v0.49.0 | BSD-3-Clause | the same |
| golang.org/x/text | v0.43.0 | BSD-3-Clause | the same |

## In the image

| Component | Licence | Notes |
|---|---|---|
| Alpine Linux 3.24.4 base | MIT and others | the packages in the base image state their licence in `/lib/apk/db/installed`; this service runs the static binary directly and shells out to nothing, so busybox is present but unused |
| AmneziaWG Controller | AGPL-3.0-only | `/usr/share/doc/amneziawg-controller/LICENSE` |

The image contains no Alpine package beyond the base, because this service shells
out to nothing: no `awg`, no `iptables`, no shell scripts.

## Not in the image

`amneziawg-ui` is not linked or shipped: the two are separate containers that
speak a wire. Its licence (AGPL-3.0) is its own, and `CONTRACT.md` copies shapes
from it rather than importing the module.
