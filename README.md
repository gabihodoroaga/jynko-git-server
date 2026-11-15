# jynko Git Server (`github.com/gabihodoroaga/jynko-git-server`)

A cloud-native, serverless Git server, Pull Request & Code Review platform, Cloud Source Repositories (CSR) migration/write-through mirror hub, and built-in Model Context Protocol (`/mcp`) server designed for **Google Cloud Run**.

---

## Architecture Highlights

- **Backend (`cmd/server`, `internal/api`):** Golang **Gin** REST API (`/api/v1/*`), Smart HTTP Git transport (`/git/<owner>/<repo>.git`), and Streamable HTTP MCP server (`/mcp`).
- **Frontend (`web/`):** Responsive **Angular 19** Single-Page Application (Standalone Components + Signals + Tailwind CSS clean white theme).
- **Storage Engine (`internal/store`):**
  - **Google Cloud Storage (GCS):** Stores immutable Git `.pack` and `.idx` files (`repos/<repoId>/packs/`), hydrated on demand into Cloud Run's in-memory `/tmp` (`tmpfs`) without GCS FUSE.
  - **Cloud Firestore:** Stores atomic branch/tag references, distributed write leases, pull requests, inline diff comments, reviews, collaborators, branch protections, and webhooks under environment-prefixed root collections:
    - Development: `jg-dev-repositories`
    - Staging: `jg-stg-repositories`
    - Production: `jg-prd-repositories`
  - **Local Disk Persistence:** In local development mode, state is atomically persisted to `/tmp/git-cloud-gcs/metadata.json` (`NewFileBackedMemoryStore`) so repositories, branches, and PRs survive server restarts.
- **Structured Logging (`internal/logging`):** Built on Go's `log/slog` (`slog.NewJSONHandler`) with native Google Cloud Logging fields (`severity`, `message`, `timestamp`, `httpRequest`, `logging.googleapis.com/sourceLocation`, `logging.googleapis.com/trace`).

---

## Running Locally

### Option 1: Single Command on Port `8084` (Go Server + Built Angular Bundle)
Build the Angular bundle once and run the Go server:
```bash
npm --prefix web run build
ALLOW_DEV_AUTH=true DEV_USER_EMAIL=admin@company.com go run ./cmd/server
```
- **Web UI:** http://localhost:8084
- **Git Clone / Push URL:** `http://localhost:8084/git/<owner>/<repo>.git`
- **MCP Endpoint:** `http://localhost:8084/mcp`

### Option 2: Live-Reload Development (`:8084` API + `:4204` Angular Dev Server)
1. **Terminal 1 (Go Gin API & Git Server on `:8084`):**
   ```bash
   ALLOW_DEV_AUTH=true DEV_USER_EMAIL=admin@company.com go run ./cmd/server
   ```
2. **Terminal 2 (Angular Dev Server on `:4204`):**
   ```bash
   npm --prefix web start
   ```
   Open http://localhost:4204 (automatically proxies `/api`, `/git`, `/mcp`, `/downloads`, and `/healthz` to `http://localhost:8084`).

---

## Configuration & Environment Variables

