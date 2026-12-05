# Google Cloud Platform (GCP) Deployment & IAP Guide

This document is the official, complete step-by-step guide to deploying **jynko Git Server** (`jynko-git-server`) to Google Cloud Platform using **Google Cloud Run**, **Google Cloud Firestore**, **Google Cloud Storage (GCS)**, **Cloud Build**, and **Google Cloud Identity-Aware Proxy (IAP)**.

---

## 1. Architectural Patterns

jynko Git Server uses a unified production container packaging the compiled Go Gin REST API server, Smart HTTP Git server (`/git/*`), built-in MCP server (`/mcp`), native `git` binaries, and the Angular 19 Single Page Application (SPA), completely eliminating CORS issues and ensuring atomic deployments.

Depending on your requirements and infrastructure budget, you can deploy and secure jynko Git Server using either of two supported architecture patterns:

### Pattern A: Direct Cloud Run with Native IAP (No Load Balancer, Zero Custom Domain Needed)
*Recommended for quick deployments, internal engineering teams, dev/staging environments, or cost-conscious production setups.*
- **Zero Load Balancer Cost**: Saves ~\$18–\$30/month in baseline Google Cloud Load Balancer infrastructure costs.
- **Default Cloud Run URL**: Works immediately with your default `https://<service>-<hash>-<region>.a.run.app` address.
- **Native Google Security**: Identity-Aware Proxy (IAP) directly authenticates incoming user sessions, blocks unauthenticated callers, and forwards verified identity headers (`X-Goog-Authenticated-User-Email`, `X-Goog-IAP-JWT-Assertion`) to jynko Git Server.

```mermaid
flowchart TD
    User([End User / Browser / Git CLI / MCP]) -->|HTTPS: *.run.app| DirectIAP[Native Cloud Run IAP Filter]
    DirectIAP -->|OAuth 2.0 Google Login| GoogleAuth[(Google Identity)]
    DirectIAP -->|X-Goog-Authenticated-User-Email & JWT| CloudRun["Google Cloud Run Gen2 (Unified Container)"]
    
    subgraph CloudRun ["Cloud Run Container (:8080)"]
        Server["Go Server (Gin + slog)"]
        Static["Angular 19 SPA (Static Web Assets)"]
        API["/api/v1/* (Protected REST API)"]
        GitHTTP["/git/* (Smart HTTP Git CGI)"]
        MCP["/mcp (Streamable HTTP MCP)"]
        TmpCache["/tmp Bare-Git RAM Cache (tmpfs)"]
        Server --> API & GitHTTP & MCP
        Server -->|SPA Fallback| Static
        API & GitHTTP & MCP --> TmpCache
    end

    TmpCache -->|Packfile Sync| GCS[(Google Cloud Storage: Packfiles)]
    API & GitHTTP & MCP -->|Atomic Refs & Metadata| Firestore[(Google Cloud Firestore: jg-prd-repositories)]
```

### Pattern B: Enterprise HTTPS Load Balancer with Custom Domain & IAP
*Recommended for organizations requiring corporate custom domains (e.g. `git.yourcompany.com`) and centralized multi-region routing.*
- **Custom Domain & SSL**: Uses Google-managed SSL certificates and global external Anycast IP routing.
- **Serverless NEG**: Routes traffic from the Load Balancer backend service to Cloud Run.
- **IAP on Backend Service**: Intercepts requests at the load balancer level and signs `X-Goog-IAP-JWT-Assertion` with a pinned `IAP_AUDIENCE` before forwarding to Cloud Run.

```mermaid
flowchart TD
    User([End User / Browser / Git CLI / MCP]) -->|HTTPS: git.yourdomain.com| ExtLB[External HTTPS Load Balancer]
    ExtLB -->|Zero-Trust Auth Policy| IAP[Identity-Aware Proxy / OAuth 2.0]
    IAP -->|X-Goog-IAP-JWT-Assertion| NEG[Serverless Network Endpoint Group]
    NEG -->|Internal Ingress| CloudRun["Google Cloud Run Gen2 (Unified Container)"]
    
    subgraph CloudRun ["Cloud Run Container (:8080)"]
        Server["Go Server (Gin + slog)"]
        Static["Angular 19 SPA (Static Web Assets)"]
        API["/api/v1/* (Protected REST API)"]
        GitHTTP["/git/* (Smart HTTP Git CGI)"]
        MCP["/mcp (Streamable HTTP MCP)"]
        TmpCache["/tmp Bare-Git RAM Cache (tmpfs)"]
        Server --> API & GitHTTP & MCP
        Server -->|SPA Fallback| Static
        API & GitHTTP & MCP --> TmpCache
    end

    TmpCache -->|Packfile Sync| GCS[(Google Cloud Storage: Packfiles)]
    API & GitHTTP & MCP -->|Atomic Refs & Metadata| Firestore[(Google Cloud Firestore: jg-prd-repositories)]
```

