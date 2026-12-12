# syntax=docker/dockerfile:1
#
# LightStar runs as a libvirt *client*: the daemon calls the virsh CLI, so the
# image needs the client tools but never links against libvirt itself.
#
FROM golang:1.26.12-bookworm AS build

WORKDIR /src
ENV CGO_ENABLED=0
ENV GOFLAGS=-mod=vendor

# Copy the vendor tree on its own so source edits do not refetch it.
COPY go.mod go.sum VERSION ./
COPY vendor ./vendor
COPY cmd ./cmd
COPY pkg ./pkg
COPY dist/script ./dist/script

# Version, build date and commit are baked in here, not passed by compose or
# make: the VERSION file is authoritative, and an explicit --build-arg wins.
ARG VERSION=""
ARG COMMIT=""
ARG DATE=""
RUN set -eu; \
    version="${VERSION:-$(cat VERSION)}"; \
    commit="${COMMIT:-unknown}"; \
    date="${DATE:-$(date -u +%FT%T%z)}"; \
    go build -trimpath \
        -ldflags "-s -w \
            -X github.com/danieldin95/lightstar/pkg/libstar.Version=${version} \
            -X github.com/danieldin95/lightstar/pkg/libstar.Date=${date} \
            -X github.com/danieldin95/lightstar/pkg/libstar.Commit=${commit}" \
        -o /out/lightstar ./cmd/lightstar; \
    go build -trimpath \
        -ldflags "-s -w \
            -X github.com/danieldin95/lightstar/pkg/libstar.Version=${version} \
            -X github.com/danieldin95/lightstar/pkg/libstar.Date=${date} \
            -X github.com/danieldin95/lightstar/pkg/libstar.Commit=${commit}" \
        -o /out/polarstar ./cmd/polarstar; \
    go build -trimpath -ldflags "-s -w" -o /out/startctl ./cmd/startctl

FROM debian:bookworm-slim

LABEL org.opencontainers.image.source="https://github.com/danieldin95/lightstar"

# virsh handles libvirt operations and qemu-img manages filesystem disk images.
RUN set -eu; \
    apt-get update; \
    apt-get install -y --no-install-recommends \
        libvirt-clients \
        genisoimage \
        git \
        openssh-client \
        iproute2 \
        bridge-utils \
        qemu-utils \
        ca-certificates \
        tzdata; \
    rm -rf /var/lib/apt/lists/*

COPY --from=build /out/lightstar /usr/bin/lightstar
COPY --from=build /out/polarstar /usr/bin/polarstar
COPY --from=build /out/startctl /usr/bin/startctl
COPY pkg/http/static /var/lightstar/static
COPY docker/entrypoint.sh /usr/local/bin/lightstar-entrypoint

# Default configuration, used to seed an empty /etc/lightstar volume.
COPY dist/resource/auth.json.example /usr/share/lightstar/auth.json
COPY dist/resource/permission.json.example /usr/share/lightstar/permission.json

# /lightstar is the daemon's own datastore root: it defines a pool "01" whose
# target is /lightstar/datastore/01, and the XML of every domain is written to
# /lightstar/datastore/libvirt. Create it here so the first start is clean.
RUN chmod 0755 /usr/local/bin/lightstar-entrypoint \
    && mkdir -p /etc/lightstar /var/lightstar/cert /lightstar/datastore

ENV LIGHTSTAR_LISTEN=0.0.0.0:10010 \
    LIGHTSTAR_HYPER=qemu:///system \
    LIGHTSTAR_CONF=/etc/lightstar \
    LIGHTSTAR_STATIC=/var/lightstar/static \
    LIGHTSTAR_CRT=/var/lightstar/cert \
    LIGHTSTAR_LOG_LEVEL=2

VOLUME ["/etc/lightstar", "/var/lightstar/cert", "/lightstar"]
EXPOSE 10010

# bash's /dev/tcp keeps the image free of curl/wget.
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD ["bash", "-c", "exec 3<>/dev/tcp/127.0.0.1/${LIGHTSTAR_LISTEN##*:}"]

ENTRYPOINT ["/usr/local/bin/lightstar-entrypoint"]
