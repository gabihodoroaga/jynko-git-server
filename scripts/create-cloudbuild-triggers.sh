#!/usr/bin/env bash
set -euo pipefail

# Create Google Cloud Build triggers for the 3 jynko-git-server environments (prd, stg, dev).
# Feature branches intentionally have NO Cloud Build trigger.
#
# Branch -> Trigger -> Cloud Run Service Mapping:
#   - ^main$ -> trigger `jynko-git-server-prd` -> Cloud Run `jynko-git-server-prd` (PR merges only)
#   - ^stg$  -> trigger `jynko-git-server-stg` -> Cloud Run `jynko-git-server-stg` (end-of-cycle validation)
#   - ^dev$  -> trigger `jynko-git-server-dev` -> Cloud Run `jynko-git-server-dev` (feature integration & testing)
#
# Usage:
#   ./scripts/create-cloudbuild-triggers.sh [gcp_project_id] [gcs_bucket_prd] [gcs_bucket_stg] [gcs_bucket_dev]
#
# Optional environment variables:
#   GCP_PROJECT_ID           GCP Project ID (falls back to `gcloud config get-value project` if omitted)
#   REGION                   Cloud Run target region (default: europe-west3)
#   TRIGGER_REGION           Cloud Build trigger region (default: $REGION; set "global" for global triggers)
#   TRIGGER_SOURCE           Repository source: "csr" (Cloud Source Repositories, default) or "github"
#   CSR_REPO                 Cloud Source Repository name when TRIGGER_SOURCE=csr (default: jynko-git-server)
#   GITHUB_OWNER             GitHub owner/org when TRIGGER_SOURCE=github (default: gabihodoroaga)
#   GITHUB_REPO              GitHub repo name when TRIGGER_SOURCE=github (default: jynko-git-server)
#   SERVICE_NAME             Base service/trigger prefix (default: jynko-git-server)
#   SERVICE_ACCOUNT          Runtime Cloud Run service account short name (default: jynko-git-runner)
#   BUILDER_SA               Cloud Build trigger service account short name or full email (optional; auto-detected if jynko-git-build exists)
#   PROJECT_PREFIX           Firestore collection project prefix (default: jg)
#   FIRESTORE_DATABASE       Cloud Firestore database ID (default: (default))
#   GCS_BUCKET_PRD           GCS packfile bucket for prd (default: <project_id>-jynko-git-packs-prd)
#   GCS_BUCKET_STG           GCS packfile bucket for stg (default: <project_id>-jynko-git-packs-stg)
#   GCS_BUCKET_DEV           GCS packfile bucket for dev (default: <project_id>-jynko-git-packs-dev)
#   IAP_AUDIENCE_PRD         Optional explicit IAP audience override for prd
#   IAP_AUDIENCE_STG         Optional explicit IAP audience override for stg
#   IAP_AUDIENCE_DEV         Optional explicit IAP audience override for dev
#   DESKTOP_CLIENT_ID        Desktop OAuth 2.0 Client ID embedded into `jynko` CLI downloads
#   DESKTOP_CLIENT_SECRET    Desktop OAuth 2.0 Client Secret embedded into `jynko` CLI downloads
#   ALLOWED_OIDC_AUDIENCES   Comma-separated OIDC audiences accepted by Bearer auth (defaults to DESKTOP_CLIENT_ID)
#   LOG_LEVEL                Default log level across environments (default: INFO; overridable via LOG_LEVEL_PRD/STG/DEV)
#   ENABLE_CLOUD_TRACE_PRD   Enable Cloud Trace export in prd (default: true)
#   ENABLE_CLOUD_TRACE_STG   Enable Cloud Trace export in stg (default: false)
#   ENABLE_CLOUD_TRACE_DEV   Enable Cloud Trace export in dev (default: false)
#   REPLACE_EXISTING         Set to "true" to delete and recreate existing triggers of the same name (default: false)
#   DRY_RUN                  Set to "true" to print trigger configurations without calling gcloud (default: false)

if [[ "${1:-}" == "-h" || "${1:-}" == "--help" ]]; then
  sed -n '3,38p' "$0" | sed 's/^# \{0,1\}//'
  exit 0