---

## 2. Prerequisites & Initial GCP Setup

### 2.1 Install & Initialize Google Cloud SDK
Ensure you have the Google Cloud CLI installed and logged in:
```bash
gcloud auth login
gcloud config set project YOUR_PROJECT_ID
```

Set common environment variables for your deployment shell:
```bash
export PROJECT_ID=$(gcloud config get-value project)
export PROJECT_NUM=$(gcloud projects describe $PROJECT_ID --format='value(projectNumber)')
export REGION="europe-west3"
export ENV_PREFIX="prd"
export PROJECT_PREFIX="jg"
export SERVICE_NAME="jynko-git-server-${ENV_PREFIX}"
export GCS_BUCKET="${PROJECT_ID}-jynko-git-packs-${ENV_PREFIX}"
export RUNNER_SA="jynko-git-runner"
export BUILDER_SA="jynko-git-build"
export DOMAIN="git.yourdomain.com"
```

### 2.2 Enable Required Google Cloud APIs
```bash
gcloud services enable \
  run.googleapis.com \
  cloudbuild.googleapis.com \
  artifactregistry.googleapis.com \
  firestore.googleapis.com \
  storage.googleapis.com \
  iap.googleapis.com \
  compute.googleapis.com \
  sourcerepo.googleapis.com
```

### 2.3 Create Cloud Firestore Database (Native Mode)
If your project does not already have a Cloud Firestore database:
```bash
gcloud firestore databases create --location=europe-west --type=firestore-native
```
> [!NOTE]
> jynko Git Server supports multiple projects and environments sharing the same Firestore database via automated collection prefixing (`<PROJECT_PREFIX>-<ENV_PREFIX>-repositories`):
> - Production (`ENV_PREFIX=prd`): `jg-prd-repositories`
> - Staging (`ENV_PREFIX=stg`): `jg-stg-repositories`
> - Development (`ENV_PREFIX=dev`): `jg-dev-repositories`

### 2.4 Create Google Cloud Storage (GCS) Bucket for Git Packfiles
Create the regional GCS bucket where immutable Git `.pack` and `.idx` files are stored:
```bash
gcloud storage buckets create gs://${GCS_BUCKET} \
  --location=${REGION} \
  --uniform-bucket-level-access
```
---

## 3. Service Accounts & IAM Permissions

### 3.1 Runtime Service Account for Cloud Run
Create the least-privilege service account used by the running jynko Git Server container:
```bash
# 1. Create runtime service account
gcloud iam service-accounts create $RUNNER_SA \
  --description="Runtime service account for jynko Git Server Cloud Run service" \
  --display-name="jynko Git Runner"

# 2. Grant permission to read and write to Cloud Firestore
gcloud projects add-iam-policy-binding $PROJECT_ID \
  --member="serviceAccount:${RUNNER_SA}@${PROJECT_ID}.iam.gserviceaccount.com" \
  --role="roles/datastore.user"

# 3. Grant permission to read/write Git packfiles in the GCS bucket
gcloud storage buckets add-iam-policy-binding gs://${GCS_BUCKET} \
  --member="serviceAccount:${RUNNER_SA}@${PROJECT_ID}.iam.gserviceaccount.com" \
  --role="roles/storage.objectAdmin"

# 4. (Optional) Grant permission to import & write-through mirror Cloud Source Repositories
gcloud projects add-iam-policy-binding $PROJECT_ID \
  --member="serviceAccount:${RUNNER_SA}@${PROJECT_ID}.iam.gserviceaccount.com" \
  --role="roles/source.writer"
```

