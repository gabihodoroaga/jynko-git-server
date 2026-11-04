# Architecture & Implementation Plan: Cloud-Native Git Server, PR Platform & MCP Server

This document defines the complete architecture and phased implementation plan for a serverless Git platform hosted on **Google Cloud Run**, backed by **Firebase Cloud Firestore** and **Google Cloud Storage (GCS)** (using **Approach A: `sosedoff/gitkit` + `/tmp` Packfile Sync without FUSE**), protected 100% at the edge by **Google Cloud Identity-Aware Proxy (IAP)**, featuring **per-repo RBAC**, **Protected Branches**, **`CODEOWNERS`**, **Pre-Receive Code Hooks & Webhooks**, **GCP Cloud Source Repositories (CSR) Migration & Write-Through Management**, a **Go Templates + HTMX + Tailwind Web UI**, and a **built-in Streamable HTTP MCP Server**.

---

## 1. End-to-End System Architecture

```mermaid
flowchart TD
    subgraph Clients["Clients & Actors"]
        Browser["Developer Browser\n(Web UI: Code, Compare, PRs, Settings)"]
        GitCLI["Git CLI (HTTPS + gcloud OIDC Helper)\n(git clone / pull / push)"]
        MCPClient["AI Agents (Claude / Cursor / Antigravity)\n(Streamable HTTP MCP + IAP OIDC Token)"]
        ExtHook["External CI / Pre-Receive Service\n(Cloud Run / Webhook Receiver)"]
    end

    subgraph GCPNetwork["Google Cloud Edge (100% IAP Protected)"]
        IAP["Google Cloud Identity-Aware Proxy (IAP)\n• Browser: Google Workspace Session\n• Git CLI & MCP: OIDC Bearer JWT\n• Attaches signed X-Goog-IAP-JWT-Assertion"]
    end

    subgraph CloudRun["Cloud Run Service (Single Go Binary + Native Git)"]
        Router["Go HTTP/2 Router (net/http)"]
        AuthMW["Unified IAP Auth & RBAC Middleware\n• Verifies X-Goog-IAP-JWT-Assertion\n• Extracts verified email (User or Service Account)\n• Enforces Repo RBAC (Admin / Write / Read)"]

        subgraph Modules["Core Application Modules"]
            UIHandler["Web UI Handler\n(Go html/template + HTMX + Tailwind\n+ Chroma Syntax Highlighting)"]
            GitHandler["Smart HTTP Git Handler (gitkit)\n(/git/{owner}/{repo}.git/*)"]
            PRService["PR, Diff, CODEOWNERS & Merge Engine\n(git diff / git merge-tree / git commit-tree)"]
            HookEngine["Hook & Webhook Engine\n• Pre-receive Policy & Sync HTTP Hooks\n• Post-receive Async HMAC Webhooks"]
            CSRService["CSR Importer & Mirror Engine\n• sourcerepo.googleapis.com Discovery\n• 1-Click Bare Import to GCS/Firestore\n• Write-Through Mirror to CSR"]
            MCPServer["Built-in MCP Server (/mcp)\n(Streamable HTTP Transport)"]
        end

        subgraph StorageEngine["Approach A: Non-FUSE Storage Engine"]
            SyncMgr["Packfile Sync & LRU Cache Manager"]
            TmpFS[("In-Memory /tmp/repos/{id}.git\n(tmpfs RAM Cache)")]
        end
    end

    subgraph Persistence["Same-Region Managed Storage & GCP Integration"]
        Firestore[("Firebase Cloud Firestore\n• Users\n• Repos, Collaborators & Settings\n• Atomic Refs & Write Leases\n• Branch Protections & Hooks\n• PRs, Reviews & Inline Comments")]
        GCS[("Google Cloud Storage (Single-Region)\n• Immutable .pack & .idx files\ngs://bucket/repos/{id}/packs/")]
        CSR[("GCP Cloud Source Repositories\nsource.developers.google.com\n(Import Source & Write-Through Target)")]
    end

    Browser -->|HTTPS Session| IAP
    GitCLI -->|HTTPS + Authorization: Bearer OIDC_JWT| IAP
    MCPClient -->|HTTPS + Authorization: Bearer OIDC_JWT| IAP
    IAP -->|Verified X-Goog-IAP-JWT-Assertion| Router

    Router --> AuthMW
    AuthMW --> UIHandler & GitHandler & MCPServer
    UIHandler --> PRService & SyncMgr & CSRService
    MCPServer --> PRService & SyncMgr & CSRService
    GitHandler --> HookEngine & SyncMgr
    HookEngine <-->|Sync Pre-Receive / Async Webhook| ExtHook

    PRService --> SyncMgr
    CSRService <--> SyncMgr
    CSRService <-->|Cloud Run SA OAuth2 Token| CSR
    SyncMgr <--> TmpFS
    SyncMgr <-->|ACID Transactions (Refs & Leases)| Firestore
    SyncMgr <-->|Streaming Go Storage SDK| GCS
    UIHandler & PRService & HookEngine & AuthMW <--> Firestore
```

