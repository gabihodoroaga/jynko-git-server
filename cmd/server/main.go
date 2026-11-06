package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gabrielhodoroaga/git-cloud-server/internal/auth"
	"github.com/gabrielhodoroaga/git-cloud-server/internal/config"
	"github.com/gabrielhodoroaga/git-cloud-server/internal/csr"
	"github.com/gabrielhodoroaga/git-cloud-server/internal/gitserver"
	"github.com/gabrielhodoroaga/git-cloud-server/internal/governance"
	"github.com/gabrielhodoroaga/git-cloud-server/internal/mcp"
	"github.com/gabrielhodoroaga/git-cloud-server/internal/pr"
	"github.com/gabrielhodoroaga/git-cloud-server/internal/store"
	"github.com/gabrielhodoroaga/git-cloud-server/internal/web"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg := config.LoadFromEnv()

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
		log.Printf("[init] using in-memory MetadataStore (local/dev mode)")
		metaStore = store.NewMemoryStore()
	} else {
		log.Printf("[init] connecting to Cloud Firestore (project=%s db=%s)", cfg.GCPProjectID, cfg.FirestoreDatabase)
		fsStore, err := store.NewFirestoreStore(ctx, cfg.GCPProjectID, cfg.FirestoreDatabase)
		if err != nil {
			log.Fatalf("failed to initialize FirestoreStore: %v", err)
		}
		metaStore = fsStore
		closers = append(closers, fsStore.Close)
	}

	if cfg.GCSBucket != "" && !cfg.UseInMemoryStore {
		log.Printf("[init] connecting to Google Cloud Storage bucket gs://%s", cfg.GCSBucket)
		gcsStore, err := store.NewGCSObjectStorage(ctx, cfg.GCSBucket)
		if err != nil {
			log.Fatalf("failed to initialize GCSObjectStorage: %v", err)
		}
		objStore = gcsStore
		closers = append(closers, gcsStore.Close)
	} else {
		log.Printf("[init] using local packfile object storage at %s", cfg.LocalGCSDir)
		localObj, err := store.NewLocalObjectStorage(cfg.LocalGCSDir)
		if err != nil {
			log.Fatalf("failed to initialize LocalObjectStorage: %v", err)
		}
		objStore = localObj
	}

	syncMgr, err := store.NewSyncManager(
		metaStore,
		objStore,
		cfg.TmpReposDir,
		cfg.MaxTmpCacheMB*1024*1024,
		cfg.CompactionThreshold,
		cfg.WriteLeaseDuration,
	)
	if err != nil {
		log.Fatalf("failed to initialize SyncManager: %v", err)
	}

	authn := auth.NewAuthenticator(cfg.IAPAudience, cfg.AllowDevAuth, cfg.DevUserEmail, nil)
	govEngine := governance.NewEngine(metaStore, nil)
	csrSvc := csr.NewService(metaStore, syncMgr, nil, nil)
	prSvc := pr.NewService(metaStore, syncMgr, govEngine)

	gitHandler, err := gitserver.NewHTTPHandler(metaStore, syncMgr, authn, cfg.TmpReposDir)
	if err != nil {
		log.Fatalf("failed to initialize Smart HTTP Git handler: %v", err)
	}
	closers = append(closers, gitHandler.Close)

	gitHandler.SetPreReceiveHook(govEngine.RunPreReceive)
	gitHandler.SetPostReceiveHook(func(repo *store.Repository, repoDir, pusherEmail string, updates []store.RefUpdate) {
		bgCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		prSvc.SyncOpenPullRequestsOnPush(bgCtx, repo.ID, repoDir, pusherEmail, updates)
		govEngine.DispatchWebhooksAsync(repo.ID, "push", pusherEmail, map[string]any{
			"repository": repo,
			"pusher":     pusherEmail,
			"updates":    updates,
		})
	})

	mcpServer := mcp.NewServer(metaStore, syncMgr, prSvc, csrSvc, authn)
	webHandler, err := web.NewHandler(metaStore, syncMgr, prSvc, csrSvc, govEngine, authn)
	if err != nil {
		log.Fatalf("failed to initialize Web UI handler: %v", err)
	}

	rootMux := http.NewServeMux()
	rootMux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	rootMux.Handle("/git/", gitHandler)
	rootMux.Handle("/mcp", mcpServer)
	rootMux.Handle("/mcp/", mcpServer)
	rootMux.Handle("/", webHandler)

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           rootMux,
		ReadHeaderTimeout: 15 * time.Second,
	}

	go func() {
		log.Printf("[git-cloud-server] listening on :%s (tmpReposDir=%s, allowDevAuth=%v)", cfg.Port, cfg.TmpReposDir, cfg.AllowDevAuth)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("HTTP server error: %v", err)
		}
	}()

	<-ctx.Done()
	log.Printf("[git-cloud-server] shutting down...")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}