### 3.2 Cloud Build Service Account Permissions
Create a dedicated build service account so Cloud Build can compile, push images, and deploy to Cloud Run:
```bash
# 1. Create build service account
gcloud iam service-accounts create $BUILDER_SA \
  --description="Build service account for jynko Git Server Cloud Build triggers" \
  --display-name="jynko Git Builder"

# 2. Allow Cloud Build to deploy to Cloud Run
gcloud projects add-iam-policy-binding $PROJECT_ID \
  --member="serviceAccount:${BUILDER_SA}@${PROJECT_ID}.iam.gserviceaccount.com" \
  --role="roles/run.admin"

# 3. Allow Cloud Build to write build logs
gcloud projects add-iam-policy-binding $PROJECT_ID \
  --member="serviceAccount:${BUILDER_SA}@${PROJECT_ID}.iam.gserviceaccount.com" \
  --role="roles/logging.logWriter"

# 4. Allow Cloud Build to read Cloud Source Repositories
gcloud projects add-iam-policy-binding $PROJECT_ID \
  --member="serviceAccount:${BUILDER_SA}@${PROJECT_ID}.iam.gserviceaccount.com" \
  --role="roles/source.reader"

# 5. Allow Cloud Build to push images to Artifact Registry
gcloud projects add-iam-policy-binding $PROJECT_ID \
  --member="serviceAccount:${BUILDER_SA}@${PROJECT_ID}.iam.gserviceaccount.com" \
  --role="roles/artifactregistry.writer"

# 6. Allow Cloud Build to act as the runtime service account
gcloud iam service-accounts add-iam-policy-binding \
  "${RUNNER_SA}@${PROJECT_ID}.iam.gserviceaccount.com" \
  --member="serviceAccount:${BUILDER_SA}@${PROJECT_ID}.iam.gserviceaccount.com" \
  --role="roles/iam.serviceAccountUser"
```

---

## 4. Manual Deployment via Cloud Build CLI

To deploy manually from your local terminal using [cloudbuild.yaml](../cloudbuild.yaml) (passing Desktop OAuth credentials at build time via substitutions so they are never stored in Git):
```bash
gcloud builds submit --config=cloudbuild.yaml \
  --substitutions=_REGION=$REGION,_SERVICE_NAME=jynko-git-server,_PROJECT_PREFIX=$PROJECT_PREFIX,_ENV_PREFIX=$ENV_PREFIX,_GCS_BUCKET=$GCS_BUCKET,_DESKTOP_CLIENT_ID=$DESKTOP_CLIENT_ID,_DESKTOP_CLIENT_SECRET=$DESKTOP_CLIENT_SECRET
```

Or using the helper script [scripts/deploy-cloudrun.sh](../scripts/deploy-cloudrun.sh):
```bash
./scripts/deploy-cloudrun.sh $ENV_PREFIX $PROJECT_ID $GCS_BUCKET "" $REGION
```

---

## 5. Setting Up Continuous Deployment (Cloud Build Triggers)

[cloudbuild.yaml](../cloudbuild.yaml) automatically resolves the target environment, Cloud Run service name, Firestore collection prefix, and GCS bucket from `BRANCH_NAME`:

| Environment | Git Branch | Branch Workflow | Cloud Build Trigger Name | Cloud Run Service Name | Firestore Prefix |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **`prd`** | `main` (`^main$`) | PR merges only (no direct pushes) | `jynko-git-server-prd` | `jynko-git-server-prd` | `jg-prd-*` |
| **`stg`** | `stg` (`^stg$`) | End-of-cycle validation merges from `dev` | `jynko-git-server-stg` | `jynko-git-server-stg` | `jg-stg-*` |
| **`dev`** | `dev` (`^dev$`) | Feature integration & testing | `jynko-git-server-dev` | `jynko-git-server-dev` | `jg-dev-*` |

Feature branches do **not** have a Cloud Build trigger (and `cloudbuild.yaml` rejects any branch other than `main`, `stg`, or `dev`).

### Automated Trigger Creation (`scripts/create-cloudbuild-triggers.sh`)
Use [scripts/create-cloudbuild-triggers.sh](../scripts/create-cloudbuild-triggers.sh) to provision all three triggers (`jynko-git-server-prd`, `jynko-git-server-stg`, `jynko-git-server-dev`) in one step:

