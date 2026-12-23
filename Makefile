.PHONY: build-amd64 build-arm64 ipk-amd64 ipk-arm64 ipk-all clean

VERSION ?= 0.1.0
LDFLAGS := -s -w

build-amd64:
	mkdir -p dist
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="$(LDFLAGS)" -o dist/msd-prewarm-linux-amd64 .

build-arm64:
	mkdir -p dist
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -ldflags="$(LDFLAGS)" -o dist/msd-prewarm-linux-arm64 .

ipk-amd64: build-amd64
	python3 scripts/build-ipk.py --version $(VERSION) --arch x86_64 --binary dist/msd-prewarm-linux-amd64 --out dist/msd-prewarm_$(VERSION)-1_x86_64.ipk

ipk-arm64: build-arm64
	python3 scripts/build-ipk.py --version $(VERSION) --arch aarch64_generic --binary dist/msd-prewarm-linux-arm64 --out dist/msd-prewarm_$(VERSION)-1_aarch64_generic.ipk

ipk-all: ipk-amd64 ipk-arm64

clean:
	rm -rf dist
