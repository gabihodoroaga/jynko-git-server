# Repository Guide for AI Agents (`jynko-git-server`)

`jynko-git-server` is a cloud-native Git server, Pull Request & Code Review platform, Cloud Source Repositories (CSR) migration/write-through mirror hub, and Streamable HTTP MCP server built for Google Cloud Run, GCS, and Cloud Firestore.

---

## 1. Repository Layout

- `cmd/server/` — Main Go HTTP server entrypoint (Gin REST API `/api/v1/*`, Smart HTTP Git `/git/<owner>/<repo>.git`, MCP `/mcp`, SPA static serving).
- `cmd/jynko/` — `jynko` CLI and `git-remote-jynko` IAP credential helper.
- `cmd/migrate-collection/` — Recursive Firestore collection migration tool.
- `internal/` — Go backend packages:
  - `api`, `auth`, `config`, `csr`, `desktopauth`, `gitserver`, `governance`, `logging`, `mcp`, `pr`, `store`, `version`.
- `web/` — Angular 19 frontend (Standalone Components + Signals + Tailwind Play CDN + custom CSS primitives).
- `DESIGN.md` — **Authoritative UI & Design System specification (`Jynko Editorial Swiss — Direction C`).**
- `docs/GCP_DEPLOYMENT_AND_IAP_GUIDE.md` — Cloud Run, GCS, Firestore, IAP, and OAuth setup guide.
- `ARCHITECTURE_PLAN.md` — System architecture and data-model reference.

---

## 2. Frontend & UI Changes — Read `DESIGN.md` First

**Whenever a task creates, modifies, styles, or reviews anything under `web/`** (components, templates, `web/src/styles.css`, `web/src/index.html`, PWA manifests/`sw.js`, icons, or layout tests), **you MUST read [`DESIGN.md`](./DESIGN.md) first and follow it strictly.**

Key non-negotiable UI rules:
- Use **Editorial Swiss (`Direction C`)** tokens (`--bg`, `--ink-1..3`, `--line`, `--line-soft`, `--accent: #3B5BDB`, `--ok-*`, `--warn-*`, `--err-*`, `--merged-*`) and unlayered `.e-*` primitives in `web/src/styles.css`.
- Use `<app-yoko-icon>` (`web/src/app/shared/ui/yoko-icon.component.ts`, `size=16`, `strokeWidth=2`, `text-ink-2` at rest) — **zero OS emojis** in UI templates.
- **Zero drop shadows** (`box-shadow: none`, no `shadow-*` classes) and **Sentence case** everywhere.
- Preserve the edge-to-edge 2-bar layout rhythm, shared `px-3 sm:px-6 lg:px-8` gutter, and all `web/src/app/app-layout.test.mts` invariants.

---

## 3. Build, Test & Local Development Commands

### Frontend (`web/`)
```bash
# Run layout + unit tests (must pass with 0 failures)
npm --prefix web test

# Production build check (must succeed with 0 warnings/errors)
npm --prefix web run build

# Live-reload dev server on :4204 (proxies /api, /git, /mcp, /downloads, /healthz to :8084)
npm --prefix web start
```

### Backend (Go)
```bash
# Run Go tests and vet
go test ./...
go vet ./...

# Run local server (file-backed store in /tmp/git-cloud-gcs, dev auth enabled)
ALLOW_DEV_AUTH=true DEV_USER_EMAIL=admin@company.com go run ./cmd/server
```

---

## 4. Git & Operational Guardrails

- **Conventional Commits:** Pre-receive hooks may validate commit messages (`^(feat|fix|chore|docs|refactor|test|ci)(\([^)]+\))?: ...`). Always use Conventional Commits.
- **Dev auth boundary:** `ALLOW_DEV_AUTH` is strictly for local development and is rejected when `K_SERVICE` is set on Cloud Run.
- **Deployment / IAP:** Consult [`docs/GCP_DEPLOYMENT_AND_IAP_GUIDE.md`](./docs/GCP_DEPLOYMENT_AND_IAP_GUIDE.md) before modifying `cloudbuild.yaml`, `Dockerfile`, `scripts/deploy-cloudrun.sh`, or IAP/OIDC auth settings.