```bash
# Cloud Source Repositories (default TRIGGER_SOURCE=csr):
DESKTOP_CLIENT_ID="$DESKTOP_CLIENT_ID" \
DESKTOP_CLIENT_SECRET="$DESKTOP_CLIENT_SECRET" \
./scripts/create-cloudbuild-triggers.sh "$PROJECT_ID" \
  "${PROJECT_ID}-jynko-git-packs-prd" \
  "${PROJECT_ID}-jynko-git-packs-stg" \
  "${PROJECT_ID}-jynko-git-packs-dev"

# Or GitHub triggers (TRIGGER_SOURCE=github):
TRIGGER_SOURCE=github \
GITHUB_OWNER="gabihodoroaga" \
GITHUB_REPO="jynko-git-server" \
DESKTOP_CLIENT_ID="$DESKTOP_CLIENT_ID" \
DESKTOP_CLIENT_SECRET="$DESKTOP_CLIENT_SECRET" \
./scripts/create-cloudbuild-triggers.sh "$PROJECT_ID"
```

---

## 6. Configuring Identity-Aware Proxy (IAP)

Choose either **Method 1 (Native Direct IAP on Cloud Run — No Load Balancer, No Custom Domain)** or **Method 2 (External Load Balancer with Custom Domain)**.

### Common Prerequisite: Configure OAuth Consent Screen & Client ID
1. In the Google Cloud Console, navigate to **APIs & Services > OAuth consent screen**.
2. Select **User Type**:
   - **Internal**: Recommended for Google Workspace organizations (all employees with `@yourcompany.com` can sign in without review).
   - **External**: For personal Gmail accounts (requires adding test users under *Audience*).
3. Fill in:
   - **App name**: `jynko Git Server`
   - **User support email**: your email
   - **Developer contact information**: your email
4. Click **Save and Continue**.
5. *(Required only for Method 2)* Navigate to **APIs & Services > Credentials** > **Create Credentials > OAuth client ID**:
   - **Application type**: `Web application`
   - **Name**: `jynko Git IAP Client`
   - Click **Create** and save the credentials:
     ```bash
     export CLIENT_ID="your-client-id.apps.googleusercontent.com"
     export CLIENT_SECRET="your-client-secret"
     ```

6. **Create OAuth 2.0 Client ID for Desktop App (Required for Git CLI & Developer Access)**:
   Google Cloud CLI (`gcloud`) restricts the custom-audience flag (`--audiences`) on identity tokens to service accounts. To allow developers to authenticate via Git CLI (`git clone`, `git push`, `git pull`) using their own individual user accounts without sharing service accounts, create a dedicated Desktop OAuth Client ID:
   - Navigate to **APIs & Services > Credentials** > **Create Credentials > OAuth client ID**.
   - **Application type**: `Desktop app`
   - **Name**: `jynko Desktop Client`
   - Click **Create** and record the credentials (never commit these to Git; pass them via Cloud Build substitutions `_DESKTOP_CLIENT_ID` and `_DESKTOP_CLIENT_SECRET` so they are injected into the `jynko` CLI binaries at build time via `-ldflags`):
     ```bash
     export DESKTOP_CLIENT_ID="your-desktop-client-id.apps.googleusercontent.com"
     export DESKTOP_CLIENT_SECRET="your-desktop-client-secret"
     ```

7. **Configure IAP Programmatic Clients Allowlist**:
   > [!IMPORTANT]
   > The Google Cloud Console web UI does not expose a "Programmatic Clients" option in the visual interface. Programmatic clients must be configured via `gcloud` settings or the IAP REST API.

   To instruct IAP to accept tokens issued by your Desktop Client ID, create an `iap_settings.yaml` file:
   ```yaml
   access_settings:
     oauth_settings:
       programmatic_clients:
         - "PASTE_YOUR_DESKTOP_CLIENT_ID.apps.googleusercontent.com"
   ```

   Apply this setting based on your chosen deployment method:
   - **For Method 1 (Direct Cloud Run)**:
     ```bash
     gcloud iap settings set iap_settings.yaml \
       --project=$PROJECT_ID \
       --resource-type=cloud-run \
       --region=$REGION \
       --service=$SERVICE_NAME
     ```
   - **For Method 2 (Load Balancer Backend Service)**:
     ```bash
     gcloud iap settings set iap_settings.yaml \
       --project=$PROJECT_ID \
       --resource-type=backend-services \
       --service=jynko-git-backend
     ```

   To verify the settings were applied:
   ```bash
   gcloud iap settings get \
     --project=$PROJECT_ID \
     --resource-type=cloud-run \
     --region=$REGION \
     --service=$SERVICE_NAME
   ```

---

### Method 1: Native Direct IAP on Cloud Run (No Load Balancer, No Custom Domain)

Google Cloud Run natively supports direct Identity-Aware Proxy integration. This protects the service's default `https://<service>-<hash>.a.run.app` URL without requiring any Load Balancer, Serverless NEG, static IP, or custom domain.

