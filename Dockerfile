# Stage 1: Build Angular SPA
FROM node:22-alpine AS web-builder
WORKDIR /web
COPY web/package.json ./
RUN npm install
COPY web/ ./
RUN npm run build

# Stage 2: Build static Go binary
FROM golang:1.27-alpine AS go-builder
RUN apk add --no-cache git ca-certificates
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/jinko-git-server ./cmd/server

# Stage 3: Minimal Cloud Run runtime image with native git + ca-certificates + Angular SPA bundle
FROM alpine:3.20
RUN apk add --no-cache git git-daemon ca-certificates tzdata && \
    mkdir -p /tmp/git-cloud-repos /tmp/git-cloud-gcs /app/web/dist/web/browser
WORKDIR /app
COPY --from=go-builder /out/jinko-git-server /usr/local/bin/jinko-git-server
COPY --from=web-builder /web/dist/web/browser /app/web/dist/web/browser

ENV PORT=8080 \
    SPA_DIST_DIR=/app/web/dist/web/browser \
    TMP_REPOS_DIR=/tmp/git-cloud-repos \
    MAX_TMP_CACHE_MB=750 \
    PACK_COMPACTION_THRESHOLD=10

EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/jinko-git-server"]
