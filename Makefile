.PHONY: build-amd64 build-arm64 clean

LDFLAGS := -s -w

build-amd64:
	mkdir -p dist
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="$(LDFLAGS)" -o dist/msd-prewarm-linux-amd64 .

build-arm64:
	mkdir -p dist
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -ldflags="$(LDFLAGS)" -o dist/msd-prewarm-linux-arm64 .

clean:
	rm -rf dist
