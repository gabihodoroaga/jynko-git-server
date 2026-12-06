# Jynko Git Server (`jynko-git-server`)

A cloud-native Git server with pull requests, code review, Cloud Source Repositories (CSR) migration and mirroring, and a built-in Model Context Protocol (`/mcp`) server for AI agents. It runs as a single container on **Google Cloud Run** or **Google Kubernetes Engine (GKE)**, with Git data in Cloud Storage and metadata in Firestore.

---

## Main Features

- **Git hosting over Smart HTTP:** clone, fetch and push at `/git/<owner>/<repo>.git`. Packfiles are stored in Google Cloud Storage and loaded on demand into a local `/tmp` cache, with distributed write leases so several instances can serve the same repository safely.
- **Repositories & access control:** internal and private repositories, collaborators with read / write / admin roles, and Google Identity-Aware Proxy (IAP) or OIDC bearer-token sign-in.
- **Code browser:** browse files by branch or tag, view commit history, and open any commit to see its full diff (file tree or list on the left, diff on the right).
- **Pull requests & code review:** compare branches, open PRs, inline diff comments, reviews (approve / request changes), viewed-file tracking, and merge or squash merges with optional source branch deletion.
- **Branch protection & governance:** protected branches (no force-push or deletion), `CODEOWNERS` approval checks, built-in push policies (branch name and commit message rules, max file size, secret scanning), signed HTTP pre-receive hooks, and HMAC-signed webhooks.
- **Cloud Source Repositories:** import existing CSR repositories and keep an optional write-through mirror in sync.
- **Cloud Build integration:** see and trigger Cloud Build runs for a repository.
- **MCP server for AI agents (`/mcp`):** tools to list repositories, branches and files, read files, compare branches, and create, comment on, review and merge pull requests. Trusted agents can act on behalf of a person, so actions are shown under that person's name.
- **`jynko` CLI:** Google sign-in (`jynko login`), an auto-refreshing Git remote helper (`git-remote-jynko`) and credential helper, and an MCP stdio proxy (`jynko mcp`) for AI IDEs and agents. It also works with GCE/GKE Workload Identity, without a browser login.
- **Web UI:** responsive Angular single-page app served by the same container.
- **Cloud-ready operations:** structured JSON logs with Google Cloud Logging fields, request tracing, `/healthz`, and a local file-backed mode for development.

---

## Deployment Targets

- **Google Cloud Run (recommended):** serverless, scales to zero, and can be protected with Cloud Run's native IAP or an HTTPS load balancer with IAP. See [Deploying to Google Cloud Run](#deploying-to-google-cloud-run) and [`docs/GCP_DEPLOYMENT_AND_IAP_GUIDE.md`](docs/GCP_DEPLOYMENT_AND_IAP_GUIDE.md).
- **Google Kubernetes Engine (GKE):** the same container image runs as a regular Deployment. See [Running on GKE](#running-on-google-kubernetes-engine-gke).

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
| `TRUSTED_AGENT_EMAILS` | `""` | Comma-separated agent service accounts (e.g. the Scion agent) allowed to pass `on_behalf_of: "Name <email>"` on the MCP PR tools (`create_pull_request`, `comment_on_pull_request`, `review_pull_request`, `merge_pull_request`), so the action is shown as that person. Access checks keep using the agent account, and the person must also have access to the repository. |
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

---

## Running on Google Kubernetes Engine (GKE)

The container built from the `Dockerfile` can also run on GKE. There is no Kubernetes manifest in this repository yet; a typical setup is:

- **Image:** build and push the image to Artifact Registry (for example with `cloudbuild.yaml`) and run it as a `Deployment` listening on `PORT=8080`, with a `Service` in front of it.
- **Identity:** use GKE Workload Identity, binding the Kubernetes service account to a Google service account with the same Firestore, GCS and (optional) CSR roles as the Cloud Run runtime account.
- **Configuration:** set `GCP_PROJECT_ID`, `GCS_BUCKET`, `ENV_PREFIX` and the other variables from the table above as container environment variables. Never set `ALLOW_DEV_AUTH` on GKE.
- **Sign-in:** expose the service through a GKE Ingress or Gateway with IAP enabled on the backend service, and set `IAP_AUDIENCE` to `/projects/<num>/global/backendServices/<id>`.
- **Local cache:** mount an `emptyDir` (optionally `medium: Memory`) for `TMP_REPOS_DIR` and size `MAX_TMP_CACHE_MB` to fit it.
