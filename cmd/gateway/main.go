package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/amg-rfid/amg-rfid-gateway/internal/antenna"
	"github.com/amg-rfid/amg-rfid-gateway/internal/auth"
	"github.com/amg-rfid/amg-rfid-gateway/internal/autoconfirm"
	cachepkg "github.com/amg-rfid/amg-rfid-gateway/internal/cache"
	"github.com/amg-rfid/amg-rfid-gateway/internal/config"
	"github.com/amg-rfid/amg-rfid-gateway/internal/confirm"
	"github.com/amg-rfid/amg-rfid-gateway/internal/events"
	"github.com/amg-rfid/amg-rfid-gateway/internal/health"
	"github.com/amg-rfid/amg-rfid-gateway/internal/httpclient"
	"github.com/amg-rfid/amg-rfid-gateway/internal/localstore"
	"github.com/amg-rfid/amg-rfid-gateway/internal/logx"
	"github.com/amg-rfid/amg-rfid-gateway/internal/monitoring"
	"github.com/amg-rfid/amg-rfid-gateway/internal/rawtcp"
	"github.com/amg-rfid/amg-rfid-gateway/internal/readingsession"
	syncpkg "github.com/amg-rfid/amg-rfid-gateway/internal/sync"
	"github.com/amg-rfid/amg-rfid-gateway/internal/tui"
	"github.com/amg-rfid/amg-rfid-gateway/internal/verify"
	"github.com/amg-rfid/amg-rfid-gateway/internal/version"
	"github.com/amg-rfid/amg-rfid-gateway/internal/web"
)

const (
	appName   = "AMG RFID Gateway"
	configDir = "./configs"
)

func cacheDBPath(cfg *config.GatewayConfig) string {
	return filepath.Join(cfg.DataPath, "cache.db")
}

type bridgeServerConstructor func(string, tui.HealthMonitor, tui.AntennaProvider) *tui.BridgeServer

func newBridgeServer(cfg *config.GatewayConfig, healthMonitor tui.HealthMonitor, antennaProvider tui.AntennaProvider, constructor bridgeServerConstructor) *tui.BridgeServer {
	return constructor(cfg.SocketPath, healthMonitor, antennaProvider)
}

