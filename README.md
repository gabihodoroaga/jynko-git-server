# Git Cloud Server

A cloud-native, serverless Git server, Pull Request platform, and MCP server hosted on **Google Cloud Run**, backed by **Firebase Cloud Firestore** and **Google Cloud Storage (GCS)** (using `sosedoff/gitkit` + `/tmp` packfile sync without FUSE) and secured 100% by **Google Cloud IAP**.

See [ARCHITECTURE_PLAN.md](./ARCHITECTURE_PLAN.md) for the complete architecture, Firestore schema, and phased implementation roadmap.
