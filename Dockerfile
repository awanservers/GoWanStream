# GoWanStream — image multi-arch (linux/amd64 + linux/arm64).
#
# Build: Go statis CGO_ENABLED=0 (SQLite modernc murni Go), cross-compile
# dari platform builder ($BUILDPLATFORM + GOARCH=$TARGETARCH) jadi build
# arm64 tidak perlu emulasi untuk tahap Go. Runtime Alpine ramping berisi
# ffmpeg+ffprobe (engine stream -c copy + probe/thumbnail aset),
# ca-certificates (TLS keluar), tzdata (zona IANA), su-exec (drop
# privilege di entrypoint), dan wget busybox bawaan Alpine untuk
# HEALTHCHECK.
#
# Versi panel: --build-arg VERSION=0.1.0 COMMIT=abc1234 (tanpa awalan v;
# template panel menambahkannya). Default build lokal: v0.1.0-dev.

ARG GO_VERSION=1.27.5
ARG ALPINE_VERSION=3.23

FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-alpine AS build
WORKDIR /src

# Layer dependensi terpisah supaya cache tidak gugur tiap kode berubah.
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download

COPY . .

ARG VERSION=0.1.0-dev
ARG COMMIT=
ARG TARGETOS=linux
ARG TARGETARCH
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath \
      -ldflags "-s -w -X main.Version=${VERSION} -X main.Commit=${COMMIT}" \
      -o /out/gowanstream ./cmd/gowanstream

FROM alpine:${ALPINE_VERSION}

# apk upgrade dulu: patch keamanan base image masuk walau tag Alpine
# belum diperbarui (gerbang Trivy CI menolak HIGH/CRITICAL yang ada fix).
RUN apk upgrade --no-cache \
 && apk add --no-cache ffmpeg ca-certificates tzdata su-exec \
 && addgroup -S -g 10001 gowan \
 && adduser -S -D -H -u 10001 -G gowan gowan \
 && mkdir -p /data \
 && chown gowan:gowan /data

COPY --from=build /out/gowanstream /usr/local/bin/gowanstream
COPY docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh
RUN chmod 0755 /usr/local/bin/gowanstream /usr/local/bin/docker-entrypoint.sh

# Port di dalam container selalu 8080; ganti port host lewat PORT di
# .env (compose), bukan GOWAN_ADDR, supaya HEALTHCHECK tetap benar.
ENV GOWAN_ADDR=:8080 \
    GOWAN_DATA=/data

WORKDIR /app
VOLUME ["/data"]
EXPOSE 8080

# Exec form, alat yang benar-benar ada: wget busybox Alpine.
# Jangan ganti ke CMD-SHELL/curl — curl tidak dipasang di image ini.
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD ["wget", "-q", "-O", "/dev/null", "http://127.0.0.1:8080/healthz"]

# Entrypoint mulai sebagai root HANYA untuk memastikan /data bisa
# ditulis user gowan (volume/bind kosong baru milik root), lalu exec
# su-exec gowan — proses aplikasi sendiri tidak pernah jalan root.
# Perintah selain binary aplikasi (mis. chown manual) di-exec apa
# adanya sebagai user pemanggil. Bila container dijalankan dengan
# --user non-root, chown dilewati dan /data harus sudah bisa ditulis
# user itu.
ENTRYPOINT ["/usr/local/bin/docker-entrypoint.sh"]
CMD ["/usr/local/bin/gowanstream"]

ARG VERSION=0.1.0-dev
ARG COMMIT=
LABEL org.opencontainers.image.title="GoWanStream" \
      org.opencontainers.image.description="Panel self-hosted live RTMP video pre-recorded 24/7" \
      org.opencontainers.image.source="https://github.com/awanservers/GoWanStream" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${COMMIT}"
