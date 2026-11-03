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
  build-hub)
    mkdir -p dist
    npm --prefix web run build
    CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o dist/raspagent-hub ./cmd/hub
    ;;
  build-agent)
    mkdir -p dist
    CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o dist/raspagent-agent.exe ./cmd/agent
    ;;
  *)
    echo "Usage: bash scripts/dev.sh {gen|test|e2e|build-hub|build-agent}" >&2
    exit 1
    ;;
esac
