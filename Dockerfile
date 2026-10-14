# syntax=docker/dockerfile:1
# WeManageIt server (Core): the API, the web app and the background workers.
# Build with BuildKit; CI builds linux/amd64 and linux/arm64 and passes
# VERSION. The Go and web stages run on the build machine and cross-compile.
ARG ALPINE_VERSION=3.24
ARG DOCKER_CLI_VERSION=28
ARG TRIVY_VERSION=0.74.0

FROM --platform=$BUILDPLATFORM node:24-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
# The Wiki is built from the documentation.
COPY README.md /src/
COPY docs/*.md /src/docs/
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS server
ARG TARGETOS TARGETARCH VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
RUN export CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
 && flags="-s -w -X wemanageit/internal/version.Version=$VERSION" \
 && go build -trimpath -ldflags="$flags" -o /out/wemanageit ./cmd/server \
 && go build -trimpath -ldflags="$flags" -o /out/wmi ./cmd/wmi

# The docker CLI with its Compose and Buildx plugins, for stacks and builds.
FROM docker:${DOCKER_CLI_VERSION}-cli AS docker

# Trivy, for vulnerability discovery, checked against its release checksums.
FROM --platform=$BUILDPLATFORM alpine:${ALPINE_VERSION} AS trivy
ARG TARGETARCH TRIVY_VERSION
RUN set -eu; \
    case "$TARGETARCH" in \
      amd64) arch=64bit; sum=2ae6fe3ee734b7fdf11335663e18c75ea12dccc76062f09f164a3b0f8be4371a ;; \
      arm64) arch=ARM64; sum=b94ce1976bbf3c15b514b605ee88be7c6d94a29be2302847ff01cb794d47aad5 ;; \
      *) echo "no Trivy build for $TARGETARCH" >&2; exit 1 ;; \
    esac; \
    wget -qO /tmp/trivy.tar.gz "https://github.com/aquasecurity/trivy/releases/download/v${TRIVY_VERSION}/trivy_${TRIVY_VERSION}_Linux-${arch}.tar.gz"; \
    echo "$sum  /tmp/trivy.tar.gz" | sha256sum -c -; \
    tar -xzf /tmp/trivy.tar.gz -C /usr/local/bin trivy

FROM alpine:${ALPINE_VERSION}
ARG VERSION=dev
# git fetches repositories, deno runs Actions, trivy makes SBOMs and finds
# vulnerabilities, tini reaps the git, deno, docker and trivy processes the
# server starts.
RUN apk add --no-cache ca-certificates git deno tini tzdata
COPY --from=docker /usr/local/bin/docker /usr/local/bin/docker
COPY --from=docker /usr/local/libexec/docker/cli-plugins/docker-compose /usr/local/libexec/docker/cli-plugins/docker-compose
COPY --from=docker /usr/local/libexec/docker/cli-plugins/docker-buildx /usr/local/libexec/docker/cli-plugins/docker-buildx
COPY --from=trivy /usr/local/bin/trivy /usr/local/bin/trivy
COPY --from=server /out/wemanageit /app/wemanageit
COPY --from=server /out/wmi /usr/local/bin/wmi
COPY --from=web /src/web/dist /app/web
WORKDIR /app
ENV LISTEN_ADDR=0.0.0.0:8080 DATA_DIR=/data WEB_DIR=/app/web DENO_BIN=/usr/bin/deno
LABEL org.opencontainers.image.title="WeManageIt server" \
      org.opencontainers.image.description="WeManageIt Core: manage Docker engines, Compose stacks, Kubernetes clusters and agent-managed servers from one web app." \
      org.opencontainers.image.version="$VERSION" \
      org.opencontainers.image.licenses="AGPL-3.0-only"
EXPOSE 8080
VOLUME ["/data"]
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s CMD wget -q -O /dev/null http://127.0.0.1:8080/readyz || wget -q -O /dev/null http://127.0.0.1:8081/readyz || exit 1
ENTRYPOINT ["/sbin/tini", "--", "/app/wemanageit"]
