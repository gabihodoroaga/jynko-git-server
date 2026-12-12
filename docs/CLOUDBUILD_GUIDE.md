# Cloud Build Guide for Non-CSR Repositories

This guide explains how to configure **Google Cloud Build** for repositories hosted natively on **jynko Git Server** (`jynko-git-server`) without a Cloud Source Repositories (CSR) mirror, behind **Direct Cloud Run IAP (Pattern A)**.

---

## 1. Prerequisites & Server Configuration

### 1.1 IAM Permissions

1. **Allow `jynko-git-server` (`RUNNER_SA`) to submit Cloud Build jobs and impersonate `BUILDER_SA`:**
   ```bash
   gcloud projects add-iam-policy-binding $PROJECT_ID \
     --member="serviceAccount:${RUNNER_SA}@${PROJECT_ID}.iam.gserviceaccount.com" \
     --role="roles/cloudbuild.builds.editor"

   gcloud iam service-accounts add-iam-policy-binding \
     "${BUILDER_SA}@${PROJECT_ID}.iam.gserviceaccount.com" \
     --member="serviceAccount:${RUNNER_SA}@${PROJECT_ID}.iam.gserviceaccount.com" \
     --role="roles/iam.serviceAccountUser"
   ```

2. **Allow Cloud Build (`BUILDER_SA`) to authenticate through Direct Cloud Run IAP (Pattern A):**
   ```bash
   gcloud beta iap web add-iam-policy-binding \
     --member="serviceAccount:${BUILDER_SA}@${PROJECT_ID}.iam.gserviceaccount.com" \
     --role="roles/iap.httpsResourceAccessor" \
     --resource-type=cloud-run \
     --service=${SERVICE_NAME} \
     --region=${REGION}
   ```

3. **Repository RBAC:**
   - **`internal` repositories:** `BUILDER_SA` automatically has `read` access.
   - **`private` repositories:** When you enable Cloud Build in **Settings**, `jynko-git-server` automatically grants `BUILDER_SA` the `read` collaborator role if it does not already have access.

### 1.2 Cloud Run Environment Variables

| Variable | Default | Description |
| :--- | :--- | :--- |
| `CLOUDBUILD_REGION` | `europe-west3` | Default Cloud Build region when not overridden per repository. |
| `CLOUDBUILD_SERVICE_ACCOUNT` | `""` | Default Cloud Build service account email (e.g. `jynko-git-build@<project>.iam.gserviceaccount.com`). |
| `CLOUDBUILD_BASE_URL` | `""` | Public Cloud Run URL of `jynko-git-server` (e.g. `https://jynko-git-server-prd-xxx.a.run.app`). |
| `CLOUDBUILD_IAP_AUDIENCE` | `CLOUDBUILD_BASE_URL` | OIDC token audience requested by Cloud Build's metadata server. For Pattern A, defaults to `CLOUDBUILD_BASE_URL`. |

```bash
export SERVICE_URL=$(gcloud run services describe $SERVICE_NAME --region=$REGION --format='value(status.url)')

gcloud run services update $SERVICE_NAME \
  --region=$REGION \
  --update-env-vars="CLOUDBUILD_REGION=${REGION},CLOUDBUILD_SERVICE_ACCOUNT=${BUILDER_SA}@${PROJECT_ID}.iam.gserviceaccount.com,CLOUDBUILD_BASE_URL=${SERVICE_URL}"
```

---

## 2. Repository Settings & Filtering

Configure Cloud Build per repository in **Settings → Cloud Build on push** (or `PUT /api/v1/repos/:owner/:repo/cloudbuild`):

| Setting | Field | Description |
| :--- | :--- | :--- |
| **Enable** | `cloudBuildEnabled` | Enables Cloud Build triggers on push and manual triggers. |
| **Region** | `cloudBuildRegion` | Cloud Build region (defaults to `CLOUDBUILD_REGION`). |
| **Config path** | `cloudBuildConfigPath` | Relative path to the build config in the repo (default `cloudbuild.yaml`). |
| **Branch regex** | `cloudBuildBranchRegex` | Optional RE2 regex matching `refs/heads/<branch>` (e.g. `^(main\|stg\|feat/.*)$`). |
| **Exclude branch regex** | `cloudBuildExcludeBranchRegex` | Optional RE2 regex to exclude matching branches (e.g. `^feat/wip-.*$`). |
| **Tag regex** | `cloudBuildTagRegex` | Optional RE2 regex matching `refs/tags/<tag>` (e.g. `^v[0-9]+\.[0-9]+\.[0-9]+$`). |
| **Included paths** | `cloudBuildIncludedPaths` | Optional glob list (e.g. `services/api/**`). If set, triggers only when at least one changed file matches. |
| **Ignored paths** | `cloudBuildIgnoredPaths` | Optional glob list (e.g. `docs/**`, `**/*.md`). Files matching these are ignored; if all changed files are ignored, the build is skipped. |
| **Service account** | `cloudBuildServiceAccount` | Optional per-repo service account email override. |

**Skip-CI commit convention:** Any commit whose message contains `[skip ci]` or `[ci skip]` (case-insensitive) is skipped automatically.

---

## 3. How `cloudbuild.yaml` Is Executed

