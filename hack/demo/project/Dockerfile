FROM golang:1.24-alpine AS build
WORKDIR /app
COPY go.mod ./
RUN go mod download
COPY . .
RUN go build -o /out/hello ./src

FROM alpine:3.21
COPY --from=build /out/hello /usr/local/bin/hello
CMD ["hello"]
