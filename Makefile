.PHONY: build test lint clean docker-up docker-down openapi-lint

BINARY := bin/proxy

openapi-lint:
	npx -y @redocly/cli@latest lint docs/openapi.yaml

build:
	go build -o $(BINARY) ./cmd/proxy

test:
	go test ./...

test-integration:
	go test -tags=integration ./...

lint:
	golangci-lint run ./...

clean:
	rm -rf bin/

docker-up:
	docker compose -f docker/docker-compose.yml up -d

docker-down:
	docker compose -f docker/docker-compose.yml down

fmt:
	gofmt -w .
	goimports -w .

vet:
	go vet ./...
