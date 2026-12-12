# A controller for a small fleet of AmneziaWG Web UI installations. One Go
# binary, one volume, one port: it holds no tunnel keys, only the identity of
# each installation, a hash of its credential, and the commands in flight.
#
# The base images are pinned by digest as well as by tag, like the installation's
# image: a tag is a promise a registry keeps until it does not. To bump one:
#
#   docker buildx imagetools inspect golang:1.27-alpine --format '{{json .Manifest.Digest}}'
#
# and keep the tag beside the digest, because the tag is what a reader needs to
# know which release the digest belongs to.

ARG ALPINE_VERSION=3.24.4
ARG ALPINE_DIGEST=sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf
ARG GO_IMAGE=golang:1.27-alpine
ARG GO_DIGEST=sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280

# ── Build ─────────────────────────────────────────────────────────────────────
# The build runs on the build platform and cross-compiles for the target one:
# there is no cgo in this module, so nothing has to be emulated.
FROM --platform=$BUILDPLATFORM ${GO_IMAGE}@${GO_DIGEST} AS builder

ARG TARGETARCH
# VERSION, COMMIT and BUILD_TIME are the build's identity. They go into the
# binary through the linker, so /status answers with them, and onto the image as
# labels. A plain `docker build` knows neither, and says so.
ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_TIME=unknown

WORKDIR /build
COPY . .

# The dependencies are vendored, so the build needs no network and no module
# cache: the exact set of what goes into the binary is in the repository, and a
# build on a machine with a flaky registry produces the same image as one on CI.
# Bumping a dependency is `go get` + `go mod tidy` + `go mod vendor` in the same
# commit.
RUN CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build -mod=vendor -trimpath \
    -ldflags="-s -w \
      -X main.Version=$VERSION \
      -X main.Commit=$COMMIT \
      -X main.BuildTime=$BUILD_TIME" \
    -o /out/awg-controller ./cmd/awg-controller

# ── Final image ───────────────────────────────────────────────────────────────
FROM alpine:${ALPINE_VERSION}@${ALPINE_DIGEST}

ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_TIME=unknown

LABEL org.opencontainers.image.title="AmneziaWG Controller" \
      org.opencontainers.image.description="One panel for a small fleet of AmneziaWG Web UI installations: they call in, it answers with work" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${COMMIT}" \
      org.opencontainers.image.created="${BUILD_TIME}" \
      org.opencontainers.image.source="https://github.com/noelbennettz/amneziawg-controller" \
      org.opencontainers.image.licenses="AGPL-3.0-only"

# busybox comes with Alpine and nothing else is installed: this service shells
# out to nothing, and the health check is the binary's own subcommand rather
# than a wget line. No NET_ADMIN, no /dev/net/tun, no shell tools to pivot with.
RUN mkdir -p /var/lib/awg-controller /usr/share/doc/amneziawg-controller \
    && chown 65532:65532 /var/lib/awg-controller

COPY LICENSE THIRD_PARTY_NOTICES.md /usr/share/doc/amneziawg-controller/
COPY --from=builder /out/awg-controller /usr/bin/awg-controller

# A non-root user on a static binary. 65532 is the nobody nobody names.
USER 65532:65532

ENV CONTROLLER_PORT=8443 \
    CONTROLLER_DATA_DIR=/var/lib/awg-controller

VOLUME ["/var/lib/awg-controller"]
EXPOSE 8443

# /status answers without a session and names counts, never a credential. The
# check is the binary's own subcommand rather than a wget line: the scheme
# depends on whether the process terminates TLS, and busybox's wget cannot speak
# https. It asks loopback with the certificate unverified.
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
    CMD ["/usr/bin/awg-controller", "healthcheck"]

# No entrypoint script: the binary reads its environment, terminates TLS itself
# when it is given a certificate, and drains its connections on SIGTERM.
ENTRYPOINT ["/usr/bin/awg-controller"]
