# syntax=docker/dockerfile:1
ARG GO_VERSION=1.24

FROM golang:${GO_VERSION} AS build
WORKDIR /src
ARG VERSION=synthetic-default
ENV CGO_ENABLED=0 APP_VERSION=9.9.9-sentinel
# Dependencies first, for the cache.
COPY modules.txt ./
RUN cat modules.txt
COPY --exclude=*.md cmd internal ./
RUN go build \
    -ldflags "-X main.version=${VERSION}" \
    -o /out/app ./cmd/app

FROM alpine:3.20 AS runtime
ARG VERSION
LABEL org.opencontainers.image.version=$VERSION
COPY --from=build /out/app /usr/local/bin/app
ENTRYPOINT ["/usr/local/bin/app"]
