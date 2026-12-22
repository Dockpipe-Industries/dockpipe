# Reproduce a CLI for downstream checks before its release exists.
# Only public, immutable source and module inputs enter this build.
FROM golang:1.26.12-bookworm@sha256:d82c8c8dab5c865232fec0667bc1d1e7796800739ec1cac0c9ba88dd744adeb0 AS builder
ARG SOURCE_SHA
ARG CLI_VERSION
WORKDIR /src
RUN test "${#SOURCE_SHA}" = 40 && \
    git init -q && \
    git fetch --no-tags --depth 1 https://github.com/Dockpipe-Industries/dockpipe.git "$SOURCE_SHA" && \
    git checkout -q --detach FETCH_HEAD && \
    test "$(git rev-parse HEAD)" = "$SOURCE_SHA"

ENV GOWORK=off GOENV=off CGO_ENABLED=0 GOAUTH=off GOTOOLCHAIN=local
RUN test "$(go env GOVERSION)" = go1.26.12 && \
    go mod download && go mod verify && \
    git diff --exit-code -- go.mod go.sum
RUN --network=none test -n "$CLI_VERSION" && \
    go build -mod=readonly -buildvcs=false -trimpath \
        -ldflags "-s -w -X main.Version=$CLI_VERSION" -o /out/dockpipe ./src/cmd

FROM scratch
COPY --from=builder /out/dockpipe /dockpipe
