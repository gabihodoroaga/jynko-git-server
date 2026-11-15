#!/usr/bin/env bash
set -euo pipefail

# Deploy jynko-git-server to Google Cloud Run via Google Cloud Build (cloudbuild.yaml).
#
# Usage:
#   ./scripts/deploy-cloudrun.sh <env_prefix> <gcp_project_id> <gcs_bucket> [iap_audience] [region]
#
# Optional environment variables:
#   DESKTOP_CLIENT_ID        Desktop OAuth 2.0 Client ID embedded into `jynko` CLI downloads
#   DESKTOP_CLIENT_SECRET    Desktop OAuth 2.0 Client Secret embedded into `jynko` CLI downloads
#   ALLOWED_OIDC_AUDIENCES   Comma-separated OIDC audiences accepted by Bearer auth (defaults to DESKTOP_CLIENT_ID)
#   SERVICE_NAME             Base Cloud Run service name (default: jynko-git-server)
#   PROJECT_PREFIX           Firestore collection project prefix (default: jg)
#   FIRESTORE_DATABASE       Cloud Firestore database ID (default: (default))
#   LOG_LEVEL                Minimum structured log level (default: INFO)

if [[ $# -lt 3 ]]; then
  echo "Usage: $0 <dev|stg|prd> <gcp_project_id> <gcs_bucket> [iap_audience] [region]" >&2
  exit 1
fi

ENV_PREFIX="$1"
GCP_PROJECT_ID="$2"
GCS_BUCKET="$3"
IAP_AUDIENCE="${4:-${IAP_AUDIENCE:-}}"
REGION="${5:-${REGION:-europe-west3}}"

case "${ENV_PREFIX}" in
  dev|stg|prd) ;;
  *)
    echo "ERROR: env_prefix must be one of: dev, stg, prd (got '${ENV_PREFIX}')" >&2
    exit 1
    ;;
esac

if [[ -z "${GCP_PROJECT_ID}" || -z "${GCS_BUCKET}" ]]; then
  echo "ERROR: <gcp_project_id> and <gcs_bucket> must both be non-empty." >&2
  exit 1
fi

SERVICE_NAME="${SERVICE_NAME:-jynko-git-server}"
PROJECT_PREFIX="${PROJECT_PREFIX:-jg}"
FIRESTORE_DATABASE="${FIRESTORE_DATABASE:-(default)}"
LOG_LEVEL="${LOG_LEVEL:-INFO}"
DESKTOP_CLIENT_ID="${DESKTOP_CLIENT_ID:-}"
DESKTOP_CLIENT_SECRET="${DESKTOP_CLIENT_SECRET:-}"
ALLOWED_OIDC_AUDIENCES="${ALLOWED_OIDC_AUDIENCES:-${DESKTOP_CLIENT_ID}}"

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"

SHORT_SHA="$(git -C "${REPO_ROOT}" rev-parse --short HEAD 2>/dev/null || echo "manual")"

# Use custom delimiter `^@^` in --substitutions so values containing `/` or `,` (such as IAP_AUDIENCE
# or ALLOWED_OIDC_AUDIENCES) are parsed unambiguously by gcloud.
SUBSTITUTIONS="^@^_REGION=${REGION}@_SERVICE_NAME=${SERVICE_NAME}@_PROJECT_PREFIX=${PROJECT_PREFIX}@_ENV_PREFIX=${ENV_PREFIX}@_FIRESTORE_DATABASE=${FIRESTORE_DATABASE}@_GCS_BUCKET=${GCS_BUCKET}@_IAP_AUDIENCE=${IAP_AUDIENCE}@_ALLOWED_OIDC_AUDIENCES=${ALLOWED_OIDC_AUDIENCES}@_DESKTOP_CLIENT_ID=${DESKTOP_CLIENT_ID}@_DESKTOP_CLIENT_SECRET=${DESKTOP_CLIENT_SECRET}@_LOG_LEVEL=${LOG_LEVEL}@SHORT_SHA=${SHORT_SHA}"

echo "==> Submitting Cloud Build for ${SERVICE_NAME}-${ENV_PREFIX} in project ${GCP_PROJECT_ID} (${REGION})..."
exec gcloud builds submit "${REPO_ROOT}" \
  --project="${GCP_PROJECT_ID}" \
  --config="${REPO_ROOT}/cloudbuild.yaml" \
  --substitutions="${SUBSTITUTIONS}"