func main() {
	var configPath string
	flag.StringVar(&configPath, "config", "", "Path to config file (auto-detected if not specified)")
	flag.Parse()

	log.Printf("%s v%s starting...", appName, version.Version)

	// Auto-detect config if not specified
	if configPath == "" {
		detected, err := config.AutoDetectPath()
		if err != nil {
			log.Fatalf("Config not found. Use --config flag or set $GATEWAY_CONFIG.\n%v", err)
		}
		log.Printf("Config auto-detected: %s", detected)
		configPath = detected
	}

	// Load configuration
	cfg, err := loadConfig(configPath)
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
	}

	if err := logx.SetLevel(cfg.LogLevel); err != nil {
		log.Printf("[WARN] %v", err)
	}

	log.Printf("Gateway ID: %s", cfg.GatewayID)
	log.Printf("Company ID: %s", cfg.CompanyID)
	log.Printf("Cloud URL: %s", cfg.CloudURL)
	log.Printf("Antennas: %d", len(cfg.Antennas))

	// Initialize SQLite cache
	dbPath := cacheDBPath(cfg)
	cacheStore, err := cachepkg.NewSQLite(dbPath)
	if err != nil {
		log.Fatalf("Failed to initialize cache: %v", err)
	}
	defer cacheStore.Close()
	log.Println("Cache initialized")

	// Merge repeated reads of one tag into reading sessions before they reach
	// the upload queue; the event bus and stats still see every raw read.
	// Sessions left open by an unclean exit (power cut, SIGKILL, crash) are
	// queued first, closed at their last journaled read; a failure keeps them
	// journaled for the next start.
	if n, err := cacheStore.RecoverOpenSessions(); err != nil {
		log.Printf("Failed to recover open reading sessions: %v", err)
	} else if n > 0 {
		log.Printf("Recovered %d reading session(s) left open by an unclean exit", n)
	}
	sessions := readingsession.New(cacheStore, cfg.ReadingSessionIdle, cfg.ReadingSessionMax).WithJournal(cacheStore)
	sessionsCtx, sessionsCancel := context.WithCancel(context.Background())
	defer sessionsCancel()
	sessionsDone := make(chan struct{})
	go func() {
		sessions.Run(sessionsCtx, time.Second)
		close(sessionsDone)
	}()
	log.Printf("Reading sessions: idle %s, max %s", cfg.ReadingSessionIdle, cfg.ReadingSessionMax)

	// Initialize event bus
	eventBus := events.NewEventBus(1000)
	log.Println("Event bus initialized")

	// Initialize local store
	localStore := localstore.New(cacheStore.GetDB())
	log.Println("Local store initialized")

	// Initialize verifier (with adapter for ToolStore interface)
	toolStoreAdapter := &toolStoreAdapter{store: localStore}
	verifier := verify.NewVerifier(toolStoreAdapter, cfg.Antennas)
	log.Println("Verifier initialized")

	// Load the device credential; tokens are obtained and renewed by the TokenSource
	secret, err := auth.LoadCredentialFile(cfg.GatewayCredentialFile)
	if err != nil {
		log.Fatalf("Failed to load gateway credential file %s: %v", cfg.GatewayCredentialFile, err)
	}
	ts := auth.NewTokenSource(cfg.VPSAPIURL, auth.Credential{GatewayID: cfg.GatewayID, Secret: secret}, nil)

	// Initialize VPS HTTP client with renewable device tokens for protected gateway endpoints
	vpsClient := httpclient.NewVPSClient(cfg.VPSAPIURL, 10*time.Second, ts)
	log.Println("VPS client initialized")

	// Initialize tools sync service
	toolsSync := syncpkg.NewToolsSync(
		vpsClient,
		localStore,
		cfg.CompanyID,
		cfg.SyncToolsInterval,
		cfg.ConfirmationRetryInterval,
	)
	log.Println("Tools sync initialized")

	// Initialize antenna provider (bridge server and web panel)
	antennaProvider := antenna.NewAntennaManagerProvider()

	// Automatic confirmation: the persisted mode (manual when never set) is
	// shared by the auto-confirmer and the panel switch.
	autoMode := &autoconfirm.Mode{}
	if enabled, err := localStore.AutoConfirmEnabled(); err != nil {
		log.Printf("Warning: Failed to load auto-confirm mode, using manual: %v", err)
	} else {
		autoMode.Set(enabled)
	}
	maxPending := 0
	if cfg.MaxPendingConfirmations != nil {
		maxPending = *cfg.MaxPendingConfirmations
	}
	// The tracker sees every read synchronously before the reading sessions
	// and arbitrates every confirm (manual or automatic) of a tag pass.
	tracker := autoconfirm.NewTracker(
		autoconfirm.Config{Idle: cfg.AutoConfirmIdle, MinReads: cfg.AutoConfirmMinReads},
		sessions,
		autoMode,
	)
	// Tags confirmed just before a restart: their first pass is not
	// confirmed again. The warm-up (passes starting within the idle time)
	// applies even when the seed fails.
	startedAt := time.Now()
	tracker.Start(startedAt)
	if err := tracker.SeedRecent(localStore, startedAt); err != nil {
		log.Printf("Warning: Failed to seed recent confirmations (start warm-up still applies): %v", err)
	}
	autoConfirmer := autoconfirm.New(
		tracker,
		eventBus,
		localStore,
		toolStoreAdapter,
		verifier,
		&confirm.Service{Store: localStore, VPS: vpsClient, CompanyID: cfg.CompanyID, MaxPending: maxPending, Claimer: tracker},
	)

	// Initialize web server (if enabled)
	var webServer *web.Server
	if cfg.WebEnabled {
		webServer = web.NewServerWithConfig(
			cfg.WebListenAddr,
			cfg.WebPort,
			eventBus,
			localStore,
			verifier,
			vpsClient,
			cfg.CompanyID,
			cfg,
		)
		// A successful tag assignment refreshes tools/kanbans right away
		webServer.SetSyncTrigger(toolsSync)
		webServer.SetAntennaProvider(antennaProvider)
		webServer.SetAutoConfirmMode(autoMode)
		webServer.SetConfirmClaimer(tracker)
		log.Printf("Web server initialized on %s:%d", cfg.WebListenAddr, cfg.WebPort)
	}

	// Initialize sync engine
	syncConfig := syncpkg.EngineConfig{
		GatewayID:    cfg.GatewayID,
		CompanyID:    cfg.CompanyID,
		SyncInterval: cfg.SyncInterval,
		BatchSize:    cfg.BatchSize,
		MaxRetries:   cfg.MaxRetries,
	}
	// Raw readings are uploaded over HTTPS (POST /api/v1/gateway/sync) with the device token
	syncEngine := syncpkg.NewEngine(cacheStore, vpsClient, syncConfig)

	// Initialize health monitor
	healthMonitor := health.NewMonitor(cfg.GatewayID, cfg.CompanyID, version.Version, cacheStore, syncEngine)

	// Initialize metrics
	metricsCollector := monitoring.NewMetrics(cacheStore, syncEngine)

	// Initialize and start bridge server for TUI
	bridgeServer := newBridgeServer(cfg, healthMonitor, antennaProvider, tui.NewBridgeServer)
	bridgeCtx, bridgeCancel := context.WithCancel(context.Background())
	defer bridgeCancel()

	if err := bridgeServer.Start(bridgeCtx); err != nil {
		log.Printf("Warning: Failed to start bridge server: %v", err)
	} else {
		log.Println("Bridge server started for TUI communication")
	}

	// Start antenna goroutines with context for cancellation
	antennaCtx, antennaCancel := context.WithCancel(context.Background())
	defer antennaCancel()

	// Reads of an EPC missing from the local map ask for a tools sync (at
	// most one a minute) before reaching the tracker.
	readPath := syncpkg.NewUnknownEPCTrigger(tracker, localStore, toolsSync)

	var antennaWg sync.WaitGroup
	for _, ant := range cfg.Antennas {
		if !ant.Enabled {
			log.Printf("Antenna %s is disabled, skipping", ant.ID)
			continue
		}

		antennaWg.Add(1)
		go func(antenna config.AntennaConfig) {
			defer antennaWg.Done()
			runAntennaWithReconnect(antennaCtx, antenna, readPath, healthMonitor, cfg, antennaProvider, eventBus)
		}(ant)
	}

	// Start sync engine
	syncEngine.Start()
	log.Println("Sync engine started")

	// Start health monitor
	healthMonitor.Start()
	log.Println("Health monitor started")

	// Start tools sync service
	toolsSyncCtx, toolsSyncCancel := context.WithCancel(context.Background())
	defer toolsSyncCancel()
	if err := toolsSync.Start(toolsSyncCtx); err != nil {
		log.Printf("Warning: Failed to start tools sync: %v", err)
	} else {
		log.Println("Tools sync started")
	}

	// Start the auto-confirmer (independent of the web server)
	autoConfirmCtx, autoConfirmCancel := context.WithCancel(context.Background())
	defer autoConfirmCancel()
	autoConfirmDone := make(chan struct{})
	go func() {
		defer close(autoConfirmDone)
		autoConfirmer.Run(autoConfirmCtx)
	}()
	log.Printf("Auto-confirmer started (automatic: %v, idle %v, min reads %d)", autoMode.Enabled(), cfg.AutoConfirmIdle, cfg.AutoConfirmMinReads)

	// Start web server (if enabled)
	if webServer != nil {
		webCtx, webCancel := context.WithCancel(context.Background())
		defer webCancel()
		if err := webServer.Start(webCtx); err != nil {
			log.Printf("Warning: Failed to start web server: %v", err)
		} else {
			log.Printf("Web server started on %s:%d", cfg.WebListenAddr, cfg.WebPort)
		}
	}

	// Start HTTP server for health and metrics
	go startHTTPServer(cfg.HealthListenAddr, cfg.HealthPort, healthMonitor, metricsCollector)
	log.Printf("HTTP server started on %s", healthServerAddress(cfg.HealthListenAddr, cfg.HealthPort))

	// Wait for interrupt signal
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	log.Println("Gateway running. Press Ctrl+C to stop.")
	<-sigCh

	log.Println("Shutting down...")

	// Graceful shutdown
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Stop components
	syncEngine.Stop()
	healthMonitor.Stop()

	// Stop the auto-confirmer before tools sync
	autoConfirmCancel()
	<-autoConfirmDone
	log.Println("Auto-confirmer stopped")

	// Stop tools sync
	toolsSync.Stop()
	log.Println("Tools sync stopped")

	// Stop web server (if enabled)
	if webServer != nil {
		if err := webServer.Stop(ctx); err != nil {
			log.Printf("Warning: Error stopping web server: %v", err)
		}
		log.Println("Web server stopped")
	}

	// Stop bridge server
	bridgeCancel()
	if err := bridgeServer.Stop(); err != nil {
		log.Printf("Warning: Error stopping bridge server: %v", err)
	}

	// Cancel antenna context to signal goroutines to stop
	antennaCancel()

	// Wait for antennas to finish
	done := make(chan struct{})
	go func() {
		antennaWg.Wait()
		close(done)
	}()

	select {
	case <-done:
		log.Println("All antennas stopped")
	case <-ctx.Done():
		log.Println("Shutdown timeout, forcing exit")
	}

	// Antennas are stopped: queue the reading sessions still open.
	sessionsCancel()
	select {
	case <-sessionsDone:
	case <-ctx.Done():
		log.Println("Shutdown timeout while stopping reading sessions")
	}
	if err := readingsession.ShutdownQueue(sessions, cacheStore); err != nil {
		log.Printf("Warning: failed to queue open reading sessions: %v", err)
	} else {
		log.Println("Open reading sessions queued")
	}

	log.Println("Gateway stopped")
}