#### Step 1.1: Enable Native IAP on Cloud Run
```bash
gcloud beta run services update $SERVICE_NAME \
  --region=$REGION \
  --iap
```
*(Or in the Google Cloud Console: navigate to **Cloud Run** > select `$SERVICE_NAME` > **Security** tab > check **Identity-Aware Proxy (IAP)** > **Save**).*

#### Step 1.2: Grant IAP Service Agent Invoker Permission
Cloud Run requires the Google-managed IAP Service Agent to have permission to invoke the container:
```bash
gcloud run services add-iam-policy-binding $SERVICE_NAME \
  --region=$REGION \
  --member="serviceAccount:service-${PROJECT_NUM}@gcp-sa-iap.iam.gserviceaccount.com" \
  --role="roles/run.invoker"
```

#### Step 1.3: Grant End Users Access via IAP Role
Grant access to specific users or Google Workspace groups by assigning `roles/iap.httpsResourceAccessor` scoped to `cloud-run`:
```bash
# Grant access to a single user
gcloud beta iap web add-iam-policy-binding \
  --resource-type=cloud-run \
  --service=$SERVICE_NAME \
  --region=$REGION \
  --member="user:alice@yourcompany.com" \
  --role="roles/iap.httpsResourceAccessor"

# Or grant access to an entire Google Workspace group
gcloud beta iap web add-iam-policy-binding \
  --resource-type=cloud-run \
  --service=$SERVICE_NAME \
  --region=$REGION \
  --member="group:engineering@yourcompany.com" \
  --role="roles/iap.httpsResourceAccessor"
```

#### Step 1.4: (Optional) Pin `IAP_AUDIENCE` for Strict JWT Validation
By default, jynko Git Server validates Google's cryptographic signature on `X-Goog-IAP-JWT-Assertion` and extracts the authenticated identity from `X-Goog-Authenticated-User-Email`. To additionally enforce strict audience pinning on Direct Cloud Run IAP:
```bash
export IAP_AUDIENCE="/projects/${PROJECT_NUM}/locations/${REGION}/services/${SERVICE_NAME}"

gcloud run services update $SERVICE_NAME \
  --region=$REGION \
  --update-env-vars="IAP_AUDIENCE=${IAP_AUDIENCE}"
```

#### Step 1.5: Accessing the Application
1. Retrieve your Cloud Run service URL:
   ```bash
   gcloud run services describe $SERVICE_NAME --region=$REGION --format='value(status.url)'
   ```
2. Open the URL in your browser.
3. You will see the Google Sign-in screen enforced by IAP. Once signed in, jynko Git Server extracts your email and loads your repositories!

---

### Method 2: External HTTP(S) Load Balancer + Serverless NEG + Custom Domain

If your team requires a custom corporate domain (e.g. `https://git.yourcompany.com`), use an External Application Load Balancer fronting a Serverless Network Endpoint Group (NEG).

#### Step 2.1: Create Serverless NEG and Backend Service
```bash
# 1. Create Serverless Network Endpoint Group (NEG) pointing to the Cloud Run service
gcloud compute network-endpoint-groups create jynko-git-neg \
  --region=$REGION \
  --network-endpoint-type=serverless \
  --cloud-run-service=$SERVICE_NAME

# 2. Create Global Backend Service with EXTERNAL_MANAGED scheme
gcloud compute backend-services create jynko-git-backend \
  --global \
  --load-balancing-scheme=EXTERNAL_MANAGED

# 3. Attach Serverless NEG to the Backend Service
gcloud compute backend-services add-backend jynko-git-backend \
  --global \
  --network-endpoint-group=jynko-git-neg \
  --network-endpoint-group-region=$REGION

# 4. Enable IAP on the Backend Service with the OAuth Client credentials
gcloud compute backend-services update jynko-git-backend \
  --global \
  --iap=enabled,oauth2-client-id=$CLIENT_ID,oauth2-client-secret=$CLIENT_SECRET
```

#### Step 2.2: Configure `IAP_AUDIENCE` on Cloud Run
Retrieve the numeric Backend Service ID and set `IAP_AUDIENCE` on Cloud Run:
```bash
export BACKEND_ID=$(gcloud compute backend-services describe jynko-git-backend --global --format='value(id)')
export IAP_AUDIENCE="/projects/${PROJECT_NUM}/global/backendServices/${BACKEND_ID}"

gcloud run services update $SERVICE_NAME \
  --region=$REGION \
  --update-env-vars="IAP_AUDIENCE=${IAP_AUDIENCE}"
```

