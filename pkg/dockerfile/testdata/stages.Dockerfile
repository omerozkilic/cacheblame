FROM golang:1.27 AS Build
WORKDIR /src
COPY go.mod go.sum ./
RUN go build -o /out/app .

FROM scratch
COPY --from=build /out/app /app
ENTRYPOINT ["/app"]