// The tools sync reaches the kanban cache through optional interfaces; these
// assertions make sure the production types really provide them.
var (
	_ syncpkg.KanbanStore   = (*localstore.LocalStore)(nil)
	_ syncpkg.KanbanFetcher = (*httpclient.VPSClient)(nil)
)

// toolStoreAdapter wraps localstore to implement verify.ToolStore interface
// Maps normalized schema data (tool_tags JOIN tools) to verify.Tool.
type toolStoreAdapter struct {
	store *localstore.LocalStore
}

// GetToolByUII implements verify.ToolStore interface.
// Performs normalized schema lookup: loads tag data from tool_tags and
// master data from tools, merging them into verify.Tool.
func (a *toolStoreAdapter) GetToolByUII(uii string) (*verify.Tool, error) {
	// 1. Load tag data from tool_tags (per-tag state: location, status, kanban_zone)
	tag, err := a.store.GetToolTagByUII(uii)
	if err != nil {
		return nil, err
	}
	if tag == nil {
		return nil, nil
	}

	// 2. Load master data from tools (SKU-level: name, default_destination)
	var master *localstore.ToolRecord
	if tag.ToolID > 0 {
		var masterErr error
		master, masterErr = a.store.GetToolRecordByID(tag.ToolID)
		if masterErr != nil {
			// Log the error but don't fail - tool tag data is sufficient for operation
			log.Printf("[toolStoreAdapter] Failed to load master record for tool_id=%d, uii=%s: %v", tag.ToolID, uii, masterErr)
		}
	}

	// 3. Merge into verify.Tool (normalized view)
	// Adapter boundary: nil -> ""
	tool := &verify.Tool{
		ID:         tag.ID,
		ToolID:     tag.ToolID,
		UII:        tag.UII,
		Location:   "",
		Status:     tag.Status,
		KanbanZone: tag.KanbanZone,
	}

	// Map nil Location to empty string for backward compatibility
	if tag.Location != nil {
		tool.Location = *tag.Location
	}

	// Add master data if available
	if master != nil {
		tool.SKU = master.SKU
		tool.Name = master.Name
		tool.DefaultDestination = master.DefaultDestination
	}

	return tool, nil
}