#### Step 2.3: Set Up Global IP, Google-Managed SSL & Load Balancer
```bash
# 1. Reserve a Global Static External IP Address
gcloud compute addresses create jynko-git-ip --global

export STATIC_IP=$(gcloud compute addresses describe jynko-git-ip --global --format='value(address)')
echo "Configure your DNS A Record for ${DOMAIN} pointing to: ${STATIC_IP}"

# 2. Create Google-Managed SSL Certificate
gcloud compute ssl-certificates create jynko-git-ssl-cert \
  --domains=$DOMAIN

# 3. Create URL Map routing to the Backend Service
gcloud compute url-maps create jynko-git-url-map \
  --default-service=jynko-git-backend

# 4. Create Target HTTPS Proxy with the SSL Certificate
gcloud compute target-https-proxies create jynko-git-https-proxy \
  --url-map=jynko-git-url-map \
  --ssl-certificates=jynko-git-ssl-cert

# 5. Create Global Forwarding Rule
gcloud compute forwarding-rules create jynko-git-https-forwarding-rule \
  --load-balancing-scheme=EXTERNAL_MANAGED \
  --global \
  --target-https-proxy=jynko-git-https-proxy \
  --ports=443 \
  --address=jynko-git-ip
```

#### Step 2.4: Lock Down Cloud Run Ingress
Ensure Cloud Run only accepts traffic from the Load Balancer, blocking direct unproxied access:
```bash
gcloud run services update $SERVICE_NAME \
  --region=$REGION \
  --ingress=internal-and-cloud-load-balancing
```

#### Step 2.5: Grant Users Access via IAP Role on Backend Service
```bash
gcloud iap web add-iam-policy-binding \
  --resource-type=backend-services \
  --service=jynko-git-backend \
  --member="user:alice@yourcompany.com" \
  --role="roles/iap.httpsResourceAccessor"

# Or grant access to a Google Workspace group
gcloud iap web add-iam-policy-binding \
  --resource-type=backend-services \
  --service=jynko-git-backend \
  --member="group:engineering@yourcompany.com" \
  --role="roles/iap.httpsResourceAccessor"
```

---

## 7. Git CLI & MCP Client Authentication Behind IAP

While the Web UI authenticates transparently using Google IAP browser session cookies, command-line tools (`git clone`, `git push`, `git pull`, and `/mcp` AI agents) cannot follow interactive browser redirects.

To authenticate non-browser clients securely while identifying the **real human committer** (without sharing service accounts or impersonation), use the official **`jynko`** CLI tool.

### 7.1 Downloading the `jynko` CLI App

jynko Git Server automatically builds and serves cross-platform CLI binaries directly from the server:

| Platform | Architecture | Direct Download URL |
| :--- | :--- | :--- |
| **macOS (Apple Silicon)** | `darwin/arm64` (M1/M2/M3/M4) | `https://${DOMAIN}/downloads/jynko-darwin-arm64` |
| **macOS (Intel)** | `darwin/amd64` (x86_64) | `https://${DOMAIN}/downloads/jynko-darwin-amd64` |
| **Windows** | `windows/amd64` (x64) | `https://${DOMAIN}/downloads/jynko-windows-amd64.exe` |
| **Linux** | `linux/amd64` (x64) | `https://${DOMAIN}/downloads/jynko-linux-amd64` |

#### Quick Install (macOS / Linux):
> [!WARNING]
> Do **not** run unauthenticated `curl -fsSL https://${DOMAIN}/downloads/...` against an IAP-protected service — Google Cloud IAP intercepts unauthenticated CLI requests and returns an HTML sign-in page instead of the binary executable. Download the binary from your authenticated browser session via the Web UI (**Git Auth** in the code page toolbar), or pass a valid bearer token if downloading from a terminal.

1. Open your jynko Git Server Web UI in your browser, click **Git Auth** (code page toolbar), and download the binary for your OS (since `/downloads/*` sits behind your IAP browser session).
2. Install `jynko` and link the `git-remote-jynko` helper onto your `PATH`:
```bash
# Clear macOS Gatekeeper quarantine (if on macOS), install to /usr/local/bin, and link git-remote-jynko
xattr -d com.apple.quarantine jynko-darwin-arm64 2>/dev/null || true
chmod +x jynko-darwin-arm64
sudo mkdir -p /usr/local/bin
sudo install -m 755 jynko-darwin-arm64 /usr/local/bin/jynko
sudo ln -sf /usr/local/bin/jynko /usr/local/bin/git-remote-jynko

# Verify installation
jynko version
```

