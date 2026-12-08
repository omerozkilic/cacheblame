ARG GO_VERSION=1.25
FROM golang:${GO_VERSION}-alpine AS build
RUN echo hello > /hello.txt

FROM alpine:3.24@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
COPY --from=build /hello.txt /hello.txt
COPY --from=busybox:1.37 /bin/busybox /bin/busybox
CMD ["cat", "/hello.txt"]
