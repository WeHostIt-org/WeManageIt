# syntax=docker/dockerfile:1
# WeManageIt server (Core): the API, the web app and the background workers.
# Build with BuildKit; CI builds linux/amd64 and linux/arm64 and passes
# VERSION. The Go and web stages run on the build machine and cross-compile.
#
# Base images are pinned by digest (the multi-platform index); update the tag
# and the digest together, also in Dockerfile.agent.
ARG ALPINE_IMAGE=alpine:3.24@sha256:294b683cb724975bec92580e1e685676bd4b50bda910ddb8c51d4cabeaec77e6
ARG DOCKER_CLI_IMAGE=docker:28-cli@sha256:625d9431a9f54c5a2bc90f24f0e1c3d55b1349fd857dd85035f98c2c9acbdd4d
ARG GO_IMAGE=golang:1.26-alpine@sha256:9ce231b28998b32e116927c61aa5c406183061d4f3f2d61b292c88e7f6bdf7ca
ARG NODE_IMAGE=node:24-alpine@sha256:44fce696f38ba8c987c4db89954051000bbd05ffd8d8659ba15ed4a8602e937f
ARG TRIVY_VERSION=0.74.0
ARG HELM_VERSION=3.19.0
ARG KUBECTL_VERSION=1.34.1
ARG OMNICTL_VERSION=1.12.2

