# Google Cloud Platform (GCP) Deployment & IAP Guide

This document is the official, complete step-by-step guide to deploying **Jinko Git Server** (`jinko-git-server`) to Google Cloud Platform using **Google Cloud Run**, **Google Cloud Firestore**, **Google Cloud Storage (GCS)**, **Cloud Build**, and **Google Cloud Identity-Aware Proxy (IAP)**.

---

## 1. Architectural Patterns

Jinko Git Server uses a unified production container packaging the compiled Go Gin REST API server, Smart HTTP Git server (`/git/*`), built-in MCP server (`/mcp`), native `git` binaries, and the Angular 19 Single Page Application (SPA), completely eliminating CORS issues and ensuring atomic deployments.

Depending on your requirements and infrastructure budget, you can deploy and secure Jinko Git Server using either of two supported architecture patterns:

### Pattern A: Direct Cloud Run with Native IAP (No Load Balancer, Zero Custom Domain Needed)
*Recommended for quick deployments, internal engineering teams, dev/staging environments, or cost-conscious production setups.*
- **Zero Load Balancer Cost**: Saves ~\$18–\$30/month in baseline Google Cloud Load Balancer infrastructure costs.
- **Default Cloud Run URL**: Works immediately with your default `https://<service>-<hash>-<region>.a.run.app` address.
- **Native Google Security**: Identity-Aware Proxy (IAP) directly authenticates incoming user sessions, blocks unauthenticated callers, and forwards verified identity headers (`X-Goog-Authenticated-User-Email`, `X-Goog-IAP-JWT-Assertion`) to Jinko Git Server.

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
export SERVICE_NAME="jinko-git-server-${ENV_PREFIX}"
export GCS_BUCKET="${PROJECT_ID}-jinko-git-packs-${ENV_PREFIX}"
export RUNNER_SA="jinko-git-runner"
export BUILDER_SA="jinko-git-build"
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
> Jinko Git Server supports multiple projects and environments sharing the same Firestore database via automated collection prefixing (`<PROJECT_PREFIX>-<ENV_PREFIX>-repositories`):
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
Create the least-privilege service account used by the running Jinko Git Server container:
```bash
# 1. Create runtime service account
gcloud iam service-accounts create $RUNNER_SA \
  --description="Runtime service account for Jinko Git Server Cloud Run service" \
  --display-name="Jinko Git Runner"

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
  --description="Build service account for Jinko Git Server Cloud Build triggers" \
  --display-name="Jinko Git Builder"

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

To deploy manually from your local terminal using [cloudbuild.yaml](../cloudbuild.yaml):
```bash
gcloud builds submit --config=cloudbuild.yaml \
  --substitutions=_REGION=$REGION,_SERVICE_NAME=jinko-git-server,_PROJECT_PREFIX=$PROJECT_PREFIX,_ENV_PREFIX=$ENV_PREFIX,_GCS_BUCKET=$GCS_BUCKET
```

Or using the helper script [scripts/deploy-cloudrun.sh](../scripts/deploy-cloudrun.sh):
```bash
./scripts/deploy-cloudrun.sh $ENV_PREFIX $PROJECT_ID $GCS_BUCKET "" $REGION
```

---

## 5. Setting Up Continuous Deployment (Cloud Build Triggers)

Automate deployments whenever code is pushed to your repository via **GitHub** or **Google Cloud Source Repositories**.

### Option A: Trigger from GitHub (Cloud Build 2nd Gen)
1. In the Google Cloud Console, navigate to **Cloud Build > Repositories (2nd gen)**.
2. Select your region (`europe-west3`) and click **Create Host Connection** > **GitHub**.
3. Authenticate with GitHub and link your repository (`gabihodoroaga/jinko-git-server`).
4. Create the build trigger via `gcloud`:
   ```bash
   gcloud builds triggers create github \
     --name="jinko-git-github-main" \
     --repo-name="jinko-git-server" \
     --repo-owner="gabihodoroaga" \
     --branch-pattern="^main$" \
     --build-config="cloudbuild.yaml" \
     --region=$REGION \
     --service-account="projects/${PROJECT_ID}/serviceAccounts/${BUILDER_SA}@${PROJECT_ID}.iam.gserviceaccount.com" \
     --substitutions=_REGION=$REGION,_SERVICE_NAME=jinko-git-server,_PROJECT_PREFIX=$PROJECT_PREFIX,_ENV_PREFIX=$ENV_PREFIX,_GCS_BUCKET=$GCS_BUCKET
   ```

### Option B: Trigger from Google Cloud Source Repositories (Alternate)
1. **Create the Cloud Source Repository**:
   ```bash
   gcloud source repos create jinko-git-server
   ```
2. **Push your code to Cloud Source Repositories**:
   ```bash
   git remote add google https://source.developers.google.com/p/$PROJECT_ID/r/jinko-git-server
   git push --all google
   ```
3. **Create the Cloud Build Trigger**:
   ```bash
   gcloud builds triggers create cloud-source-repositories \
     --name="jinko-git-prd" \
     --repo="jinko-git-server" \
     --branch-pattern="^main$" \
     --build-config="cloudbuild.yaml" \
     --region=$REGION \
     --service-account="projects/${PROJECT_ID}/serviceAccounts/${BUILDER_SA}@${PROJECT_ID}.iam.gserviceaccount.com" \
     --substitutions=_REGION=$REGION,_SERVICE_NAME=jinko-git-server,_PROJECT_PREFIX=$PROJECT_PREFIX,_ENV_PREFIX=$ENV_PREFIX,_GCS_BUCKET=$GCS_BUCKET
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
   - **App name**: `Jinko Git Server`
   - **User support email**: your email
   - **Developer contact information**: your email