fi

DRY_RUN="${DRY_RUN:-false}"
REPLACE_EXISTING="${REPLACE_EXISTING:-false}"

GCP_PROJECT_ID="${1:-${GCP_PROJECT_ID:-}}"
if [[ -z "${GCP_PROJECT_ID}" && "${DRY_RUN}" != "true" ]]; then
  GCP_PROJECT_ID="$(gcloud config get-value project 2>/dev/null || true)"
fi
if [[ -z "${GCP_PROJECT_ID}" ]]; then
  echo "Usage: $0 <gcp_project_id> [gcs_bucket_prd] [gcs_bucket_stg] [gcs_bucket_dev]" >&2
  exit 1
fi

REGION="${REGION:-europe-west3}"
TRIGGER_REGION="${TRIGGER_REGION:-${REGION}}"
TRIGGER_SOURCE="${TRIGGER_SOURCE:-csr}"
CSR_REPO="${CSR_REPO:-jynko-git-server}"
GITHUB_OWNER="${GITHUB_OWNER:-gabihodoroaga}"
GITHUB_REPO="${GITHUB_REPO:-jynko-git-server}"

SERVICE_NAME="${SERVICE_NAME:-jynko-git-server}"
SERVICE_ACCOUNT="${SERVICE_ACCOUNT:-jynko-git-runner}"
PROJECT_PREFIX="${PROJECT_PREFIX:-jg}"
FIRESTORE_DATABASE="${FIRESTORE_DATABASE:-(default)}"

GCS_BUCKET_PRD="${2:-${GCS_BUCKET_PRD:-${GCP_PROJECT_ID}-jynko-git-packs-prd}}"
GCS_BUCKET_STG="${3:-${GCS_BUCKET_STG:-${GCP_PROJECT_ID}-jynko-git-packs-stg}}"
GCS_BUCKET_DEV="${4:-${GCS_BUCKET_DEV:-${GCP_PROJECT_ID}-jynko-git-packs-dev}}"

# Strip any accidental gs:// prefix or trailing slashes
for var_name in GCS_BUCKET_PRD GCS_BUCKET_STG GCS_BUCKET_DEV; do
  val="${!var_name}"
  val="${val#gs://}"
  val="${val%/}"
  printf -v "${var_name}" '%s' "${val}"
done

IAP_AUDIENCE_PRD="${IAP_AUDIENCE_PRD:-}"
IAP_AUDIENCE_STG="${IAP_AUDIENCE_STG:-}"
IAP_AUDIENCE_DEV="${IAP_AUDIENCE_DEV:-}"

DESKTOP_CLIENT_ID="${DESKTOP_CLIENT_ID:-}"
DESKTOP_CLIENT_SECRET="${DESKTOP_CLIENT_SECRET:-}"
ALLOWED_OIDC_AUDIENCES="${ALLOWED_OIDC_AUDIENCES:-${DESKTOP_CLIENT_ID}}"

LOG_LEVEL="${LOG_LEVEL:-INFO}"
LOG_LEVEL_PRD="${LOG_LEVEL_PRD:-${LOG_LEVEL}}"
LOG_LEVEL_STG="${LOG_LEVEL_STG:-${LOG_LEVEL}}"
LOG_LEVEL_DEV="${LOG_LEVEL_DEV:-${LOG_LEVEL}}"

ENABLE_CLOUD_TRACE_PRD="${ENABLE_CLOUD_TRACE_PRD:-true}"
ENABLE_CLOUD_TRACE_STG="${ENABLE_CLOUD_TRACE_STG:-false}"
ENABLE_CLOUD_TRACE_DEV="${ENABLE_CLOUD_TRACE_DEV:-false}"

case "${TRIGGER_SOURCE}" in
  csr|github) ;;
  *)
    echo "ERROR: TRIGGER_SOURCE must be 'csr' or 'github' (got '${TRIGGER_SOURCE}')." >&2
    exit 1
    ;;
esac