// loadConfig loads configuration from file or environment
func loadConfig(path string) (*config.GatewayConfig, error) {
	// Try to load from file first
	if _, err := os.Stat(path); err == nil {
		cfg, err := config.LoadFromYAML(path)
		if err != nil {
			return nil, fmt.Errorf("failed to load config from %s: %w", path, err)
		}
		if err := cfg.Validate(); err != nil {
			return nil, fmt.Errorf("configuration validation failed: %w", err)
		}
		if unknown := cfg.UnknownRootKeys(); len(unknown) > 0 {
			log.Printf("WARNING: config ignores unknown root keys: %s", strings.Join(unknown, ", "))
		}
		return cfg, nil
	}

	// Fall back to environment variables
	log.Println("Loading configuration from environment variables")
	cfg := config.LoadFromEnv()

	// Validate
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("configuration validation failed: %w", err)
	}

	return cfg, nil
}

// getConn retrieves the underlying net.Conn from a rawtcp.Client
// This is needed to pass to the AntennaManager for data reading.
type connGetter interface {
	GetConn() net.Conn
}

// runAntenna runs a single antenna client using AntennaManager. It reports
// whether the reader connected; logAttempt false keeps a failed connect quiet.
func runAntenna(ctx context.Context, antennaCfg config.AntennaConfig, store antenna.Cache, monitor *health.Monitor, gwCfg *config.GatewayConfig, antennaProvider *antenna.AntennaManagerProvider, eventBus *events.EventBus, logAttempt bool) bool {
	if logAttempt {
		log.Printf("Starting antenna %s at %s:%d", antennaCfg.ID, antennaCfg.IP, antennaCfg.Port)
	}

	// Update health status as connecting
	monitor.UpdateAntennaStatus(antennaCfg.ID, false)

	client := rawtcp.NewClient(antennaCfg.IP, antennaCfg.Port)

	// Connect to antenna
	if err := client.Connect(); err != nil {
		if logAttempt {
			log.Printf("Antenna %s failed to connect: %v", antennaCfg.ID, err)
		}
		return false
	}

	// Get the underlying connection for the manager
	var conn net.Conn
	if cg, ok := interface{}(client).(connGetter); ok {
		conn = cg.GetConn()
	}

	// Update health status as connected
	monitor.UpdateAntennaStatus(antennaCfg.ID, true)
	log.Printf("Antenna %s connected", antennaCfg.ID)

	// Create and start AntennaManager
	manager := antenna.NewAntennaManager(client, antennaCfg, gwCfg, store)

	// Set the connection for data reading
	manager.SetConn(conn)

	// Wire event bus for tag detection events
	if eventBus != nil {
		manager.SetEventBus(eventBus)
	}

	// Add manager to provider for TUI access
	antennaProvider.AddManager(manager)

	// Start the manager (this blocks until connection drops or context cancelled)
	if err := manager.Start(ctx); err != nil {
		log.Printf("Antenna %s manager failed to start: %v", antennaCfg.ID, err)
		client.Disconnect()
		return false
	}

	// Wait for manager to stop
	<-manager.Done()

	client.Disconnect()

	// Update health status as disconnected
	monitor.UpdateAntennaStatus(antennaCfg.ID, false)
	log.Printf("Antenna %s stopped", antennaCfg.ID)
	return true
}