4. Click **Save and Continue**.
5. *(Required only for Method 2)* Navigate to **APIs & Services > Credentials** > **Create Credentials > OAuth client ID**:
   - **Application type**: `Web application`
   - **Name**: `Jinko Git IAP Client`
   - Click **Create** and save the credentials:
     ```bash
     export CLIENT_ID="your-client-id.apps.googleusercontent.com"
     export CLIENT_SECRET="your-client-secret"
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
By default, Jinko Git Server validates Google's cryptographic signature on `X-Goog-IAP-JWT-Assertion` and extracts the authenticated identity from `X-Goog-Authenticated-User-Email`. To additionally enforce strict audience pinning on Direct Cloud Run IAP:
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
3. You will see the Google Sign-in screen enforced by IAP. Once signed in, Jinko Git Server extracts your email and loads your repositories!

---

### Method 2: External HTTP(S) Load Balancer + Serverless NEG + Custom Domain

If your team requires a custom corporate domain (e.g. `https://git.yourcompany.com`), use an External Application Load Balancer fronting a Serverless Network Endpoint Group (NEG).

#### Step 2.1: Create Serverless NEG and Backend Service
```bash
# 1. Create Serverless Network Endpoint Group (NEG) pointing to the Cloud Run service
gcloud compute network-endpoint-groups create jinko-git-neg \
  --region=$REGION \
  --network-endpoint-type=serverless \
  --cloud-run-service=$SERVICE_NAME

# 2. Create Global Backend Service with EXTERNAL_MANAGED scheme
gcloud compute backend-services create jinko-git-backend \
  --global \
  --load-balancing-scheme=EXTERNAL_MANAGED

# 3. Attach Serverless NEG to the Backend Service
gcloud compute backend-services add-backend jinko-git-backend \
  --global \
  --network-endpoint-group=jinko-git-neg \
  --network-endpoint-group-region=$REGION

# 4. Enable IAP on the Backend Service with the OAuth Client credentials
gcloud compute backend-services update jinko-git-backend \
  --global \
  --iap=enabled,oauth2-client-id=$CLIENT_ID,oauth2-client-secret=$CLIENT_SECRET
```

#### Step 2.2: Configure `IAP_AUDIENCE` on Cloud Run
Retrieve the numeric Backend Service ID and set `IAP_AUDIENCE` on Cloud Run:
```bash
export BACKEND_ID=$(gcloud compute backend-services describe jinko-git-backend --global --format='value(id)')
export IAP_AUDIENCE="/projects/${PROJECT_NUM}/global/backendServices/${BACKEND_ID}"

gcloud run services update $SERVICE_NAME \
  --region=$REGION \
  --update-env-vars="IAP_AUDIENCE=${IAP_AUDIENCE}"
```

#### Step 2.3: Set Up Global IP, Google-Managed SSL & Load Balancer
```bash
# 1. Reserve a Global Static External IP Address
gcloud compute addresses create jinko-git-ip --global

export STATIC_IP=$(gcloud compute addresses describe jinko-git-ip --global --format='value(address)')
echo "Configure your DNS A Record for ${DOMAIN} pointing to: ${STATIC_IP}"

# 2. Create Google-Managed SSL Certificate
gcloud compute ssl-certificates create jinko-git-ssl-cert \
  --domains=$DOMAIN

# 3. Create URL Map routing to the Backend Service
gcloud compute url-maps create jinko-git-url-map \
  --default-service=jinko-git-backend

# 4. Create Target HTTPS Proxy with the SSL Certificate
gcloud compute target-https-proxies create jinko-git-https-proxy \
  --url-map=jinko-git-url-map \
  --ssl-certificates=jinko-git-ssl-cert

# 5. Create Global Forwarding Rule
gcloud compute forwarding-rules create jinko-git-https-forwarding-rule \
  --load-balancing-scheme=EXTERNAL_MANAGED \
  --global \
  --target-https-proxy=jinko-git-https-proxy \
  --ports=443 \
  --address=jinko-git-ip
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
  --service=jinko-git-backend \
  --member="user:alice@yourcompany.com" \
  --role="roles/iap.httpsResourceAccessor"

# Or grant access to a Google Workspace group
gcloud iap web add-iam-policy-binding \
  --resource-type=backend-services \
  --service=jinko-git-backend \
  --member="group:engineering@yourcompany.com" \
  --role="roles/iap.httpsResourceAccessor"
```

---

## 7. Git CLI & MCP Client Authentication Behind IAP

For non-browser clients (`git clone`, `git push`, and `/mcp` AI agents), developers authenticate using short-lived OIDC identity tokens minted by `gcloud`:

```bash
# Configure Git Credential Helper for your Jinko Git Server URL
git config --global credential."https://${DOMAIN}".helper \
  '!f() { test "$1" = get && echo "username=oauth2" && echo "password=$(gcloud auth print-identity-token)"; }; f'
```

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
