FROM alpine:3.24@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
RUN apk add --no-cache ca-certificates
COPY app /app
ARG BUILD_ID
ARG COMMIT_SHA
ENV BUILD_ID=${BUILD_ID}
LABEL org.opencontainers.image.revision=$COMMIT_SHA
ENTRYPOINT ["/app"]
CMD ["--help"]