// reconnectLogEvery is how often an attempt is logged once the backoff is at
// its max: a reader down for a day would otherwise log every attempt.
const reconnectLogEvery = 20

// runAntennaWithReconnect wraps runAntenna with exponential backoff reconnection.
// Reconnects on connection loss with backoff: 1s → 2s → 4s → 8s → 16s → 30s (max)
func runAntennaWithReconnect(ctx context.Context, antennaCfg config.AntennaConfig, store antenna.Cache, monitor *health.Monitor, gwCfg *config.GatewayConfig, antennaProvider *antenna.AntennaManagerProvider, eventBus *events.EventBus) {
	run := func(ctx context.Context, logAttempt bool) bool {
		return runAntenna(ctx, antennaCfg, store, monitor, gwCfg, antennaProvider, eventBus, logAttempt)
	}
	wait := func(ctx context.Context, d time.Duration) bool {
		select {
		case <-time.After(d):
			return true
		case <-ctx.Done():
			return false
		}
	}
	reconnectLoop(ctx, antennaCfg.ID, gwCfg.ReconnectInitialBackoff, gwCfg.ReconnectMaxBackoff, run, wait)
}

// reconnectLoop runs the antenna until ctx is cancelled. run reports whether
// it connected; a connect resets the backoff. While the backoff grows every
// attempt is logged; at the max only one in reconnectLogEvery is.
func reconnectLoop(ctx context.Context, antennaID string, initialBackoff, maxBackoff time.Duration,
	run func(ctx context.Context, logAttempt bool) bool, wait func(ctx context.Context, d time.Duration) bool) {
	attempt := 0
	logAttempt := true

	for {
		select {
		case <-ctx.Done():
			log.Printf("Antenna %s: reconnection loop cancelled", antennaID)
			return
		default:
		}

		// Run the antenna (this blocks until connection drops or context cancelled)
		if run(ctx, logAttempt) {
			if attempt > 0 {
				log.Printf("Antenna %s: reconnected after %d attempts", antennaID, attempt)
			}
			attempt = 0
		}

		// Check if context was cancelled
		select {
		case <-ctx.Done():
			return
		default:
		}

		// Connection dropped, calculate backoff
		backoff := calculateBackoff(attempt, initialBackoff, maxBackoff)
		attempt++
		logAttempt = backoff < maxBackoff || attempt%reconnectLogEvery == 0

		if logAttempt {
			log.Printf("Antenna %s: connection lost, reconnecting in %v (attempt %d)",
				antennaID, backoff, attempt)
		}

		// Wait for backoff duration or context cancellation
		if !wait(ctx, backoff) {
			log.Printf("Antenna %s: reconnection cancelled during backoff", antennaID)
			return
		}
	}
}

