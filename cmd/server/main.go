package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gabihodoroaga/jynko-git-server/internal/api"
	"github.com/gabihodoroaga/jynko-git-server/internal/auth"
	"github.com/gabihodoroaga/jynko-git-server/internal/cloudbuild"
	"github.com/gabihodoroaga/jynko-git-server/internal/config"
	"github.com/gabihodoroaga/jynko-git-server/internal/csr"
	"github.com/gabihodoroaga/jynko-git-server/internal/gitserver"
	"github.com/gabihodoroaga/jynko-git-server/internal/governance"
	"github.com/gabihodoroaga/jynko-git-server/internal/logging"
	"github.com/gabihodoroaga/jynko-git-server/internal/mcp"
	"github.com/gabihodoroaga/jynko-git-server/internal/pr"
	"github.com/gabihodoroaga/jynko-git-server/internal/store"
	"github.com/gabihodoroaga/jynko-git-server/internal/tracing"
	"github.com/gabihodoroaga/jynko-git-server/internal/version"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg := config.LoadFromEnv()
	logging.InitDefault(cfg.GCPProjectID, logging.ParseLevel(cfg.LogLevel))

	if err := cfg.Validate(); err != nil {
		slog.ErrorContext(ctx, "invalid server configuration", slog.Any("error", err))
		os.Exit(1)
	}

	ver := version.Current()
	shutdownTracing, err := tracing.Init(ctx, tracing.Config{
		Enabled:        cfg.EnableTracing,
		ProjectID:      cfg.GCPProjectID,
		ServiceName:    "jynko-git-server",
		ServiceVersion: ver.Version,
	})
	if err != nil {
		slog.ErrorContext(ctx, "failed to initialize OpenTelemetry tracing", slog.Any("error", err))
		os.Exit(1)
	}
	if cfg.EnableTracing {
		slog.InfoContext(ctx, "OpenTelemetry tracing enabled (exporting to GCP Cloud Trace)",
			slog.String("gcpProjectId", cfg.GCPProjectID),
		)
	}

	var (
		metaStore store.MetadataStore
		objStore  store.ObjectStorage
		closers   []func() error
	)
	defer func() {
		for _, fn := range closers {
			_ = fn()
		}
	}()

	if cfg.UseInMemoryStore {
		slog.InfoContext(ctx, "using file-backed in-memory MetadataStore (local/dev mode)",
			slog.String("metadataFile", cfg.LocalMetadataFile),
		)
		memStore, err := store.NewFileBackedMemoryStore(cfg.LocalMetadataFile)
		if err != nil {
			slog.ErrorContext(ctx, "failed to initialize FileBackedMemoryStore", slog.Any("error", err))
			os.Exit(1)
		}
		metaStore = memStore
	} else {
		slog.InfoContext(ctx, "connecting to Cloud Firestore",
			slog.String("gcpProjectId", cfg.GCPProjectID),
			slog.String("database", cfg.FirestoreDatabase),
			slog.String("projectPrefix", cfg.ProjectPrefix),
			slog.String("envPrefix", cfg.EnvPrefix),
			slog.String("rootCollection", cfg.RootCollection("repositories")),
		)
		fsStore, err := store.NewFirestoreStore(ctx, cfg.GCPProjectID, cfg.FirestoreDatabase, cfg.ProjectPrefix, cfg.EnvPrefix)
		if err != nil {
			slog.ErrorContext(ctx, "failed to initialize FirestoreStore", slog.Any("error", err))
			os.Exit(1)
		}
		// Ping Firestore to test IAM permissions and database availability right away at startup
		pingCtx, pingCancel := context.WithTimeout(ctx, 5*time.Second)
		if err := fsStore.Ping(pingCtx); err != nil {
			slog.ErrorContext(ctx, "firestore connectivity check failed at startup (verify GCP_PROJECT_ID, database existence, and IAM roles/datastore.user)",
				slog.String("gcpProjectId", cfg.GCPProjectID),
				slog.String("database", cfg.FirestoreDatabase),
				slog.String("rootCollection", cfg.RootCollection("repositories")),
				slog.Any("error", err),
			)
		} else {
			slog.InfoContext(ctx, "successfully verified connection to Cloud Firestore",
				slog.String("rootCollection", cfg.RootCollection("repositories")),
			)
		}
		pingCancel()
		metaStore = fsStore
		closers = append(closers, fsStore.Close)
	}

	if !cfg.UseInMemoryStore {
		slog.InfoContext(ctx, "connecting to Google Cloud Storage bucket",
			slog.String("bucket", cfg.GCSBucket),
		)
		gcsStore, err := store.NewGCSObjectStorage(ctx, cfg.GCSBucket)
		if err != nil {
			slog.ErrorContext(ctx, "failed to initialize GCSObjectStorage", slog.Any("error", err))
			os.Exit(1)
		}
		objStore = gcsStore
		closers = append(closers, gcsStore.Close)
	} else {
		slog.InfoContext(ctx, "using local packfile object storage (local/dev mode)",
			slog.String("localGcsDir", cfg.LocalGCSDir),
		)
		localObj, err := store.NewLocalObjectStorage(cfg.LocalGCSDir)
		if err != nil {
			slog.ErrorContext(ctx, "failed to initialize LocalObjectStorage", slog.Any("error", err))
			os.Exit(1)
		}
		objStore = localObj
	}

	syncMgr, err := store.NewSyncManager(
		metaStore,
		objStore,
		cfg.TmpReposDir,
		cfg.MaxTmpCacheMB,
		cfg.CompactionThreshold,
		cfg.WriteLeaseDuration,
	)
	if err != nil {
		slog.ErrorContext(ctx, "failed to initialize SyncManager", slog.Any("error", err))
		os.Exit(1)
	}
	syncMgr.SetPackDeleteGracePeriod(cfg.PackDeleteGracePeriod)

	if !cfg.AllowDevAuth && cfg.IAPAudience == "" && len(cfg.AllowedOIDCAudiences) == 0 {
		slog.WarnContext(ctx, "neither IAP_AUDIENCE nor ALLOWED_OIDC_AUDIENCES is set while ALLOW_DEV_AUTH=false; all authenticated requests will be rejected with 401")
	}
	authn := auth.NewAuthenticatorWithConfig(auth.AuthenticatorConfig{
		IAPAudience:          cfg.IAPAudience,
		AllowedOIDCAudiences: cfg.AllowedOIDCAudiences,
		AllowDevAuth:         cfg.AllowDevAuth,
		DevUserEmail:         cfg.DevUserEmail,
	})
	govEngine := governance.NewEngine(metaStore, nil)
	csrSvc := csr.NewService(metaStore, syncMgr, nil, nil)
	prSvc := pr.NewService(metaStore, syncMgr, govEngine)
	cloudBuildSvc := cloudbuild.NewService(metaStore, syncMgr, cloudbuild.Options{
		GCPProjectID:          cfg.GCPProjectID,
		DefaultRegion:         cfg.CloudBuildRegion,
		DefaultServiceAccount: cfg.CloudBuildServiceAccount,
		BaseURL:               cfg.CloudBuildBaseURL,
		IAPAudience:           cfg.CloudBuildIAPAudience,
	}, nil)

	gitHandler, err := gitserver.NewHTTPHandler(metaStore, syncMgr, authn, cfg.TmpReposDir)
	if err != nil {
		slog.ErrorContext(ctx, "failed to initialize Smart HTTP Git handler", slog.Any("error", err))
		os.Exit(1)
	}
	closers = append(closers, gitHandler.Close)

	gitHandler.SetPreReceiveHook(govEngine.RunPreReceive)
	gitHandler.SetPostReceiveHook(func(repo *store.Repository, repoDir, pusherEmail string, updates []store.RefUpdate) {
		bgCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		prSvc.SyncOpenPullRequestsOnPush(bgCtx, repo.ID, repoDir, pusherEmail, updates)
		cloudBuildSvc.HandlePostReceive(bgCtx, repo, repoDir, pusherEmail, updates)
		govEngine.DispatchWebhooksAsync(repo.ID, "push", pusherEmail, map[string]any{
			"repository": repo,
			"pusher":     pusherEmail,
			"updates":    updates,
		})
	})

	mcpServer := mcp.NewServer(metaStore, syncMgr, prSvc, csrSvc, authn)
	mcpServer.SetTrustedAgentEmails(cfg.TrustedAgentEmails)
	apiServer := api.NewServer(api.RouterConfig{
		GCPProjectID:       cfg.GCPProjectID,
		AllowedCORSOrigins: cfg.AllowedCORSOrigins,
		Meta:               metaStore,
		SyncMgr:            syncMgr,
		PRSvc:              prSvc,
		CSRSvc:             csrSvc,
		CloudBuildSvc:      cloudBuildSvc,
		GovEngine:          govEngine,
		Authn:              authn,
		GitHandler:         gitHandler,
		MCPServer:          mcpServer,
		SPADistDir:         cfg.SPADistDir,
	})

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           apiServer,
		ReadHeaderTimeout: 15 * time.Second,
	}

	go func() {
		ver := version.Current()
		slog.InfoContext(ctx, "jynko-git-server listening",
			slog.String("version", ver.Version),
			slog.String("commit", ver.Commit),
			slog.String("buildId", ver.BuildID),
			slog.String("port", cfg.Port),
			slog.String("tmpReposDir", cfg.TmpReposDir),
			slog.Int64("maxTmpCacheMB", cfg.MaxTmpCacheMB),
			slog.Bool("allowDevAuth", cfg.AllowDevAuth),
			slog.String("spaDistDir", cfg.SPADistDir),
		)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.ErrorContext(ctx, "HTTP server terminated with error", slog.Any("error", err))
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	slog.InfoContext(context.Background(), "jynko-git-server shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
	if err := shutdownTracing(shutdownCtx); err != nil {
		slog.WarnContext(context.Background(), "failed to flush OpenTelemetry traces on shutdown", slog.Any("error", err))
	}
}
