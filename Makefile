.PHONY: fmt test vet build build-linux-amd64 clean

fmt:
	go fmt ./...

test:
	go test ./...

vet:
	go vet ./...

build:
	go build -trimpath -o dist/jludrip ./cmd/jludrip

build-linux-amd64:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o dist/jludrip-linux-amd64 ./cmd/jludrip

clean:
	rm -rf dist
