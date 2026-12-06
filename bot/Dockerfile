# syntax=docker/dockerfile:1

# ---- Build -------------------------------------------------------------------
ARG GO_VERSION=1.27
FROM golang:${GO_VERSION}-trixie AS build

# libdave is Discord's DAVE (end-to-end encrypted voice) library, used through cgo.
# Keep this version in step with the one godave expects (see godave's libdave/release.txt).
ARG LIBDAVE_VERSION=v1.1.0
ARG TARGETARCH

RUN apt-get update \
 && apt-get install -y --no-install-recommends unzip pkg-config \
 && rm -rf /var/lib/apt/lists/*

RUN set -eux; \
    case "${TARGETARCH:-amd64}" in \
      amd64) arch=X64 ;; \
      arm64) arch=ARM64 ;; \
      *) echo "unsupported architecture: ${TARGETARCH}" >&2; exit 1 ;; \
    esac; \
    curl -fsSL -o /tmp/libdave.zip \
      "https://github.com/discord/libdave/releases/download/${LIBDAVE_VERSION}/cpp/libdave-Linux-${arch}-boringssl.zip"; \
    mkdir -p /usr/local/include /usr/local/lib/pkgconfig; \
    unzip -j /tmp/libdave.zip include/dave/dave.h -d /usr/local/include; \
    unzip -j /tmp/libdave.zip lib/libdave.so -d /usr/local/lib; \
    printf 'Name: dave\nDescription: Discord DAVE protocol\nVersion: %s\nLibs: -L/usr/local/lib -ldave\nCflags: -I/usr/local/include\n' \
      "${LIBDAVE_VERSION}" > /usr/local/lib/pkgconfig/dave.pc; \
    ldconfig; \
    rm /tmp/libdave.zip

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .

ARG VERSION=dev
RUN CGO_ENABLED=1 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/fenrir ./cmd/fenrir

# ---- Run ---------------------------------------------------------------------
FROM debian:trixie-slim

RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --system --uid 10001 --home-dir /app fenrir \
 && mkdir -p /app/data \
 && chown fenrir /app/data

COPY --from=build /usr/local/lib/libdave.so /usr/local/lib/libdave.so
RUN ldconfig
COPY --from=build /out/fenrir /usr/local/bin/fenrir

USER fenrir
WORKDIR /app
ENV DATABASE_PATH=/app/data/fenrir.db
VOLUME ["/app/data"]

ENTRYPOINT ["fenrir"]
