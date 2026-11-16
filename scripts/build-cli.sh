#!/usr/bin/env bash
set -euo pipefail

# Build local `bin/jynko` and cross-platform `bin/downloads/jynko-*` CLI binaries
# with version, commit SHA, build timestamp, and optional OAuth client credentials injected.

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"

APP_VERSION="$(tr -d '[:space:]' < "${REPO_ROOT}/VERSION")"
COMMIT_SHA="${COMMIT_SHA:-$(git -C "${REPO_ROOT}" rev-parse --short HEAD 2>/dev/null || echo "dev")}"
BUILD_TIME="${BUILD_TIME:-$(date -u +"%Y-%m-%dT%H:%M:%SZ")}"
DESKTOP_CLIENT_ID="${DESKTOP_CLIENT_ID:-${JYNKO_CLIENT_ID:-}}"
DESKTOP_CLIENT_SECRET="${DESKTOP_CLIENT_SECRET:-${JYNKO_CLIENT_SECRET:-}}"

LDFLAGS="-s -w"
LDFLAGS+=" -X github.com/gabihodoroaga/jynko-git-server/internal/version.Version=${APP_VERSION}"
LDFLAGS+=" -X github.com/gabihodoroaga/jynko-git-server/internal/version.Commit=${COMMIT_SHA}"
LDFLAGS+=" -X github.com/gabihodoroaga/jynko-git-server/internal/version.BuildTime=${BUILD_TIME}"
if [[ -n "${DESKTOP_CLIENT_ID}" ]]; then
  LDFLAGS+=" -X github.com/gabihodoroaga/jynko-git-server/internal/desktopauth.DefaultClientID=${DESKTOP_CLIENT_ID}"
fi
if [[ -n "${DESKTOP_CLIENT_SECRET}" ]]; then
  LDFLAGS+=" -X github.com/gabihodoroaga/jynko-git-server/internal/desktopauth.DefaultClientSecret=${DESKTOP_CLIENT_SECRET}"
fi

mkdir -p "${REPO_ROOT}/bin/downloads"

echo "==> Building jynko v${APP_VERSION} (commit ${COMMIT_SHA})..."

(
  cd "${REPO_ROOT}"
  CGO_ENABLED=0 go build -trimpath -ldflags="${LDFLAGS}" -o bin/jynko ./cmd/jynko
  CGO_ENABLED=0 GOOS=darwin  GOARCH=arm64 go build -trimpath -ldflags="${LDFLAGS}" -o bin/downloads/jynko-darwin-arm64 ./cmd/jynko
  CGO_ENABLED=0 GOOS=darwin  GOARCH=amd64 go build -trimpath -ldflags="${LDFLAGS}" -o bin/downloads/jynko-darwin-amd64 ./cmd/jynko
  CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="${LDFLAGS}" -o bin/downloads/jynko-windows-amd64.exe ./cmd/jynko
  CGO_ENABLED=0 GOOS=linux   GOARCH=amd64 go build -trimpath -ldflags="${LDFLAGS}" -o bin/downloads/jynko-linux-amd64 ./cmd/jynko
)

if [[ -d "${REPO_ROOT}/web/dist/web/browser" ]]; then
  mkdir -p "${REPO_ROOT}/web/dist/web/browser/downloads"
  cp "${REPO_ROOT}/bin/downloads/"* "${REPO_ROOT}/web/dist/web/browser/downloads/"
  echo "==> Synced CLI binaries into web/dist/web/browser/downloads/"
fi

echo "==> Built binaries:"
"${REPO_ROOT}/bin/jynko" version
ls -lh "${REPO_ROOT}/bin/jynko" "${REPO_ROOT}/bin/downloads/"*