// calculateBackoff calculates exponential backoff duration.
// Sequence: initial → initial×2 → initial×4 → ... → max. It doubles step by
// step and stops at max, so a large attempt count cannot overflow the shift.
func calculateBackoff(attempt int, initialBackoff, maxBackoff time.Duration) time.Duration {
	backoff := initialBackoff
	for i := 0; i < attempt && backoff < maxBackoff; i++ {
		backoff *= 2
	}

	// Cap at max backoff
	if backoff > maxBackoff {
		backoff = maxBackoff
	}

	return backoff
}

// isRetryableError returns true if the error indicates a retryable connection failure.
func isRetryableError(err error) bool {
	if err == nil {
		return false
	}

	errStr := err.Error()
	retryablePatterns := []string{
		"connection refused",
		"connection reset",
		"timeout",
		"broken pipe",
		"network is unreachable",
		"no route to host",
		"i/o timeout",
		"EOF",
	}

	for _, pattern := range retryablePatterns {
		if containsString(errStr, pattern) {
			return true
		}
	}

	return false
}

// containsString checks if a string contains a substring (case-insensitive)
func containsString(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(substr) == 0 ||
		(s[:len(substr)] == substr || s[len(s)-len(substr):] == substr ||
			findSubstring(s, substr)))
}

// findSubstring searches for substring in string
func findSubstring(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

// healthServerAddress returns the listener address for health and metrics endpoints.
func healthServerAddress(listenAddr string, port int) string {
	return net.JoinHostPort(listenAddr, strconv.Itoa(port))
}

// startHTTPServer starts the HTTP server for health and metrics endpoints.
func startHTTPServer(listenAddr string, port int, monitor *health.Monitor, metrics *monitoring.Metrics) {
	mux := http.NewServeMux()

	// Health endpoint
	mux.Handle("/health", health.HealthHandler(monitor))

	// Metrics endpoint
	mux.Handle("/metrics", monitoring.MetricsHandler(metrics))

	// Simple status endpoint
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		fmt.Fprintf(w, `{"status": "ok", "version": "%s"}`, version.Version)
	})

	server := &http.Server{
		Addr:    healthServerAddress(listenAddr, port),
		Handler: mux,
	}

	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Printf("HTTP server error: %v", err)
	}
}
