.PHONY: test test-go test-web bench build e2e

test: test-go test-web

test-go:
	go test -race ./...

test-web:
	npm --prefix web test

bench:
	go test ./internal/server ./internal/media -run '^$$' -bench . -benchmem -benchtime=500ms

web/node_modules/.bin/vite: web/package-lock.json
	npm ci --prefix web --no-audit --no-fund

build: web/node_modules/.bin/vite
	npm --prefix web run build
	CGO_ENABLED=0 go build -trimpath -o bin/voice-gateway ./cmd/voice-gateway

e2e: build
	sh scripts/ui_e2e_test.sh