| Variable | Default | Description |
| :--- | :--- | :--- |
| `PORT` | `8084` | HTTP listen port (`8080` in `Dockerfile` for Cloud Run). |
| `GCP_PROJECT_ID` | `""` | Google Cloud Project ID. When empty, runs in local file-backed mode. |
| `FIRESTORE_DATABASE` | `(default)` | Cloud Firestore database ID. |
| `PROJECT_PREFIX` | `jg` | Root Firestore collection project prefix. |
| `ENV_PREFIX` | `dev` | Environment prefix (`dev`, `stg`, `prd` → `jg-dev-repositories`, `jg-stg-repositories`, `jg-prd-repositories`). |
| `GCS_BUCKET` | `""` | GCS bucket for Git packfiles (`gs://<bucket>/repos/<repoId>/packs/`). |
| `IAP_AUDIENCE` | `""` | Google Cloud IAP JWT audience (`/projects/<num>/locations/<region>/services/<svc>` or `/projects/<num>/global/backendServices/<id>`). |
| `ALLOWED_OIDC_AUDIENCES` | `""` | Comma-separated OAuth 2.0 Client IDs accepted on `Authorization: Bearer <id_token>` requests. |
| `ALLOWED_CORS_ORIGINS` | `""` | Comma-separated additional cross-origin origins allowed alongside same-origin requests. |
| `ALLOW_DEV_AUTH` | `false` | Enables local development authentication fallback (`DEV_USER_EMAIL`). Forbidden in Cloud Run (`K_SERVICE` set). |
| `DEV_USER_EMAIL` | `dev@localhost` | Default user email when `ALLOW_DEV_AUTH=true`. |
| `LOCAL_GCS_DIR` | `/tmp/git-cloud-gcs` | Local directory for packfiles and `metadata.json` when running locally. |
| `TMP_REPOS_DIR` | `/tmp/git-cloud-repos` | Ephemeral bare-Git hydration directory (`tmpfs` on Cloud Run Gen2). |
| `MAX_TMP_CACHE_MB` | `750` | Maximum `/tmp` bare-repo LRU cache budget in MiB. |
| `PACK_COMPACTION_THRESHOLD` | `10` | Packfile count threshold before full `git repack -ad` compaction. |
| `WRITE_LEASE_SECONDS` | `90` | Distributed Firestore write-lease TTL in seconds (auto-renewed via heartbeat during pushes). |
| `PACK_DELETE_GRACE_SECONDS` | `300` | Grace window in seconds before superseded compacted GCS packfiles are deleted. |
| `SPA_DIST_DIR` | `./web/dist/web/browser` | Path to compiled Angular SPA static assets. |
| `LOG_LEVEL` | `INFO` | Minimum structured log level (`DEBUG`, `INFO`, `WARNING`, `ERROR`, `CRITICAL`). |

---

## Firestore Collection Migration Tool

To recursively copy documents and all nested subcollections (`refs`, `collaborators`, `branch_protections`, `settings`, `webhooks`, `pull_requests`, `reviews`, `comments`) from an existing collection to a prefixed collection:

```bash
# Dry run preview
go run ./cmd/migrate-collection \
  -project=YOUR_GCP_PROJECT_ID \
  -database="(default)" \
  -from=repositories \
  -to=jg-dev-repositories \
  -dry-run

# Execute recursive copy
go run ./cmd/migrate-collection \
  -project=YOUR_GCP_PROJECT_ID \
  -database="(default)" \
  -from=repositories \
  -to=jg-dev-repositories
```

---

## Deploying to Google Cloud Run

### Using the Deployment Script (`scripts/deploy-cloudrun.sh`)
```bash
chmod +x scripts/deploy-cloudrun.sh

# Deploy dev (uses Firestore collection jg-dev-repositories)
./scripts/deploy-cloudrun.sh dev my-gcp-project my-git-packs-dev

# Deploy staging (uses Firestore collection jg-stg-repositories)
./scripts/deploy-cloudrun.sh stg my-gcp-project my-git-packs-stg

# Deploy production (uses Firestore collection jg-prd-repositories)
./scripts/deploy-cloudrun.sh prd my-gcp-project my-git-packs-prd "/projects/123/global/backendServices/456"
```

### Using Google Cloud Build (`cloudbuild.yaml`)
```bash
gcloud builds submit --config=cloudbuild.yaml \
  --substitutions=_ENV_PREFIX=dev,_GCS_BUCKET=my-git-packs-dev,_REGION=europe-west3,_DESKTOP_CLIENT_ID=$DESKTOP_CLIENT_ID,_DESKTOP_CLIENT_SECRET=$DESKTOP_CLIENT_SECRET
```