FROM --platform=$BUILDPLATFORM ${NODE_IMAGE} AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
# No dependency install scripts: esbuild finds its binary through its
# platform package without one.
RUN npm ci --no-audit --no-fund --ignore-scripts
COPY web/ ./
# The Wiki is built from the documentation.
COPY README.md /src/
COPY docs/*.md /src/docs/
RUN npm run build

FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS server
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

# Agent binaries for the install command from Add environment. They do not
# depend on the target platform, so a multi-platform build makes them once.
FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS agents
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
# Agents leave out the uptime checkers with heavy drivers (probe_lean);
# AGENT_TAGS="" builds them in full.
ARG AGENT_TAGS=probe_lean
RUN for arch in amd64 arm64 arm; do \
      CGO_ENABLED=0 GOOS=linux GOARCH=$arch GOARM=7 go build -trimpath -tags="$AGENT_TAGS" \
        -ldflags="-s -w -X wemanageit/internal/version.Version=$VERSION" \
        -o /out/wemanageit-agent-linux-$arch ./cmd/agent || exit 1; \
    done \
 && cd /out && sha256sum wemanageit-agent-* >SHA256SUMS

# The docker CLI with its Compose and Buildx plugins, for stacks and builds.
FROM ${DOCKER_CLI_IMAGE} AS docker

# Trivy, for vulnerability discovery, checked against its release checksums.
FROM --platform=$BUILDPLATFORM ${ALPINE_IMAGE} AS trivy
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

# Helm, for Kubernetes chart previews, installs and upgrades, kubectl, for
# the browser kubectl shell, and omnictl, for Talos clusters from Sidero Omni,
# checked against the published release checksums.
FROM --platform=$BUILDPLATFORM ${ALPINE_IMAGE} AS helm
ARG TARGETARCH HELM_VERSION KUBECTL_VERSION OMNICTL_VERSION
RUN set -eu; \
    case "$TARGETARCH" in \
      amd64) sum=a7f81ce08007091b86d8bd696eb4d86b8d0f2e1b9f6c714be62f82f96a594496 ;; \
      arm64) sum=440cf7add0aee27ebc93fada965523c1dc2e0ab340d4348da2215737fc0d76ad ;; \
      *) echo "no Helm build for $TARGETARCH" >&2; exit 1 ;; \
    esac; \
    wget -qO /tmp/helm.tar.gz "https://get.helm.sh/helm-v${HELM_VERSION}-linux-${TARGETARCH}.tar.gz"; \
    echo "$sum  /tmp/helm.tar.gz" | sha256sum -c -; \
    tar -xzf /tmp/helm.tar.gz -C /tmp; \
    install -m 0755 /tmp/linux-${TARGETARCH}/helm /usr/local/bin/helm; \
    case "$TARGETARCH" in \
      amd64) sum=7721f265e18709862655affba5343e85e1980639395d5754473dafaadcaa69e3 ;; \
      arm64) sum=420e6110e3ba7ee5a3927b5af868d18df17aae36b720529ffa4e9e945aa95450 ;; \
    esac; \
    wget -qO /tmp/kubectl "https://dl.k8s.io/release/v${KUBECTL_VERSION}/bin/linux/${TARGETARCH}/kubectl"; \
    echo "$sum  /tmp/kubectl" | sha256sum -c -; \
    install -m 0755 /tmp/kubectl /usr/local/bin/kubectl; \
    case "$TARGETARCH" in \
      amd64) sum=7e79fcfa6e8ad20b92bcfe3026d01edefcc65ce2fef927f54310a0ec0dfff0c4 ;; \
      arm64) sum=333585c3d161d4f6a8280f1da26a1fb0e271252ebcc10c395b48d54192a373f4 ;; \
    esac; \
    wget -qO /tmp/omnictl "https://github.com/siderolabs/omni/releases/download/v${OMNICTL_VERSION}/omnictl-linux-${TARGETARCH}"; \
    echo "$sum  /tmp/omnictl" | sha256sum -c -; \
    install -m 0755 /tmp/omnictl /usr/local/bin/omnictl

FROM ${ALPINE_IMAGE}
ARG VERSION=dev
# git fetches repositories, deno runs Actions, trivy makes SBOMs and finds
# vulnerabilities, helm renders and installs charts, kubectl runs the
# browser kubectl shell, omnictl provisions Talos clusters, tini reaps the
# git, deno, docker, trivy, helm, kubectl and omnictl processes Core starts,
# su-exec starts Core as the wmi user, and bubblewrap runs process
# sandboxes for Actions, app builds and plugins (not setuid: it needs user
# namespaces, which the container must allow; see
# docs/security/04-release-integrity.md). bubblewrap is pinned to 0.12.0,
# Alpine 3.24's; ~ accepts the package's rebuilds.
RUN apk add --no-cache ca-certificates git deno tini tzdata su-exec bubblewrap~0.12.0 \
 && addgroup -S -g 10001 wmi \
 && adduser -S -D -u 10001 -G wmi -h /home/wmi -s /sbin/nologin wmi \
 && install -d -o wmi -g wmi -m 0700 /data
# Core runs as wmi (uid and gid 10001), never as root. Started as root (the
# Compose file, in-app upgrades), this hands /data to wmi when it still
# belongs to root from an older image, adds wmi to the group of the
# mounted Docker socket (or DOCKER_GID), and drops to wmi. Started as
# another user (Kubernetes, `--user`), it runs Core directly.
# WMI_RUN_AS_ROOT=true keeps root, for engines whose socket a group cannot
# open. See docs/security/04-release-integrity.md.
COPY --chmod=0755 <<'EOF' /usr/local/bin/wmi-entrypoint
#!/bin/sh
set -eu
if [ "$(id -u)" != 0 ] || [ "${WMI_RUN_AS_ROOT:-}" = true ]; then
	exec "$@"
fi
data=${DATA_DIR:-/data}
if [ -d "$data" ] && [ "$(stat -c %u "$data")" != 10001 ]; then
	echo "Giving $data to the wmi user (uid 10001); Core no longer runs as root." >&2
	chown -R 10001:10001 "$data"
fi
join() {
	case " $(id -G wmi) " in *" $1 "*) return ;; esac
	name=$(awk -F: -v gid="$1" '$3 == gid { print $1; exit }' /etc/group)
	if [ -z "$name" ]; then
		name=docker$1
		addgroup -g "$1" "$name"
	fi
	addgroup wmi "$name"
}
for socket in ${DOCKER_SOCKET:-} /var/run/docker.sock /run/docker.sock /var/run/podman.sock /run/podman/podman.sock; do
	if [ -S "$socket" ]; then
		join "$(stat -c %g "$socket")"
	fi
done
if [ -n "${DOCKER_GID:-}" ]; then
	join "$DOCKER_GID"
fi
exec su-exec wmi "$@"
EOF
COPY --from=docker /usr/local/bin/docker /usr/local/bin/docker
COPY --from=docker /usr/local/libexec/docker/cli-plugins/docker-compose /usr/local/libexec/docker/cli-plugins/docker-compose
COPY --from=docker /usr/local/libexec/docker/cli-plugins/docker-buildx /usr/local/libexec/docker/cli-plugins/docker-buildx
COPY --from=trivy /usr/local/bin/trivy /usr/local/bin/trivy
COPY --from=helm /usr/local/bin/helm /usr/local/bin/kubectl /usr/local/bin/omnictl /usr/local/bin/
COPY --from=server /out/wemanageit /app/wemanageit
COPY --from=server /out/wmi /usr/local/bin/wmi
# Agent binaries that the install command from Add environment downloads.
COPY --from=agents /out /app/agents
COPY --from=web /src/web/dist /app/web
WORKDIR /app
ENV LISTEN_ADDR=0.0.0.0:8080 DATA_DIR=/data WEB_DIR=/app/web DENO_BIN=/usr/bin/deno AGENT_DIR=/app/agents
LABEL org.opencontainers.image.title="WeManageIt server" \
      org.opencontainers.image.description="WeManageIt Core: manage Docker engines, Compose stacks, Kubernetes clusters and agent-managed servers from one web app." \
      org.opencontainers.image.version="$VERSION" \
      org.opencontainers.image.licenses="AGPL-3.0-only"
EXPOSE 8080
VOLUME ["/data"]
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s CMD wget -q -O /dev/null http://127.0.0.1:8080/readyz || wget -q -O /dev/null http://127.0.0.1:8081/readyz || exit 1
ENTRYPOINT ["/sbin/tini", "--", "/usr/local/bin/wmi-entrypoint", "/app/wemanageit"]
