.PHONY: build fmt test run
build:
	go build -o email-mcp-proxy ./cmd/email-mcp-proxy
fmt:
	gofmt -w cmd internal migrations
test:
	test -z "$$(gofmt -l cmd internal migrations)"
	go vet ./...
	go test -race ./...
run:
	go run ./cmd/email-mcp-proxy
