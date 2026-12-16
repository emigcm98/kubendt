package main

//	@title			KubeNDT API
//	@version		1.0
//	@description	REST API for KubeNDT.
//	@BasePath		/

import (
	"context"
	"kubendt/applog"
	"kubendt/auth"
	"kubendt/database"
	docs "kubendt/docs"
	drivers "kubendt/drivers"
	"kubendt/handlers"
	"kubendt/helpers"
	"kubendt/kubeclient"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-contrib/gzip"
	"github.com/gin-gonic/gin"
)

func main() {
	// The database is optional, what an older backend kept moves to the
	// cluster from it.
	database.InitDB()
	helpers.SetDB(database.DB)

	// Initialize Kubernetes client. This is non-fatal: with no kubeconfig the
	// server still starts and serves the endpoints needed to load one; the
	// gate middleware returns 503 for cluster operations until then.
	if err := kubeclient.InitClient(); err != nil {
		applog.Infof("Starting without a Kubernetes connection; load a kubeconfig via the UI/API to begin")
	}

	// What the start does on the cluster waits for a cluster that answers.
	// One that does not is no reason to exit: the UI is served to say so and
	// the work is done the first time the API answers.
	if kubeclient.IsConfigured() {
		if err := kubeclient.CheckCluster(context.Background()); err != nil {
			kubeclient.SetWaiting(true)
			applog.Warnf("The cluster's API does not answer (%v): serving the UI and the health endpoints until it does", err)
		} else {
			startOnCluster()
		}
	}

	// Authentication binds to the cluster's system namespace (the admin, the
	// tokens, the session key), or runs on its own until one is loaded.
	if err := auth.Init(); err != nil {
		applog.Fatalf("Could not initialize authentication: %v", err)
	}

	// Capabilities declare their actions at import time, drivers register here.
	drivers.RegisterAllDrivers()

	// host and schemes are left blank in the annotations so the spec is not tied
	// to one deployment. Swagger UI then uses the page's own origin and protocol
	// (http in dev, https behind nginx). In production SWAGGER_BASE_PATH sets the
	// /api prefix.
	if basePath := os.Getenv("SWAGGER_BASE_PATH"); basePath != "" {
		docs.SwaggerInfo.BasePath = basePath
	}

	// Show the running build version in the Swagger badge instead of the static
	// annotation value, which never changes between releases.
	docs.SwaggerInfo.Version = handlers.AppVersion()

	// gin's own route table at start is for whoever asks for it with GIN_MODE.
	if os.Getenv(gin.EnvGinMode) == "" {
		gin.SetMode(gin.ReleaseMode)
	}
	router := gin.New()
	router.Use(handlers.RequestLog(), handlers.Recover())

	// Skip /shell (websocket) and */export (ZIPs are already compressed).
	router.Use(gzip.Gzip(
		gzip.DefaultCompression,
		gzip.WithExcludedPaths([]string{"/shell"}),
		gzip.WithExcludedPathsRegexs([]string{`.*/export$`}),
	))

	router.MaxMultipartMemory = 2 << 20

	// A wrong value stops the start: falling back would trust somebody the
	// operator meant to leave out.
	proxies, err := trustedProxies(os.Getenv(trustedProxiesEnv))
	if err == nil {
		err = router.SetTrustedProxies(proxies)
	}
	if err != nil {
		applog.Fatalf("%s: %v", trustedProxiesEnv, err)
	}

	// Configure CORS
	allowedOrigins := []string{"http://localhost:3000"}
	if envOrigins := os.Getenv("CORS_ALLOWED_ORIGINS"); envOrigins != "" {
		parts := strings.Split(envOrigins, ",")
		allowedOrigins = []string{}
		for _, part := range parts {
			origin := strings.TrimSpace(part)
			if origin != "" {
				allowedOrigins = append(allowedOrigins, origin)
			}
		}
		if len(allowedOrigins) == 0 {
			allowedOrigins = []string{"http://localhost:3000"}
		}
	}

	router.Use(cors.New(cors.Config{
		AllowOrigins:     allowedOrigins, // Allowed frontend origins
		AllowMethods:     []string{"GET", "POST", "PUT", "DELETE", "OPTIONS", "PATCH"},
		AllowHeaders:     []string{"Origin", "Content-Type", "Authorization"},
		AllowCredentials: true,
		MaxAge:           12 * time.Hour,
	}))

	SetupRoutes(router)

	// Start server on configured port
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	// Graceful shutdown: catch SIGINT/SIGTERM, stop accepting new requests
	// and give in-flight handlers a window to finish. Their `defer release`
	// on the operation lock then runs naturally, combined with the startup
	// wipe above, stale locks should never linger across restarts.
	// No WriteTimeout: deploy/modify/configure can legitimately take minutes.
	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           router,
		ReadHeaderTimeout: 15 * time.Second,
		ReadTimeout:       60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			applog.Fatalf("HTTP server error: %v", err)
		}
	}()
	if _, _, err := helpers.PlatformLinkMTU(); err != nil {
		applog.Warnf("%v, every deploy will fail until it is fixed", err)
	}
	// Pods Kubernetes recreates on its own get their configuration back.
	watchCtx, stopWatch := context.WithCancel(context.Background())
	defer stopWatch()
	kubeclient.WatchCluster(watchCtx)
	if kubeclient.Waiting() {
		go waitForCluster(watchCtx)
	}
	handlers.StartRecoveryWatcher(watchCtx)
	applog.Infof("Pod exec transport: %s", kubeclient.ExecTransport())
	applog.Infof("KubeNDT backend listening on :%s", port)

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	applog.Infof("Shutdown signal received, draining in-flight requests (max 30s)...")
	stopWatch()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		applog.Warnf("Forced shutdown after timeout: %v", err)
	} else {
		applog.Infof("Clean shutdown complete")
	}
}

// startOnCluster is what the backend does on its cluster before serving it.
// A failure of any of these is a warning, they are done again when needed.
func startOnCluster() {
	if err := helpers.RecordActiveCluster(); err != nil {
		applog.Warnf("Could not record active cluster in registry: %v", err)
	}
	if err := helpers.EnsureSystemNamespace(); err != nil {
		applog.Warnf("Could not ensure the system namespace: %v", err)
	}
	// What an older backend kept in its database or on disk moves into
	// the cluster now, so the volume behind them can go.
	if err := helpers.MigrateAllNamespaces(); err != nil {
		applog.Warnf("Could not move the state kept outside the cluster: %v", err)
	}
}

// waitForCluster does the start's work on the cluster the first time its API
// answers, for a start that found it silent.
func waitForCluster(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if kubeclient.CheckCluster(ctx) != nil {
			continue
		}
		startOnCluster()
		// The same end a start on an answering cluster has when the accounts
		// cannot be read.
		if err := auth.Bind(); err != nil {
			applog.Fatalf("Could not initialize authentication: %v", err)
		}
		kubeclient.SetWaiting(false)
		applog.Infof("The cluster's API answers, the backend is bound to it")
		return
	}
}
