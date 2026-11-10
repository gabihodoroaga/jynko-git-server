# Stage 1: Build Angular SPA
FROM node:22-alpine AS web-builder
WORKDIR /web
COPY web/package.json ./
RUN npm install
COPY web/ ./
RUN npm run build

# Stage 2: Build static Go server & cross-platform CLI binaries
FROM golang:1.27-alpine AS go-builder
RUN apk add --no-cache git ca-certificates
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/jynko-git-server ./cmd/server

# Build cross-platform jynko CLI binaries (OAuth credentials injected at build time only)
ARG DESKTOP_CLIENT_ID=""
ARG DESKTOP_CLIENT_SECRET=""
RUN mkdir -p /out/downloads && \
    LDFLAGS="-s -w -X github.com/gabihodoroaga/jynko-git-server/internal/desktopauth.DefaultClientID=${DESKTOP_CLIENT_ID} -X github.com/gabihodoroaga/jynko-git-server/internal/desktopauth.DefaultClientSecret=${DESKTOP_CLIENT_SECRET}" && \
    CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags="${LDFLAGS}" -o /out/downloads/jynko-darwin-arm64 ./cmd/jynko && \
    CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -trimpath -ldflags="${LDFLAGS}" -o /out/downloads/jynko-darwin-amd64 ./cmd/jynko && \
    CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="${LDFLAGS}" -o /out/downloads/jynko-windows-amd64.exe ./cmd/jynko && \
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="${LDFLAGS}" -o /out/downloads/jynko-linux-amd64 ./cmd/jynko

# Stage 3: Minimal Cloud Run runtime image with native git + ca-certificates + Angular SPA bundle
FROM alpine:3.20
RUN apk add --no-cache git git-daemon ca-certificates tzdata && \
    mkdir -p /tmp/git-cloud-repos /tmp/git-cloud-gcs /app/web/dist/web/browser
WORKDIR /app
COPY --from=go-builder /out/jynko-git-server /usr/local/bin/jynko-git-server
COPY --from=web-builder /web/dist/web/browser /app/web/dist/web/browser
COPY --from=go-builder /out/downloads /app/web/dist/web/browser/downloads

ENV PORT=8080 \
    SPA_DIST_DIR=/app/web/dist/web/browser \
    TMP_REPOS_DIR=/tmp/git-cloud-repos \
    MAX_TMP_CACHE_MB=750 \
    PACK_COMPACTION_THRESHOLD=10

EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/jynko-git-server"]
