.PHONY: test lint build snapshot

test:
	go test -race ./...

lint:
	golangci-lint run ./...

build:
	CGO_ENABLED=0 go build -o bin/cacheblame ./cmd/cacheblame

snapshot:
	goreleaser release --snapshot --clean --skip=sign,sbom,docker
