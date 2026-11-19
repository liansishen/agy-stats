package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"agy-stats/internal/server"
	"agy-stats/internal/source"
	"agy-stats/internal/syncclient"
	"agy-stats/internal/version"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "push" {
		runPush(os.Args[2:])
		return
	}
	runServe(os.Args[1:])
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envBool(key string, fallback bool) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	if v == "" {
		return fallback
	}
	return v == "1" || v == "true" || v == "yes"
}

func envDuration(key string, fallback time.Duration) time.Duration {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	if d, err := time.ParseDuration(v); err == nil && d > 0 {
		return d
	}
	return fallback
}

func runServe(args []string) {
	fs := flag.NewFlagSet("agy-stats-server", flag.ExitOnError)
	showVersion := fs.Bool("version", false, "Print version information and exit")
	listen := fs.String("listen", envOr("AGY_LISTEN", ":8090"), "HTTP listen address (e.g. 100.x.y.z:8090 or :8090)")
	dbPath := fs.String("db", envOr("AGY_DB", "./agy-stats-server.db"), "SQLite database file path")
	token := fs.String("token", envOr("AGY_TOKEN", ""), "Bearer token for API and Web UI authentication (optional)")
	serverName := fs.String("name", envOr("AGY_SERVER_NAME", "Homeserver"), "Server display name shown in Web UI")

	localDataDir := fs.String("local-data-dir", envOr("AGY_LOCAL_DATA_DIR", ""), "Optional local Antigravity CLI data dir to directly ingest on this server host")
	localDeviceID := fs.String("local-device-id", envOr("AGY_LOCAL_DEVICE_ID", ""), "Optional device ID override for local direct ingestion")
	localDeviceName := fs.String("local-device-name", envOr("AGY_LOCAL_DEVICE_NAME", "Homeserver"), "Device display name for local direct ingestion")
	localInterval := fs.Duration("local-scan-interval", envDuration("AGY_LOCAL_SCAN_INTERVAL", 30*time.Second), "Scan interval for local direct ingestion")
	localSyncMeta := fs.Bool("local-sync-metadata", envBool("AGY_LOCAL_SYNC_METADATA", true), "Include conversation title and workspace path in local direct ingestion")
	_ = fs.Parse(args)

	if *showVersion {
		fmt.Printf("agy-stats-server %s (commit=%s, date=%s)\n", version.Version, version.Commit, version.Date)
		return
	}

	db, err := server.OpenDB(*dbPath)
	if err != nil {
		log.Fatalf("open db %s: %v", *dbPath, err)
	}
	defer db.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if dir := strings.TrimSpace(*localDataDir); dir != "" {
		ingester := server.NewLocalIngester(db, server.LocalIngesterConfig{
			DataDir:      dir,
			DeviceID:     *localDeviceID,
			DeviceName:   *localDeviceName,
			Interval:     *localInterval,
			SyncMetadata: *localSyncMeta,
		})
		go ingester.Run(ctx)
		log.Printf("local direct ingestion enabled: dir=%s device=%s interval=%s", dir, *localDeviceName, *localInterval)
	}

	handler := server.NewHandler(db, server.ServerConfig{
		Token:      *token,
		ServerName: *serverName,
	})

	httpSrv := &http.Server{
		Addr:              *listen,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutCtx)
	}()

	authMode := "disabled (Tailnet-only)"
	if strings.TrimSpace(*token) != "" {
		authMode = "bearer token enabled"
	}
	log.Printf("agy-stats-server %s listening on http://%s (db=%s, auth=%s)", version.Summary(), *listen, *dbPath, authMode)
	if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("listen failed: %v", err)
	}
	log.Printf("agy-stats-server stopped cleanly")
}

func runPush(args []string) {
	fs := flag.NewFlagSet("agy-stats-server push", flag.ExitOnError)
	serverURL := fs.String("server", envOr("AGY_SERVER_URL", ""), "Aggregation server URL (e.g. http://100.x.y.z:8090)")
	token := fs.String("token", envOr("AGY_TOKEN", ""), "Bearer token for authentication")
	dataDir := fs.String("data-dir", envOr("AGY_DATA_DIR", source.DefaultDataDir()), "Local Antigravity CLI data dir")
	deviceID := fs.String("device-id", envOr("AGY_DEVICE_ID", ""), "Optional device ID override")
	deviceName := fs.String("device-name", envOr("AGY_DEVICE_NAME", ""), "Device display name (defaults to hostname)")
	syncMeta := fs.Bool("sync-metadata", envBool("AGY_SYNC_METADATA", true), "Include conversation title and workspace path")
	_ = fs.Parse(args)

	if strings.TrimSpace(*serverURL) == "" {
		fmt.Fprintln(os.Stderr, "error: -server (or AGY_SERVER_URL) is required")
		os.Exit(2)
	}

	st := source.NewStore(*dataDir)
	st.SetCachePath("")
	snap, err := st.Sync()
	if err != nil {
		log.Fatalf("scan %s failed: %v", *dataDir, err)
	}

	devID := strings.TrimSpace(*deviceID)
	if devID == "" {
		devID = source.ReadInstallationID(*dataDir)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	updated, err := syncclient.PushOnce(ctx, *serverURL, *token, devID, *deviceName, *syncMeta, snap.Records)
	if err != nil {
		log.Fatalf("push to %s failed: %v", *serverURL, err)
	}
	log.Printf("pushed %d local records (%d new/updated on server %s)", len(snap.Records), updated, *serverURL)
}
