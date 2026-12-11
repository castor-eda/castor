.PHONY: build test test-e2e lint release clean

VERSION ?= 1.0.0
LDFLAGS := -s -w -X main.version=$(VERSION)

build:
	CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o bin/castor ./cmd/castor
	CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o bin/castord ./cmd/castord

test:
	go test -v -race ./...

test-e2e:
	go test -v -race ./internal/workspace -run TestEndToEndMultiUserFlow

lint:
	go vet ./...

release:
	mkdir -p dist
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o dist/castor-linux-amd64 ./cmd/castor
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o dist/castord-linux-amd64 ./cmd/castord
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o dist/castor-linux-arm64 ./cmd/castor
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o dist/castord-linux-arm64 ./cmd/castord
	GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o dist/castor-darwin-arm64 ./cmd/castor
	GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o dist/castord-darwin-arm64 ./cmd/castord

clean:
	rm -f bin/castor bin/castord
	rm -f dist/castor-* dist/castord-*
