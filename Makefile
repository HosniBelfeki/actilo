.PHONY: test race vet lint build build-windows ui docker-build docker-up docker-test sdk-test site clean

test:
	go test -v ./...

race:
	go test -race -count=1 ./...

vet:
	go vet ./...

VERSION ?= $(shell git describe --tags --always 2>/dev/null || echo 0.1.0-dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

build:
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o bin/actilo ./cmd/actilo

build-windows:
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS)" -o bin/actilo.exe ./cmd/actilo
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS) -H=windowsgui" -o bin/actilo-gui.exe ./cmd/actilo

# Compile the TypeScript UI (ui/) into internal/hud/static/js, which is embedded in the binary.
ui:
	cd ui && npm install --no-audit --no-fund && npm run build

docker-build:
	docker build -f docker/Dockerfile -t actilo:latest .

docker-up:
	docker compose up --build

docker-test:
	docker run --rm -v "$(PWD):/src" -w /src golang:1.27-bookworm sh -c "go mod tidy && go test -race -v ./..."

sdk-test:
	cd sdk/typescript && npm install --no-audit --no-fund && npm run typecheck && npm test
	cd sdk/python && python -m unittest discover -s tests

site:
	cp internal/hud/static/css/tokens.css internal/hud/static/css/lens.css internal/hud/static/js/core/lens.js site/assets/
	python -m http.server 8099 --directory site

clean:
	rm -rf bin dist coverage.txt
