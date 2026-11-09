#!/usr/bin/env bash
set -euo pipefail

cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."

if ! command -v go >/dev/null 2>&1 && [[ -x "/c/Program Files/Go/bin/go.exe" ]]; then
  export PATH="/c/Program Files/Go/bin:$PATH"
fi

case "${1:-}" in
  gen)
    go generate ./internal/api
    npm --prefix web run gen
    ;;
  test)
    mkdir -p .cache
    go test ./... -coverprofile=.cache/coverage.out
    go tool cover -func=.cache/coverage.out | tail -n 1
    npm --prefix web run typecheck
    npm --prefix web test
    ;;
  e2e)
    npm --prefix web run test:e2e
    ;;
  build)
    mkdir -p dist
    npm --prefix web run build
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o dist/raspagent-linux-amd64 ./cmd/raspagent
    CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o dist/raspagent-linux-arm64 ./cmd/raspagent
    CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o dist/raspagent-windows-amd64.exe ./cmd/raspagent
    ;;
  *)
    echo "Usage: bash scripts/dev.sh {gen|test|e2e|build}" >&2
    exit 1
    ;;
esac
