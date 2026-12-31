.PHONY: test race vet lint build build-windows ui docker-build docker-up docker-test sdk-test site clean demo-gif social-card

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

# Preview the website. Merging a change in site/ publishes it (.github/workflows/site.yml).
# The video is only in the actilo/actilo.github.io repository, so it does not play here.
site:
	cp internal/hud/static/css/tokens.css internal/hud/static/css/lens.css internal/hud/static/js/core/lens.js site/assets/
	python -m http.server 8099 --directory site

clean:
	rm -rf bin dist coverage.txt

# Re-render the pill and Lens demo (docs/media/actilo-pill-lens.gif) after a UI change.
# Needs Chrome, Node 22 and ffmpeg; nothing is downloaded.
CHROME ?= C:/Program Files/Google/Chrome/Application/chrome.exe
demo-gif:
	rm -rf docs/media/demo/frames
	node docs/media/demo/capture.mjs "$(CHROME)" "$(CURDIR)/docs/media/demo/demo.html" docs/media/demo/frames 12 12
	ffmpeg -v error -y -framerate 12 -i docs/media/demo/frames/f%04d.png -vf "scale=800:-1:flags=lanczos,palettegen=max_colors=256:stats_mode=full" docs/media/demo/palette.png
	ffmpeg -v error -y -framerate 12 -i docs/media/demo/frames/f%04d.png -i docs/media/demo/palette.png -filter_complex "[0:v]scale=800:-1:flags=lanczos[v];[v][1:v]paletteuse=dither=bayer:bayer_scale=4:diff_mode=rectangle" -loop 0 docs/media/actilo-pill-lens.gif
	rm -rf docs/media/demo/frames docs/media/demo/palette.png

# The picture that shows when someone shares the project. Needs Chrome.
social-card:
	"$(CHROME)" --headless=new --disable-gpu --hide-scrollbars --allow-file-access-from-files --window-size=1280,640 --virtual-time-budget=3000 --screenshot="$(CURDIR)/site/assets/actilo-social-card.png" "file:///$(CURDIR)/brand/social-card.html"
