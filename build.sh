#!/usr/bin/env bash
set -euo pipefail

target="${1:-linux}"

echo "Running unit tests..."
CGO_ENABLED=0 go test -count=1 ./...

build_linux() {
  echo "Building Linux binary (plextray)..."
  GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o plextray ./cmd/plextray
  echo "Built ./plextray"
}

build_windows() {
  echo "Building Windows binary (PlexTray.exe)..."
  GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -ldflags="-H windowsgui" -o PlexTray.exe ./cmd/plextray
  echo "Built ./PlexTray.exe"
}

case "$target" in
  linux)   build_linux ;;
  windows) build_windows ;;
  all)     build_linux; build_windows ;;
  *)
    echo "Usage: $0 [linux|windows|all]" >&2
    exit 1
    ;;
esac
