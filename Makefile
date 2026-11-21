.PHONY: test test-integration lint fmt vet openapi-lint

openapi-lint:
	npx -y @redocly/cli@latest lint docs/openapi.yaml

test:
	go test ./...

test-integration:
	go test -tags=integration ./...

lint:
	golangci-lint run ./...

fmt:
	gofmt -w .
	goimports -w .

vet:
	go vet ./...