On a matching push, `jynko-git-server`:
1. Reads `cloudbuildConfigPath` (default `cloudbuild.yaml`) **directly from the pushed commit** (`git show <NewSHA>:<configPath>`). If the file does not exist on that commit, the push is recorded as `skipped`.
2. **Prepends a `jynko-clone` step** (`gcr.io/cloud-builders/git`) that:
   - Fetches a 1-hour OIDC ID token for `BUILDER_SA` from `metadata.google.internal` with `audience=${_JYNKO_IAP_AUDIENCE}`.
   - Configures a host-scoped Git header (`http.${_JYNKO_BASE_URL}/.extraHeader`) so the token is never sent to external hosts.
   - Fetches and checks out `${_COMMIT_SHA}` into `/workspace`.
3. Defaults `options.logging` to `CLOUD_LOGGING_ONLY` when a custom `serviceAccount` is used without `logsBucket`.
4. Submits the build via `projects.locations.builds.create`.

You do **not** need to write a manual `git clone` step in your `cloudbuild.yaml` — subsequent steps run directly in `/workspace` at the pushed commit.

---

## 4. System-Injected & User-Defined Variable Substitutions

### 4.1 Variables Injected by `jynko-git-server`

`jynko-git-server` automatically populates the following substitutions (without overwriting keys you explicitly define under `substitutions:` in `cloudbuild.yaml`):

| Variable | Value | Notes |
| :--- | :--- | :--- |
| `_BRANCH_NAME` | Pushed branch name (or tag name on tag pushes) | e.g. `main`, `feat/login` |
| `_TAG_NAME` | Pushed tag name | Set only on `refs/tags/*` pushes |
| `_COMMIT_SHA` | Full 40-character commit SHA | |
| `_SHORT_SHA` | First 7 characters of `_COMMIT_SHA` | |
| `_REPO_NAME` | Repository name | e.g. `my-service` |
| `_REPO_ID` | Canonical repository ID | `<owner>__<repo>` |
| `_OWNER` | Repository owner/namespace | |
| `_PUSHER` | Email of the user who pushed | |
| `_JYNKO_BASE_URL` | `CLOUDBUILD_BASE_URL` | Used to scope Git auth header |
| `_JYNKO_GIT_URL` | Full Smart HTTP clone URL | `${_JYNKO_BASE_URL}/git/${_OWNER}/${_REPO_NAME}.git` |
| `_JYNKO_IAP_AUDIENCE` | `CLOUDBUILD_IAP_AUDIENCE` | Defaults to `_JYNKO_BASE_URL` |

### 4.2 Important Rules for `cloudbuild.yaml`

1. **Leading underscore `_` is required:** Because `jynko-git-server` submits builds via `builds.create` (rather than a Cloud Build CSR/GitHub Trigger), Cloud Build requires all substitution keys to begin with `_` (use `${_BRANCH_NAME}`, `${_COMMIT_SHA}`, `${_SHORT_SHA}`, `${_REPO_NAME}` — **not** `${BRANCH_NAME}`).
2. **Escape shell variables with `$$`:** Cloud Build treats every `$VAR` or `${VAR}` in `args` as a substitution variable. Regular bash/sh variables inside `sh -c` steps **must** be written as `$$VAR` or `$${VAR}`.

---

## 5. Passing Different Values for Different Branches

### Option A: Resolve by `${_BRANCH_NAME}` in Step 0 (Single `cloudbuild.yaml`)

Use an initial step that inspects `${_BRANCH_NAME}`, writes branch-specific values to `/workspace/.env.cloudbuild`, and sources that file in subsequent steps:

```yaml
substitutions:
  _SERVICE_NAME: 'my-app'

steps:
  - name: 'alpine:3.20'
    id: 'resolve-env'
    entrypoint: 'sh'
    args:
      - '-c'
      - |
        set -eu
        case "${_BRANCH_NAME}" in
          main)
            ENV_PREFIX="prd"
            ;;
          stg)
            ENV_PREFIX="stg"
            ;;
          *)
            ENV_PREFIX="dev"
            ;;
        esac
        cat > /workspace/.env.cloudbuild <<EOF
        ENV_PREFIX='$${ENV_PREFIX}'
        TARGET_SERVICE='${_SERVICE_NAME}-$${ENV_PREFIX}'
        EOF

  - name: 'gcr.io/google.com/cloudsdktool/cloud-sdk:slim'
    id: 'deploy'
    entrypoint: 'sh'
    args:
      - '-c'
      - |
        set -eu
        . /workspace/.env.cloudbuild
        echo "Deploying $${TARGET_SERVICE} ($${ENV_PREFIX}) at ${_SHORT_SHA}"
```

### Option B: Per-Branch `cloudbuild.yaml` or Per-Branch Env Files in Git (Already Supported)

Because `jynko-git-server` reads `cloudbuild.yaml` from the **exact pushed commit** (`git show <NewSHA>:<configPath>`), you can also manage per-branch values directly in Git:

- **Different `substitutions:` per branch:** Keep branch-specific defaults in `cloudbuild.yaml` on each long-lived branch (`dev`, `stg`, `main`).
- **Per-branch env files in Git:** Commit `config/dev.env`, `config/stg.env`, `config/main.env` and source `config/${_BRANCH_NAME}.env` in your build steps.

---

## 6. Build Status Feedback & PR Merge Gate

- **Status Tracking:** `jynko-git-server` persists every triggered build in `repositories/{repoId}/builds/{id}`, polls Cloud Build for status updates, refreshes non-terminal builds on demand (`GET /api/v1/repos/:owner/:repo/builds`), and optionally accepts `cloud-builds` Pub/Sub push notifications at `POST /api/v1/integrations/cloudbuild/pubsub`.
- **PR Merge Gate:** Enable **Require passing Cloud Build check** on any branch protection rule (**Settings → Branch protections**) to block PR merges until the latest build for the PR's head commit reaches `SUCCESS`.