---

## 2. Authentication & Per-Repo Authorization Design

### 2.1 Pure Google Cloud IAP Authentication Everywhere (1A)
Every route on the Cloud Run service (`/`, `/repos/*`, `/git/*`, and `/mcp`) sits behind **Google Cloud IAP**. Zero unauthenticated requests can ever reach the container, and zero static PAT secrets need to be stored or rotated.

1. **Unified Backend Verification (`internal/auth/iap.go`):**
   * For every request (Browser UI, `git` CLI, or `/mcp`), Google Cloud IAP validates the caller's identity at the edge and injects the signed `X-Goog-IAP-JWT-Assertion` HTTP header.
   * Our Go middleware verifies the JWT signature and audience (`/projects/{PROJECT_NUM}/global/backendServices/{SERVICE_ID}` or Cloud Run IAP audience) using `google.golang.org/api/idtoken`.
   * Extracts the verified `email` claim (e.g., `alice@company.com` for developers, or `ci-runner@project.iam.gserviceaccount.com` for headless CI/MCP service accounts).
2. **How Developers Authenticate `git clone / pull / push` Over HTTPS:**
   * Git 2.46+ supports `authtype=bearer` natively in credential helpers. Developers run a one-time `git config` command (shown in the Web UI's "Clone / CLI Setup" dialog) that uses `gcloud` to supply a 1-hour IAP OIDC identity token:
     ```bash
     git config --global credential.https://git.company.com.helper \
       '!f() { test "$1" = get && echo "authtype=bearer" && echo "credential=$(gcloud auth print-identity-token --audiences=YOUR_IAP_CLIENT_ID.apps.googleusercontent.com)"; }; f'
     ```
   * Standard `git clone https://git.company.com/git/owner/repo.git`, `git pull`, and `git push` then work seamlessly through IAP.
3. **How MCP Clients Authenticate (`/mcp`):**
   * MCP clients pass the IAP OIDC token in `Authorization: Bearer <OIDC_TOKEN>` (generated via `gcloud auth print-identity-token --audiences=YOUR_IAP_CLIENT_ID...` or a GCP Service Account key).

### 2.2 Per-Repository Authorization (RBAC)
* **Repository Creation:** Any authenticated IAP user can create repositories under their namespace (or shared project namespaces).
* **Visibility Modes:**
  * `private`: Only explicitly added collaborators can access the repository.
  * `internal`: Any authenticated IAP user in your Google Workspace domain automatically gets `read` access; write/admin actions still require explicit role assignment.
* **Roles (Assigned by Repo Owner/Admin via user or service-account email):**

| Action | `read` (Viewer) | `write` (Developer) | `admin` (Owner) |
| :--- | :---: | :---: | :---: |
| `git clone` / `git fetch`, Browse Code, Compare Branches | ✅ | ✅ | ✅ |
| View PRs, Post General & Inline Diff Comments | ✅ | ✅ | ✅ |
| `git push` (to non-protected branches), Open PRs | ❌ | ✅ | ✅ |
| Approve / Request Changes on PRs, Merge PRs | ❌ | ✅ | ✅ |
| Manage Collaborators, Branch Protections, Hooks, Merge Strategy, CSR Mirror | ❌ | ❌ | ✅ |

---

## 3. Storage Engine: Approach A (`gitkit` + `/tmp` LRU Pack Sync)

### 3.1 Repository Hydration (`HydrateRepo`)
Before any Git operation (`git-upload-pack`, `git-receive-pack`, `git diff`, `git ls-tree`, `git merge-tree`):
1. Read `repositories/{repoId}` from Firestore (`generation`, `packs[]`, `refs` map, `defaultBranch`).
2. Check local `/tmp/repos/{repoId}.git` state:
   * If local `generation == firestore.generation`, return immediately (**0 GCS calls**).
   * Otherwise, enforce the **LRU `/tmp` cache budget** (evicting oldest unused `/tmp/repos/*` folders if disk usage exceeds `MAX_TMP_CACHE_MB`).
   * Download any `.pack` and `.idx` in `packs[]` not yet present in `/tmp/repos/{repoId}.git/objects/pack/` concurrently via `storageClient.Bucket(b).Object(key).NewReader(ctx)`.
   * Atomically write `/tmp/repos/{repoId}.git/packed-refs` and `HEAD` from Firestore's `refs` map.

### 3.2 Atomic Push & Compaction (`FlushRepo`)
When `git-receive-pack` or a PR Merge writes new objects in `/tmp`:
1. Acquire a short-lived **Firestore write lease** (`lockExpiresAt = now + 30s`) on `repositories/{repoId}`.
2. If total pack count $< 10$:
   * Pack only newly unpacked loose objects into an incremental `pack-<sha>.pack` + `.idx` (`git repack -d`), and upload those **2 files** to GCS.
3. If total pack count $\ge 10$ (Compaction):
   * Run `git repack -ad` in `/tmp` to consolidate all packs into a single `pack-<consolidated>.pack` + `.idx`, upload to GCS, and delete superseded packfiles after the Firestore transaction commits.
4. Commit a **Firestore Transaction** updating `refs`, `packs[]`, incrementing `generation`, and clearing `lockExpiresAt`.
5. If `csrWriteThroughMirror == true` on the repository, trigger `MirrorToCSR` to push the updated refs to Cloud Source Repositories.

---

## 4. Firestore Database Schema

```mermaid
erDiagram
    REPOSITORIES ||--o{ COLLABORATORS : "grants access"
    REPOSITORIES ||--o{ REFS : "tracks"
    REPOSITORIES ||--o{ BRANCH_PROTECTIONS : "enforces"
    REPOSITORIES ||--o{ HOOKS_CONFIG : "configures"
    REPOSITORIES ||--o{ WEBHOOKS : "triggers"
    REPOSITORIES ||--o{ PULL_REQUESTS : "contains"
    PULL_REQUESTS ||--o{ PR_REVIEWS : "has"
    PULL_REQUESTS ||--o{ PR_COMMENTS : "has"

    REPOSITORIES {
        string id PK "owner__repo"
        string ownerEmail
        string name
        string description
        string visibility "private | internal"
        string defaultBranch "refs/heads/main"
        int generation
        string[] packs "GCS packfile names"
        bool allowMergeCommit "Project setting"
        bool allowSquashMerge "Project setting"
        string defaultMergeStrategy "merge | squash"
        bool autoDeleteSourceBranch "Project setting"
        string csrProject "Optional linked GCP project ID"
        string csrRepoName "Optional linked CSR repo name"
        bool csrWriteThroughMirror "Push updates to CSR on FlushRepo"
        timestamp csrLastSyncedAt "Last CSR sync timestamp"
        string csrLastSyncStatus "success | error message"
        timestamp lockExpiresAt
    }

    COLLABORATORS {
        string email PK
        string role "admin | write | read"
        timestamp addedAt
    }

    REFS {
        string refKey PK "e.g. refs__heads__main"
        string refName "refs/heads/main"
        string sha "40-char commit hash"
        string updatedByEmail
        timestamp updatedAt
    }

    BRANCH_PROTECTIONS {
        string id PK
        string pattern "e.g. main or release/*"
        bool blockDirectPush
        bool blockForcePush
        bool blockDeletion
        int requiredApprovals
        bool requireCodeOwners
        bool dismissStaleReviews
    }

    HOOKS_CONFIG {
        string commitMsgRegex "Optional regex"
        int maxFileSizeBytes "e.g. 10485760 (10MB)"
        string branchNameRegex "Optional regex"
        bool enableSecretScan
        string syncPreReceiveUrl "Optional external HTTP hook URL"
        string syncPreReceiveSecret "HMAC secret"
    }

    WEBHOOKS {
        string id PK
        string targetUrl
        string secret "HMAC-SHA256 secret"
        string[] events "push, pr.opened, pr.merged..."
        bool active
    }

    PULL_REQUESTS {
        int number PK "1, 2, 3..."
        string title
        string description
        string authorEmail
        string sourceBranch "refs/heads/feat-x"
        string targetBranch "refs/heads/main"
        string headSha
        string baseSha "merge-base SHA"
        string status "open | merged | closed"
        bool hasConflicts
        int approvalCount
        string[] requiredCodeOwnerGroups "Matched CODEOWNERS rules"
        string mergedByEmail
        string mergeCommitSha
        timestamp createdAt
    }

    PR_REVIEWS {
        string reviewerEmail PK
        string state "APPROVED | CHANGES_REQUESTED | COMMENTED"
        string commitSha "headSha at time of review"
        string body
        timestamp updatedAt
    }

    PR_COMMENTS {
        string id PK
        string authorEmail
        string body
        string commitSha "Optional: for inline diff comment"
        string filePath "Optional: e.g. internal/server.go"
        int line "Optional: line number"
        string side "LEFT | RIGHT"
        timestamp createdAt
    }
```

---

## 5. Git Governance: Protected Branches, `CODEOWNERS`, Code Hooks & Webhooks

### 5.1 Pre-Receive Hook Pipeline (`internal/governance/prereceive.go`)
When a user runs `git push`, `git-receive-pack` invokes our internal hook handler before updating any refs. It runs a strict, ordered validation pipeline for each `<oldSha> <newSha> <refName>`:

```mermaid
flowchart LR
    Push["git push\n(pre-receive)"] --> BranchCheck["1. Protected Branch Check\n(Direct push / Force-push / Deletion)"]
    BranchCheck --> PolicyCheck["2. Built-in Policy Hooks\n(Branch regex, Commit msg regex,\nMax file size, Secret scan)"]
    PolicyCheck --> SyncHTTP["3. Sync HTTP Pre-Receive Hook\n(POST signed payload to external URL)"]
    SyncHTTP --> Accept["Allow Push & Flush to GCS/Firestore"]
```

1. **Protected Branch Enforcement:**
   * Matches `<refName>` against `branch_protections` patterns (`path.Match` / glob).
   * Rejects deletion (`newSha == 0000...` when `blockDeletion == true`).
   * Rejects non-fast-forward force pushes (`git merge-base --is-ancestor <oldSha> <newSha>` exits non-zero when `blockForcePush == true`).
   * Rejects direct pushes from CLI (`blockDirectPush == true`), printing:
     `remote: [REJECTED] Branch 'main' is protected. Please push to a feature branch and open a Pull Request.`
2. **Built-in Policy Code Hooks:**
   * **Branch Naming Regex:** Validates `<refName>` against `branchNameRegex`.
   * **Commit Message Regex:** Inspects all new commits (`git rev-list <oldSha>..<newSha>`) and validates each commit subject against `commitMsgRegex`.
   * **Max File Size Limit:** Runs `git rev-list --objects <oldSha>..<newSha> | git cat-file --batch-check='%(objecttype) %(objectsize) %(rest)'` and rejects any `blob` exceeding `maxFileSizeBytes`.
   * **Secret Scanning:** Scans added lines (`git diff <oldSha>..<newSha>`) against high-confidence patterns (private keys `-----BEGIN * PRIVATE KEY-----`, GCP service account keys, AWS `AKIA*` tokens).
3. **Synchronous HTTP Pre-Receive Hook:**
   * If `syncPreReceiveUrl` is configured on the repo, sends a `POST` request (5-second timeout) signed with `X-GitServer-Signature-256` containing `{ repo, pusher, updates: [{ref, oldSha, newSha}], commits: [...] }`.
   * If the endpoint returns non-200 or `{"allowed": false, "message": "..."}`, aborts the push and displays `message` to the user.

### 5.2 `CODEOWNERS` Parser & Evaluator (`internal/governance/codeowners.go`)
* **File Resolution:** Reads `CODEOWNERS` or `.github/CODEOWNERS` from the target branch's tree (`git show refs/heads/<target>:CODEOWNERS`).
* **Syntax Support:** Standard gitignore/CODEOWNERS patterns (e.g., `* alice@company.com`, `/internal/auth/** sec-lead@company.com cto@company.com`).
* **Evaluation on PRs:**
  1. Lists all files changed in the PR (`git diff --name-only <baseSha>...<headSha>`).
  2. For each changed file, finds the **last matching rule** in `CODEOWNERS`.
  3. Collects the distinct set of matched owner groups (`requiredCodeOwnerGroups`).
  4. If the target branch protection has `requireCodeOwners == true`, the PR merge button remains locked until **every matched rule has at least one listed owner email with `state == "APPROVED"`** on the latest `headSha`.

### 5.3 Asynchronous Webhooks (`internal/governance/webhooks.go`)
* Triggered asynchronously on `push`, `pull_request.opened`, `pull_request.updated`, `pull_request.reviewed`, `pull_request.merged`, and `pull_request.closed`.
* Signs the JSON body with `HMAC-SHA256(secret, body)` in `X-GitServer-Signature-256` and records delivery status/response codes in Firestore for inspection in the Repo Settings UI.

---

## 6. Pull Request & Bare-Repo Merge Engine

### 6.1 Conflict Detection & Merge Execution Without a Working Tree
Because our repositories in `/tmp` are **bare**, we use Git's native `merge-tree` and `commit-tree` plumbing commands:

1. **Conflict Check & Tree Computation:**
   ```sh
   git merge-tree --write-tree <targetSha> <sourceSha>
   ```
   * **Exit code `0`**: Outputs the 40-char `mergedTreeSha` on line 1.
   * **Exit code `1` (Conflict)**: Outputs the conflicting file paths and informational conflict messages; we mark `hasConflicts = true` on the PR.
2. **Configurable Merge Strategies (Per-Project Settings):**
   * **Strategy 1: Merge Commit (`--no-ff`)**:
     ```sh
     git commit-tree <mergedTreeSha> -p <targetSha> -p <sourceSha> -m "Merge pull request #12 from feat-x"
     ```
   * **Strategy 2: Squash and Merge**:
     ```sh
     # Creates a single parent commit on targetSha containing the full merged tree
     git commit-tree <mergedTreeSha> -p <targetSha> -m "Feat: add login (#12)\n\n* commit 1...\n* commit 2..."
     ```
3. **Auto-Delete Source Branch:**
   * If enabled in project settings (or checked by the user during merge), the same Firestore transaction that advances `refs/heads/<target>` to `<newMergeCommitSha>` also deletes `refs/heads/<source>` from Firestore and `/tmp`.

---

## 7. Cloud Source Repositories (CSR) Migration & Write-Through Management (`internal/csr/`)

### 7.1 CSR Discovery & 1-Click Bare Import (`internal/csr/importer.go`)
Allows migrating any repository from Google Cloud Source Repositories (`source.developers.google.com`) into `git-cloud-server`'s GCS + Firestore storage engine in seconds using the Cloud Run Service Account's Application Default Credentials (no static keys required):

```mermaid
flowchart LR
    Discover["1. Discover CSR Repos\nGET sourcerepo.googleapis.com/v1\n/projects/{p}/repos"] --> Clone
    Clone["2. Bare Mirror Clone to /tmp\ngit -c http.extraHeader='Authorization: Bearer <SA_TOKEN>'\nclone --mirror https://source.developers.google.com/p/{p}/r/{r}"] --> Repack
    Repack["3. Consolidate Pack\ngit repack -ad\n(single .pack + .idx)"] --> Upload
    Upload["4. Upload to GCS\ngs://bucket/repos/{id}/packs/"] --> Commit
    Commit["5. Register in Firestore\nWrite repo metadata + all\nrefs/heads/* & refs/tags/*"]
```

### 7.2 Pattern A: Governance Gateway + Write-Through Mirror to CSR (`internal/csr/mirror.go`)
When a repository has `csrWriteThroughMirror == true` (either enabled during CSR import or configured in Repo Settings):
1. **Enforce Governance in `git-cloud-server`:** Human developers are given `roles/source.reader` on CSR, while `git-cloud-server`'s Cloud Run Service Account holds `roles/source.writer`. All developer pushes, Pull Requests, `CODEOWNERS` reviews, and merges happen through `git-cloud-server`.
2. **Automatic Write-Through on Push & Merge:** Whenever `FlushRepo` commits new refs to GCS + Firestore (from a branch push, PR merge, or branch deletion), `MirrorToCSR` uses the Cloud Run Service Account's OAuth2 token to run `git push --mirror https://source.developers.google.com/p/{csrProject}/r/{csrRepoName}` from the hydrated `/tmp` bare repo.
3. **Seamless Decommissioning:** Existing **Cloud Build** triggers watching CSR continue firing without changes during the transition. Once CI triggers are pointed to `git-cloud-server` webhooks, the repo admin simply turns off `csrWriteThroughMirror` in Repo Settings to complete the migration.

---

## 8. Frontend UI: Server-Rendered Go Templates + HTMX + Tailwind CSS

All HTML templates and static assets are compiled into the Go binary via `embed.FS`. Interactivity uses **HTMX** partial swaps for snappy, SPA-like responsiveness without a JavaScript build pipeline.

### Key Views & Routes

1. **Dashboard, Repo Creation & CSR Importer (`/`, `/repos/new`, `/repos/import/csr`)**
   * Lists user's repositories and `internal` company repositories (with a `CSR Mirror` badge if linked to Cloud Source Repositories).
   * **Import from Cloud Source Repositories (`/repos/import/csr`):** Enter a GCP Project ID to list all CSR repositories via `sourcerepo.googleapis.com`, select one or multiple repos to import into GCS + Firestore, and optionally enable **Write-Through Mirror to CSR**.
   * **CLI & MCP Setup Modal:** Displays the one-line `gcloud` OIDC Bearer credential helper command for `git` CLI and `/mcp`.
2. **Code Browser (`/repos/{owner}/{repo}/tree/{ref}/*path` & `/blob/{ref}/*path`)**
   * Branch & tag selector dropdown (`hx-get` swaps the file tree).
   * Directory listing (`git ls-tree -l <ref>:<path>`) with latest commit info per directory/file.
   * File content viewer with server-side syntax highlighting via [`alecthomas/chroma`](https://github.com/alecthomas/chroma) and line-number anchors (`#L10`).
   * Automatic `README.md` rendering below the file tree via [`yuin/goldmark`](https://github.com/yuin/goldmark).
3. **Branch Compare (`/repos/{owner}/{repo}/compare/{base}...{head}`)**
   * Interactive dropdowns to pick `base` and `head` branches (`hx-get` updates comparison view).
   * Shows commit log (`git log <base>..<head>`), changed files summary (`git diff --stat`), full syntax-highlighted diffs, and a **"Create Pull Request"** form.
4. **Pull Request View (`/repos/{owner}/{repo}/pulls/{number}`)**
   * **Header:** Status badge (`Open` / `Merged` / `Closed`), `sourceBranch -> targetBranch`, author, and commit SHAs.
   * **Tab 1 — Conversation & Merge Box:**
     * Timeline of general comments and review submissions.
     * **Approval & Readiness Checklist:** Shows live status of:
       * `[✓] No merge conflicts`
       * `[✓] 2 of 2 required approvals`
       * `[✓] CODEOWNERS approved (@sec-lead for /internal/auth/*)`
     * **Merge Action Box:** Dropdown to choose allowed strategy (`Merge commit` vs. `Squash and merge`) + checkbox for `Delete source branch` (pre-filled from project defaults).
   * **Tab 2 — Files Changed & Inline Diff Comments:**
     * Renders hunks and lines parsed from `git diff <baseSha>...<headSha>`.
     * Every diff row has a `+` button (`hx-get="/repos/.../pulls/{num}/comment-form?file=...&line=...&side=..."`) that injects an inline comment box right below the code line and submits via `hx-post` to render the comment thread inline.
5. **Repository Settings (`/repos/{owner}/{repo}/settings`)**
   * **Collaborators:** Add/remove user emails with `read` / `write` / `admin` roles; toggle `private` vs. `internal` visibility.
   * **Merge Options:** Checkboxes for enabling Merge Commit, Squash Merge, default merge strategy, and default source branch deletion.
   * **Protected Branches:** Add/edit branch pattern rules (`main`, `release/*`), required approvals, and `CODEOWNERS` enforcement.
   * **Code Hooks & Webhooks:** Configure commit regex, max blob size, secret scanning, synchronous pre-receive URL, and async webhooks.
   * **Cloud Source Repositories (CSR) Sync:** View linked CSR project/repo, last sync status, manual **"Sync to CSR Now"** button, and toggle to enable/disable **Write-Through Mirror** (or disconnect CSR once migration is complete).

---

## 9. Built-in MCP Server (`/mcp` — Streamable HTTP)

Mounted directly on the Go server at `/mcp` using [`github.com/mark3labs/mcp-go`](https://github.com/mark3labs/mcp-go) (`server.NewStreamableHTTPServer`), respecting the exact same Google Cloud IAP authentication and per-repo RBAC permissions as the Web UI.

### Exposed MCP Tools

| Category | Tool Name | Parameters | Description |
| :--- | :--- | :--- | :--- |
| **Repos & Code** | `list_repositories` | `visibility?` | List repositories accessible to the authenticated user/agent. |
| | `list_branches` | `owner, repo` | List branches and their current commit SHAs. |
| | `list_files` | `owner, repo, ref, path?` | List files and directories at a given branch/commit and path. |
| | `read_file` | `owner, repo, ref, path` | Read raw file contents from a branch or commit SHA. |
| | `compare_branches` | `owner, repo, base, head` | Return commit list and unified diff between two branches. |
| **CSR Migration** | `list_csr_repositories` | `gcp_project` | Discover existing repositories in GCP Cloud Source Repositories for a project. |
| | `import_csr_repository` | `gcp_project, csr_repo_name, owner?, visibility?, enable_write_through_mirror?` | Import a CSR repository into GCS + Firestore and optionally enable write-through mirroring. |
| **Pull Requests** | `list_pull_requests` | `owner, repo, status?` | List open, merged, or closed pull requests. |
| | `get_pull_request` | `owner, repo, number` | Get PR details, approval status, CODEOWNERS status, comments, and conflict check. |
| | `get_pull_request_diff` | `owner, repo, number` | Get the unified diff and changed file list for a PR. |
| | `create_pull_request` | `owner, repo, title, body, source_branch, target_branch` | Create a new PR between two branches. |
| | `comment_on_pull_request` | `owner, repo, number, body, file_path?, line?, side?` | Post a general PR comment or an inline diff comment on a specific file and line. |
| | `review_pull_request` | `owner, repo, number, state, body?` | Submit a formal review (`APPROVED`, `CHANGES_REQUESTED`, `COMMENTED`). |
| | `merge_pull_request` | `owner, repo, number, strategy?, delete_source_branch?` | Merge an approved PR using `merge` or `squash` strategy. |

---

## 10. Proposed Project Directory Structure

```text
git-cloud-server/
├── cmd/
│   └── server/
│       └── main.go                 # Entrypoint: serves HTTP/2 + internal pre-receive hook CLI mode
├── internal/
│   ├── auth/
│   │   ├── iap.go                  # Google Cloud IAP JWT validator (+ local dev fallback)
│   │   └── rbac.go                 # Per-repo role middleware (admin / write / read)
│   ├── config/
│   │   └── config.go               # Env config (GCP project, GCS bucket, cache budget, IAP audience)
│   ├── store/
│   │   ├── firestore.go            # Firestore repositories, refs CAS, PRs, reviews, hooks
│   │   └── gcs_sync.go             # Approach A: HydrateRepo, FlushRepo, repack & /tmp LRU eviction
│   ├── csr/
│   │   ├── importer.go             # sourcerepo.googleapis.com discovery & bare clone -> GCS/Firestore import
│   │   └── mirror.go               # Pattern A: Write-through mirror push to CSR using Cloud Run SA token
│   ├── gitserver/
│   │   ├── http.go                 # gitkit Smart HTTP wrapper (/git/{owner}/{repo}.git/*)
│   │   └── ops.go                  # Plumbing helpers: ls-tree, cat-file, log, diff, merge-tree, commit-tree
│   ├── governance/
│   │   ├── protection.go           # Protected branch matcher & rule evaluator
│   │   ├── codeowners.go           # CODEOWNERS parser & PR approval evaluator
│   │   ├── prereceive.go           # Built-in policy hooks (regex, size, secrets) + Sync HTTP callout
│   │   └── webhooks.go             # Async HMAC-SHA256 webhook dispatcher
│   ├── pr/
│   │   ├── service.go              # PR lifecycle: create, sync on push, diff parser, review, merge
│   │   └── diff.go                 # Unified diff parser into structured File/Hunk/Line structs
│   ├── mcp/
│   │   └── server.go               # Streamable HTTP MCP server (/mcp) & tool handlers
│   └── web/
│       ├── handlers.go             # Go html/template + HTMX route handlers
│       └── templates/              # Embedded HTML templates (layout, repo tree/blob, compare, PRs, CSR import, settings)
├── Dockerfile                      # Multi-stage build (golang:1.23-alpine -> alpine:3.20 + git)
└── go.mod
```

---

## 11. Phased Implementation Plan

1. **Phase 1: Core Storage & Firestore Store (`internal/store` & `internal/gitserver/ops.go`)**
   * Implement Firestore data models and transactions (`Repos`, `Refs`, `Collaborators`, `BranchProtections`, `HooksConfig`, `Webhooks`, `PullRequests`).
   * Implement `gcs_sync.go` (`HydrateRepo`, `FlushRepo`, incremental pack upload, `>=10` pack compaction, and `/tmp` LRU cache manager).
   * Implement Git plumbing wrapper (`ops.go`) for `ls-tree`, `show`, `log`, `diff`, `merge-tree --write-tree`, and `commit-tree`.
2. **Phase 2: IAP Auth, RBAC & Smart HTTP Git Transport (`internal/auth` & `internal/gitserver/http.go`)**
   * Implement Google Cloud IAP JWT verification (`X-Goog-IAP-JWT-Assertion`) + per-repo RBAC check (`admin` / `write` / `read` and `private` / `internal` visibility).
   * Wire `sosedoff/gitkit` with `HydrateRepo` (before request) and `FlushRepo` (after `git-receive-pack`).
3. **Phase 3: Cloud Source Repositories Importer & Write-Through Mirror (`internal/csr`)**
   * Implement `importer.go` to list CSR repositories via `sourcerepo.googleapis.com/v1` and import bare repos into GCS + Firestore.
   * Implement `mirror.go` to push ref updates to CSR using the Cloud Run Service Account OAuth2 token when `csrWriteThroughMirror` is enabled.
4. **Phase 4: Governance Engine (`internal/governance`)**
   * Implement `pre-receive` hook callback mode in `main.go` enforcing Protected Branches, built-in policy hooks (commit message regex, max blob size, branch regex, secret scan), and synchronous HTTP pre-receive callouts.
   * Implement `CODEOWNERS` parser and async HMAC-SHA256 webhook dispatcher.
5. **Phase 5: Pull Request & Merge Service (`internal/pr`)**
   * Implement PR creation, automatic `headSha`/`baseSha` recalculation on push, unified diff parser, inline & general comments, review state computation (including `CODEOWNERS`), and configurable Merge (`--no-ff` vs. `squash` + optional branch deletion).
6. **Phase 6: Built-in Streamable HTTP MCP Server (`internal/mcp`)**
   * Register the 14 repo, CSR migration, branch compare, and PR tools on `/mcp` backed by `internal/pr`, `internal/csr`, and `internal/gitserver`.
7. **Phase 7: Server-Rendered Web UI (`internal/web`) & Cloud Run Packaging (`Dockerfile`)**
   * Build the Go `html/template` + HTMX + Tailwind views (Dashboard, CSR 1-Click Importer, Code Browser with Chroma syntax highlighting, Branch Compare, PR Conversation & Inline Diff Reviewer, Repo Settings).
   * Add `Dockerfile` and Cloud Run deployment configuration.
