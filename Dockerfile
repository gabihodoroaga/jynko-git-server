# Stage 1: Build static Go binary
FROM golang:1.23-alpine AS builder
RUN apk add --no-cache git ca-certificates
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/git-cloud-server ./cmd/server

# Stage 2: Minimal Cloud Run runtime image with native git + ca-certificates
FROM alpine:3.20
RUN apk add --no-cache git git-daemon ca-certificates tzdata && \
    mkdir -p /tmp/git-cloud-repos /tmp/git-cloud-gcs
COPY --from=builder /out/git-cloud-server /usr/local/bin/git-cloud-server

ENV PORT=8080 \
    TMP_REPOS_DIR=/tmp/git-cloud-repos \
    MAX_TMP_CACHE_MB=750 \
    PACK_COMPACTION_THRESHOLD=10

EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/git-cloud-server"]
