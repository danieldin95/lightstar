# syntax=docker/dockerfile:1
#
# LightStar runs as a libvirt *client*: the daemon calls the virsh CLI, so the
# image needs the client tools but never links against libvirt itself.
#
FROM golang:1.23-bookworm AS build

WORKDIR /src
ENV CGO_ENABLED=0
ENV GOFLAGS=-mod=vendor

# Copy the vendor tree on its own so source edits do not refetch it.
COPY go.mod go.sum VERSION ./
COPY vendor ./vendor
COPY cmd ./cmd
COPY pkg ./pkg

ARG VERSION=""
ARG COMMIT=""
RUN set -eu; \
    version="${VERSION:-$(cat VERSION)}"; \
    commit="${COMMIT:-unknown}"; \
    go build -trimpath \
        -ldflags "-s -w \
            -X github.com/danieldin95/lightstar/pkg/libstar.Version=${version} \
            -X github.com/danieldin95/lightstar/pkg/libstar.Commit=${commit}" \
        -o /out/lightstar ./cmd/lightstar

FROM debian:bookworm-slim

# virsh is the only runtime dependency: the service shells out to it for every
# libvirt operation, so the client package is required even though nothing is
# linked against libvirt.
RUN set -eu; \
    apt-get update; \
    apt-get install -y --no-install-recommends \
        libvirt-clients \
        ca-certificates \
        tzdata; \
    rm -rf /var/lib/apt/lists/*

COPY --from=build /out/lightstar /usr/bin/lightstar
COPY pkg/http/static /var/lightstar/static
COPY docker/entrypoint.sh /usr/local/bin/lightstar-entrypoint

# Default configuration, used to seed an empty /etc/lightstar volume.
COPY dist/resource/auth.json.example /usr/share/lightstar/auth.json
COPY dist/resource/zone.json.example /usr/share/lightstar/zone.json
COPY dist/resource/permission.json.example /usr/share/lightstar/permission.json

RUN chmod 0755 /usr/local/bin/lightstar-entrypoint \
    && mkdir -p /etc/lightstar /var/lightstar/cert

ENV LIGHTSTAR_LISTEN=0.0.0.0:10010 \
    LIGHTSTAR_HYPER=qemu:///system \
    LIGHTSTAR_CONF=/etc/lightstar \
    LIGHTSTAR_STATIC=/var/lightstar/static \
    LIGHTSTAR_CRT=/var/lightstar/cert \
    LIGHTSTAR_LOG_LEVEL=2

VOLUME ["/etc/lightstar", "/var/lightstar/cert"]
EXPOSE 10010

# bash's /dev/tcp keeps the image free of curl/wget.
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD ["bash", "-c", "exec 3<>/dev/tcp/127.0.0.1/${LIGHTSTAR_LISTEN##*:}"]

ENTRYPOINT ["/usr/local/bin/lightstar-entrypoint"]