---

### 7.2 Authenticate with Google (`jynko login` & `status`)

1. **One-Time Login**:
   ```bash
   jynko login
   ```
   - Automatically opens your default browser with Google's sign-in screen (with PKCE `S256`).
   - Sign in with your authorized Google account (`alice@yourcompany.com`).
   - Browser displays *"Authentication Successful!"*.
   - Stores `{ refresh_token, id_token, expires_at }` securely in `~/.config/jynko/auth.json` (chmod `0600`).
2. **Verify Session & Token Status**:
   ```bash
   jynko status
   ```
   Outputs:
   ```text
   Authenticated User : alice@yourcompany.com
   OAuth Client ID    : your-desktop-client-id.apps.googleusercontent.com
   ID Token Status    : Valid (expires in 58m 22s at 22:30:15)
   Refresh Token      : Yes (silent auto-refresh enabled)
   Config File        : /Users/alice/.config/jynko/auth.json
   ```
3. **Silent Background Renewal**:
   - The 1-hour ID token is refreshed automatically in the background (~150ms).
   - **The browser is never opened again during daily work.**

---

### 7.3 Configure Auto-Refreshing Git Authentication (`jynko setup-git`)

> [!IMPORTANT]
> Do **not** run `git config http.extraHeader "Authorization: Bearer $(jynko token)"`. Shell command substitution inside double quotes runs only once and writes a static 1-hour JWT into `.git/config` that permanently expires after 60 minutes. Instead, use `jynko setup-git`, which registers the `git-remote-jynko` Smart HTTP transport wrapper so Git fetches a fresh token dynamically on every operation across all Git versions (including macOS Apple Git `2.39.x`) and IDEs.

#### Option A: Global Setup (Recommended — Run Once per Machine)
```bash
jynko setup-git --host="${DOMAIN}"
```
- Configures `url.jynko::https://${DOMAIN}/.insteadOf = https://${DOMAIN}/` in `~/.gitconfig` and automatically removes any expired static `Authorization: Bearer` headers from earlier manual setups.
- Standard Git commands now work across **all** repositories on `${DOMAIN}` with zero extra flags and non-expiring background token refresh:
  ```bash
  git clone https://${DOMAIN}/git/owner/my-repo.git
  cd my-repo
  git pull
  git checkout -b feature/awesome
  git commit -am "feat: implement feature"
  git push -u origin feature/awesome
  ```

#### Option B: One-Off Clone & Per-Repository Local Setup (`--local`)
If you prefer not to modify `~/.gitconfig` globally:
1. **Clone using a one-time command-line `-c http.extraHeader` flag**:
   ```bash
   git -c http.extraHeader="Authorization: Bearer $(jynko token)" \
     clone https://${DOMAIN}/git/owner/my-repo.git
   ```
2. **Configure auto-refreshing transport locally inside that repository only**:
   ```bash
   cd my-repo
   jynko setup-git --local
   ```
   `jynko setup-git --local` auto-detects the host from `remote.origin.url` and writes the `jynko::` transport rule strictly into `my-repo/.git/config` (with zero tokens stored in `.git/config`).

---

### 7.4 Verifying User Attribution & Storage Write Separation

When a developer pushes to jynko Git Server:
1. Google Cloud IAP verifies the Bearer ID token at the edge, checks that `alice@yourcompany.com` has `roles/iap.httpsResourceAccessor`, and injects `X-Goog-IAP-JWT-Assertion` into the backend request.
2. jynko Git Server extracts `alice@yourcompany.com`, validates repository RBAC (e.g. Write access), and evaluates branch protection rules for `alice@yourcompany.com`.
3. The push operation is finalized, and **only the runtime runner service account (`jynko-git-runner`)** writes the packfile to Google Cloud Storage.
4. Cloud Logging records the push with full human auditability:
   ```json
   {
     "repoId": "yourcompany__my-repo",
     "pusherEmail": "alice@yourcompany.com",
     "message": "git push flushed successfully"
   }
   ```

---

### 7.5 Connect AI Agents & IDEs via MCP (`jynko mcp`)