# Resolve optional Cloud Build service account resource URI
BUILDER_SA_RESOURCE=""
if [[ -n "${BUILDER_SA:-}" ]]; then
  if [[ "${BUILDER_SA}" == projects/*/serviceAccounts/* ]]; then
    BUILDER_SA_RESOURCE="${BUILDER_SA}"
  elif [[ "${BUILDER_SA}" == *@* ]]; then
    BUILDER_SA_RESOURCE="projects/${GCP_PROJECT_ID}/serviceAccounts/${BUILDER_SA}"
  else
    BUILDER_SA_RESOURCE="projects/${GCP_PROJECT_ID}/serviceAccounts/${BUILDER_SA}@${GCP_PROJECT_ID}.iam.gserviceaccount.com"
  fi
elif [[ "${DRY_RUN}" != "true" ]]; then
  DEFAULT_BUILDER_EMAIL="jynko-git-build@${GCP_PROJECT_ID}.iam.gserviceaccount.com"
  if gcloud iam service-accounts describe "${DEFAULT_BUILDER_EMAIL}" --project="${GCP_PROJECT_ID}" >/dev/null 2>&1; then
    BUILDER_SA_RESOURCE="projects/${GCP_PROJECT_ID}/serviceAccounts/${DEFAULT_BUILDER_EMAIL}"
  fi
fi

REGION_ARGS=()
if [[ -n "${TRIGGER_REGION}" && "${TRIGGER_REGION}" != "global" ]]; then
  REGION_ARGS+=("--region=${TRIGGER_REGION}")
fi

SA_ARGS=()
if [[ -n "${BUILDER_SA_RESOURCE}" ]]; then
  SA_ARGS+=("--service-account=${BUILDER_SA_RESOURCE}")
fi

create_env_trigger() {
  local env_prefix="$1"
  local branch_name="$2"
  local gcs_bucket="$3"
  local iap_audience="$4"
  local env_log_level="$5"
  local enable_cloud_trace="$6"
  local description="$7"

  local trigger_name="${SERVICE_NAME}-${env_prefix}"
  local branch_pattern="^${branch_name}$"

  # Use `^@^` delimiter so values containing `/` or `,` (IAP_AUDIENCE, ALLOWED_OIDC_AUDIENCES) parse cleanly.
  local substitutions="^@^"
  substitutions+="_REGION=${REGION}"
  substitutions+="@_SERVICE_NAME=${SERVICE_NAME}"
  substitutions+="@_SERVICE_ACCOUNT=${SERVICE_ACCOUNT}"
  substitutions+="@_PROJECT_PREFIX=${PROJECT_PREFIX}"
  substitutions+="@_ENV_PREFIX=${env_prefix}"
  substitutions+="@_FIRESTORE_DATABASE=${FIRESTORE_DATABASE}"
  substitutions+="@_GCS_BUCKET=${gcs_bucket}"
  substitutions+="@_IAP_AUDIENCE=${iap_audience}"
  substitutions+="@_ALLOWED_OIDC_AUDIENCES=${ALLOWED_OIDC_AUDIENCES}"
  substitutions+="@_DESKTOP_CLIENT_ID=${DESKTOP_CLIENT_ID}"
  substitutions+="@_DESKTOP_CLIENT_SECRET=${DESKTOP_CLIENT_SECRET}"
  substitutions+="@_LOG_LEVEL=${env_log_level}"
  substitutions+="@_ENABLE_CLOUD_TRACE=${enable_cloud_trace}"

  echo "----------------------------------------------------------------------"
  echo "Trigger Name      : ${trigger_name}"
  echo "Environment       : ${env_prefix} -> Cloud Run service '${SERVICE_NAME}-${env_prefix}'"
  echo "Branch Pattern    : ${branch_pattern} (exact branch '${branch_name}' only)"
  echo "Source            : ${TRIGGER_SOURCE} ($( [[ "${TRIGGER_SOURCE}" == "csr" ]] && echo "${CSR_REPO}" || echo "${GITHUB_OWNER}/${GITHUB_REPO}" ))"
  echo "Trigger Region    : ${TRIGGER_REGION}"
  echo "GCS Bucket        : ${gcs_bucket}"
  echo "Firestore Prefix  : ${PROJECT_PREFIX}-${env_prefix}-*"
  if [[ -n "${BUILDER_SA_RESOURCE}" ]]; then
    echo "Build SA          : ${BUILDER_SA_RESOURCE}"
  fi

  if [[ "${DRY_RUN}" == "true" ]]; then
    echo "[DRY_RUN] Would create trigger '${trigger_name}' on pattern '${branch_pattern}' using cloudbuild.yaml"
    return 0
  fi

  if gcloud builds triggers describe "${trigger_name}" \
       --project="${GCP_PROJECT_ID}" \
       ${REGION_ARGS[@]+"${REGION_ARGS[@]}"} >/dev/null 2>&1; then
    if [[ "${REPLACE_EXISTING}" == "true" ]]; then
      echo "==> Deleting existing trigger '${trigger_name}' (REPLACE_EXISTING=true)..."
      gcloud builds triggers delete "${trigger_name}" \
        --project="${GCP_PROJECT_ID}" \
        ${REGION_ARGS[@]+"${REGION_ARGS[@]}"} \
        --quiet
    else
      echo "==> Trigger '${trigger_name}' already exists (set REPLACE_EXISTING=true to recreate). Skipping."
      return 0
    fi
  fi

  echo "==> Creating Cloud Build trigger '${trigger_name}'..."
  if [[ "${TRIGGER_SOURCE}" == "csr" ]]; then
    gcloud builds triggers create cloud-source-repositories \
      --project="${GCP_PROJECT_ID}" \
      ${REGION_ARGS[@]+"${REGION_ARGS[@]}"} \
      --name="${trigger_name}" \
      --description="${description}" \
      --repo="${CSR_REPO}" \
      --branch-pattern="${branch_pattern}" \
      --build-config="cloudbuild.yaml" \
      ${SA_ARGS[@]+"${SA_ARGS[@]}"} \
      --substitutions="${substitutions}"
  else
    gcloud builds triggers create github \
      --project="${GCP_PROJECT_ID}" \
      ${REGION_ARGS[@]+"${REGION_ARGS[@]}"} \
      --name="${trigger_name}" \
      --description="${description}" \
      --repo-owner="${GITHUB_OWNER}" \
      --repo-name="${GITHUB_REPO}" \
      --branch-pattern="${branch_pattern}" \
      --build-config="cloudbuild.yaml" \
      ${SA_ARGS[@]+"${SA_ARGS[@]}"} \
      --substitutions="${substitutions}"
  fi
}

echo "==> Provisioning Cloud Build triggers in project '${GCP_PROJECT_ID}' (feature branches excluded)..."

# 1. Production (`prd` <- `main` branch via PR merge)
create_env_trigger \
  "prd" \
  "main" \
  "${GCS_BUCKET_PRD}" \
  "${IAP_AUDIENCE_PRD}" \
  "${LOG_LEVEL_PRD}" \
  "${ENABLE_CLOUD_TRACE_PRD}" \
  "Deploy jynko-git-server-prd on PR merge to main"

# 2. Staging (`stg` <- `stg` branch for end-of-cycle release validation)
create_env_trigger \
  "stg" \
  "stg" \
  "${GCS_BUCKET_STG}" \
  "${IAP_AUDIENCE_STG}" \
  "${LOG_LEVEL_STG}" \
  "${ENABLE_CLOUD_TRACE_STG}" \
  "Deploy jynko-git-server-stg on merge to stg"

# 3. Development (`dev` <- `dev` branch for feature integration & testing)
create_env_trigger \
  "dev" \
  "dev" \
  "${GCS_BUCKET_DEV}" \
  "${IAP_AUDIENCE_DEV}" \
  "${LOG_LEVEL_DEV}" \
  "${ENABLE_CLOUD_TRACE_DEV}" \
  "Deploy jynko-git-server-dev on push/merge to dev"

echo "----------------------------------------------------------------------"
echo "✓ Completed Cloud Build trigger setup for: ${SERVICE_NAME}-prd, ${SERVICE_NAME}-stg, ${SERVICE_NAME}-dev"
