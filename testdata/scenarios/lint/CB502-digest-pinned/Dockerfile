FROM golang:1.25-alpine@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef AS build
RUN echo hello > /hello.txt

FROM scratch
COPY --from=build /hello.txt /hello.txt
COPY --from=busybox:1.37@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef /bin/busybox /bin/busybox
