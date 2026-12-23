.PHONY: vet typecheck test test-go test-web bench build build-web check e2e

web/node_modules/.package-lock.json: web/package-lock.json
	npm ci --prefix web --no-audit --no-fund

web/dist/index.html: web/node_modules/.package-lock.json
	npm --prefix web run build

build-web: web/node_modules/.package-lock.json
	npm --prefix web run build

vet: web/dist/index.html
	go vet ./...

typecheck: web/node_modules/.package-lock.json
	npm --prefix web run typecheck

test: test-go test-web

test-go: web/dist/index.html
	go test -race ./...

test-web: web/node_modules/.package-lock.json
	npm --prefix web test

bench: web/dist/index.html
	go test ./internal/server -run '^$$' -bench . -benchmem -benchtime=500ms

build: build-web
	CGO_ENABLED=0 go build -trimpath -o bin/dolphin ./cmd/dolphin

check: build-web vet typecheck test build

e2e: build
	sh scripts/ui_e2e_test.sh