`jynko mcp` provides a non-expiring `stdio` ↔ Streamable HTTP (`/mcp`) proxy for desktop MCP clients (Antigravity, Claude Code, Cursor, Windsurf). On every tool call, it attaches a fresh Google OIDC ID token (`Authorization: Bearer <id_token>`) and silently refreshes expired tokens in the background.

Add `jynko` to your IDE's MCP configuration (`mcp_config.json`):

```json
{
  "mcpServers": {
    "jynko": {
      "command": "jynko",
      "args": ["mcp", "--host", "your-service-hash.region.run.app"]
    }
  }
}
```

*(If connecting to the default production server, `"args": ["mcp"]` alone is sufficient.)*

---

## 8. Summary Comparison of IAP Options

| Feature | Method 1: Native Direct Cloud Run IAP | Method 2: Load Balancer + Serverless NEG |
| :--- | :--- | :--- |
| **Infrastructure Cost** | **\$0 / month** (No load balancer fee) | **~\$18–\$30+ / month** (Load balancer baseline fee) |
| **Setup Complexity** | **Low** (1 `gcloud` command) | **High** (NEG, Backend Service, IP, Cert, URL Map) |
| **Domain** | Default `*.run.app` URL | Custom Domain (`git.yourdomain.com`) |
| **DNS & SSL Setup** | None (Automatic Google Cloud SSL) | Required (DNS A record + Google-managed cert) |
| **Ingress Mode** | Default / All | `internal-and-cloud-load-balancing` |
| **IAM Command Scoping** | `--resource-type=cloud-run` | `--resource-type=backend-services` |
| **Best For** | Internal teams, dev/staging, fast zero-cost setup | Enterprise custom domain, multi-region routing |

---

## 9. Cloud Build Triggers for Non-CSR Repositories (Pattern A: Direct Cloud Run IAP)

For repositories hosted natively on `jynko-git-server` (without a CSR write-through mirror), `jynko-git-server` can trigger Google Cloud Build directly on branch pushes and automatically inject an IAP-authenticated `git clone` step into the build.

### 9.1 Grant IAM Permissions

1. **Allow `jynko-git-server` (`RUNNER_SA`) to submit Cloud Build jobs and act as `BUILDER_SA`:**
   ```bash
   gcloud projects add-iam-policy-binding $PROJECT_ID \
     --member="serviceAccount:${RUNNER_SA}@${PROJECT_ID}.iam.gserviceaccount.com" \
     --role="roles/cloudbuild.builds.editor"

   gcloud iam service-accounts add-iam-policy-binding \
     "${BUILDER_SA}@${PROJECT_ID}.iam.gserviceaccount.com" \
     --member="serviceAccount:${RUNNER_SA}@${PROJECT_ID}.iam.gserviceaccount.com" \
     --role="roles/iam.serviceAccountUser"
   ```

2. **Allow Cloud Build (`BUILDER_SA`) to pass Direct Cloud Run IAP (Pattern A):**
   ```bash
   gcloud beta iap web add-iam-policy-binding \
     --member="serviceAccount:${BUILDER_SA}@${PROJECT_ID}.iam.gserviceaccount.com" \
     --role="roles/iap.httpsResourceAccessor" \
     --resource-type=cloud-run \
     --service=${SERVICE_NAME} \
     --region=${REGION}
   ```

### 9.2 Configure Cloud Run Environment Variables

Set `CLOUDBUILD_BASE_URL` to your Cloud Run service URL (for Pattern A, this is also used as the OIDC token audience by default):
```bash
export SERVICE_URL=$(gcloud run services describe $SERVICE_NAME --region=$REGION --format='value(status.url)')

gcloud run services update $SERVICE_NAME \
  --region=$REGION \
  --update-env-vars="CLOUDBUILD_REGION=${REGION},CLOUDBUILD_SERVICE_ACCOUNT=${BUILDER_SA}@${PROJECT_ID}.iam.gserviceaccount.com,CLOUDBUILD_BASE_URL=${SERVICE_URL}"
```

### 9.3 Enable on a Repository

1. Add a `cloudbuild.yaml` to your repository.
2. Open **Settings → Cloud Build on push** in the repository UI (or call `PUT /api/v1/repos/:owner/:repo/cloudbuild`), enable it, and save.
3. Push any matching branch — `jynko-git-server` reads `cloudbuild.yaml` at the pushed commit, prepends an IAP-authenticated `jynko-clone` step using the GCE metadata server OIDC token, and submits the build to Cloud Build.

