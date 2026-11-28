GO  ?= go
NPM ?= npm

# node_modules contains Go packages from third-party npm deps, so never use
# ./... — enumerate the packages we own.
PKGS := ./cmd/... ./internal/... ./web

.PHONY: all web web-deps build start run test vet lint fmt clean-web clean

all: build

web-deps:
	cd web && $(NPM) ci

web:
	@if [ ! -d web/node_modules ]; then cd web && $(NPM) ci; fi
	cd web && $(NPM) run build

build: web
	$(GO) build -trimpath \
		-ldflags "-s -w -X github.com/cn-maul/todo/internal/buildinfo.Version=$$(git describe --tags --always --dirty 2>/dev/null || echo 0.4.0-m3)" \
		-o bin/todo ./cmd/todo

# Build web + binary, then serve (Ctrl+C to stop).
start:
	./scripts/start.sh

run:
	$(GO) run ./cmd/todo serve

test:
	$(GO) test $(PKGS)

vet:
	$(GO) vet $(PKGS)

lint:
	cd web && $(NPM) run lint

fmt:
	gofmt -w cmd internal web/embed.go

clean-web:
	rm -rf web/dist/assets web/dist/index.html
	@touch web/dist/.gitkeep

clean:
	rm -rf bin web/dist/assets web/dist/index.html
	@touch web/dist/.gitkeep
