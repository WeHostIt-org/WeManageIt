# Builds the agent's .deb and .rpm packages in a release
# (scripts/release-files.sh, which assembles the context). The result is
# only files: docker buildx build --output type=local,dest=OUT .
ARG GO_IMAGE=golang:1.26.12@sha256:5f240956f965ebed294243ca174e775f8357e25d3a7bce8923d69c0909b08f7f
# The image the CI's own jobs use, pinned there too; only its Debian is used.
FROM ${GO_IMAGE} AS build
ARG VERSION
ARG SOURCE_DATE_EPOCH
RUN apt-get update && apt-get install -y --no-install-recommends rpm && rm -rf /var/lib/apt/lists/*
WORKDIR /src
COPY . .
RUN sh deploy/packages/agent/test.sh
RUN sh scripts/package-agent.sh "$VERSION" agents /out

FROM scratch
COPY --from=build /out /
