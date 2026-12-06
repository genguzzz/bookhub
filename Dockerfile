# syntax=docker/dockerfile:1
# bookhub server image: one static binary with the web app and the reader embedded (docs/DOCKER.md).
#   docker build -t bookhub .            (VERSION=x.y.z via --build-arg)

# Set by BuildKit (CI); declared so the classic builder accepts them as --build-arg.
ARG BUILDPLATFORM

# 1. Front ends: the reader bundle and the web app, written into server/internal/webui for embedding.
FROM --platform=$BUILDPLATFORM node:22-alpine AS front
WORKDIR /src
COPY reader/package.json reader/package-lock.json reader/
COPY web/package.json web/package-lock.json web/
RUN cd reader && npm ci --no-audit --no-fund && cd ../web && npm ci --no-audit --no-fund
COPY shared shared
COPY reader reader
COPY web web
COPY server/internal/webui server/internal/webui
RUN cd reader && npm run build && cd ../web && npm run build

# 2. Server: pure Go (SQLite without cgo), cross-compiled for the target platform.
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS server
ARG TARGETOS TARGETARCH VERSION=dev
WORKDIR /src/server
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server ./
COPY --from=front /src/server/internal/webui/dist internal/webui/dist
COPY --from=front /src/server/internal/webui/reader internal/webui/reader
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /out/bookhub ./cmd/bookhub

# 3. Runtime: the binary, CA certificates and time zones; runs as an unprivileged user.
FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata && adduser -D -H -u 1000 bookhub \
  && mkdir -p /data /library && chown bookhub:bookhub /data /library
COPY --from=server /out/bookhub /usr/local/bin/bookhub
ENV BOOKHUB_LISTEN=0.0.0.0:8090 \
    BOOKHUB_DATA_DIR=/data \
    BOOKHUB_LIBRARY_ROOTS=/library
VOLUME ["/data"]
EXPOSE 8090
USER bookhub
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s CMD wget -qO- http://127.0.0.1:8090/api/health >/dev/null || exit 1
ENTRYPOINT ["/usr/local/bin/bookhub"]
