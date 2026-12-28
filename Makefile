.PHONY: test build
test:
	go vet ./... && go test -race ./...

build:
	for arch in amd64 arm64; do CGO_ENABLED=0 GOOS=linux GOARCH=$$arch go build -trimpath -ldflags "-s -w" -o dist/plugin-linux-$$arch . || exit 1; done
