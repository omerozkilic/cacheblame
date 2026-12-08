FROM golang:1.27@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
ARG GITEA_VERSION
WORKDIR /src
COPY go.mod ./
RUN go mod download
CMD ["true"]
