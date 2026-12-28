package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jonathanhecl/diffusionCatalog/internal/adapter/metadata"
	"github.com/jonathanhecl/diffusionCatalog/internal/adapter/ollama"
	"github.com/jonathanhecl/diffusionCatalog/internal/adapter/storage/sqlite"
	"github.com/jonathanhecl/diffusionCatalog/internal/adapter/vision"
	"github.com/jonathanhecl/diffusionCatalog/internal/adapter/web"
	"github.com/jonathanhecl/diffusionCatalog/internal/bootstrap"
	"github.com/jonathanhecl/diffusionCatalog/internal/config"
	"github.com/jonathanhecl/diffusionCatalog/internal/domain"
	"github.com/jonathanhecl/diffusionCatalog/internal/usecase"
)

var (
	appVersion = "dev"
	buildTime  = "unknown"
)

const initialScanDelay = 5 * time.Second

func main() {
	for _, arg := range os.Args[1:] {
		if arg == "-v" || arg == "--version" || arg == "-version" {
			log.Printf("DiffusionCatalog %s (%s)", appVersion, buildTime)
			return
		}
	}

	cfg := config.Load()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	bootRes := bootstrap.EnsureEnvironment(ctx, cfg.MediaDir, cfg.CacheDir, cfg.ForceSetup, cfg.NonInteractive)
	if bootRes.Cleanup != nil {
		defer bootRes.Cleanup()
	}
	if cfg.VisionWorkerURL == "" && bootRes.VisionWorkerURL != "" {
		cfg.VisionWorkerURL = bootRes.VisionWorkerURL
	}

	db, err := sqlite.Open(ctx, cfg.DBPath)
	if err != nil {
		log.Fatalf("failed to initialize sqlite database: %v", err)
	}
	defer db.Close()

	repo := sqlite.NewRepository(db, cfg.DBPath)
	defer repo.Close()

	var visionEngine domain.VisionEngine
	if cfg.VisionWorkerURL != "" {
		visionEngine = vision.NewHTTPWorkerEngine(cfg.VisionWorkerURL)
	} else {
		visionEngine = vision.NewNoopEngine()
	}

	ollamaClient := ollama.NewClient()
	catalogService := usecase.NewCatalogService(cfg.MediaDir, repo, ollamaClient)
	extractor := metadata.NewExtractor()
	scannerService := usecase.NewScannerService(cfg.MediaDir, cfg.CacheDir, repo, extractor, visionEngine)
	scannerService.SetOllamaProvider(ollamaClient)

	authService, err := usecase.NewAuthService(ctx, repo, cfg.AdminUser, cfg.AdminPass)
	if err != nil {
		log.Fatalf("failed to initialize auth service: %v", err)
	}

	server, err := web.NewServer(cfg.MediaDir, cfg.CacheDir, visionEngine.Name(), catalogService, scannerService, authService)
	if err != nil {
		log.Fatalf("failed to initialize web server: %v", err)
	}

	httpServer := &http.Server{
		Addr:              cfg.Addr,
		Handler:           server.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		if strings.Contains(err.Error(), "permission denied") {
			log.Printf("\n[!] Error: Unable to bind to %s (permission denied).\n"+
				"    Note: On Linux, ports below 1024 require root privileges or CAP_NET_BIND_SERVICE.\n"+
				"    To resolve this:\n"+
				"      1) Run with sudo: sudo ./catalogd\n"+
				"      2) Grant capability: sudo setcap 'cap_net_bind_service=+ep' ./catalogd\n"+
				"      3) Change port in %s (e.g. \"port\": 1080 or \"addr\": \":1080\")\n"+
				"      4) Or pass a custom port flag: ./catalogd --port=1080\n\n", cfg.Addr, cfg.ConfigFile)
		}
		log.Fatalf("http server listen error: %v", err)
	}

	webURL := "http://" + cfg.HTTPAddr()
	fmt.Print(formatStartupBanner(webURL, cfg.ConfigFile, cfg.MediaDir, cfg.DBPath))

	go func() {
		if err := httpServer.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("http server error: %v", err)
		}
	}()

	// Run optional demo seeding and folder scanning asynchronously after the web server is listening
	// so the UI is immediately accessible on startup.
	if cfg.SeedDemoIfEmpty || cfg.AutoScanOnBoot {
		go func() {
			if cfg.SeedDemoIfEmpty {
				if err := usecase.SeedDemoFolderIfEmpty(ctx, cfg.MediaDir, cfg.CacheDir, repo, scannerService); err != nil && !errors.Is(err, context.Canceled) {
					log.Printf("warning: demo seed error: %v", err)
				}
			}

			if !cfg.AutoScanOnBoot {
				return
			}

			// Give the initial browser page/asset load a clean I/O window before
			// walking all media roots (which can be slow on encrypted/external disks).
			select {
			case <-time.After(initialScanDelay):
			case <-ctx.Done():
				return
			}

			if cfg.AutoScanInterval > 0 {
				log.Printf("[SCAN] Background media folder auto-sync active (interval: %v)", cfg.AutoScanInterval)
			}

			// Initial scan on startup (defer while the user is actively loading the web UI)
			if err := scannerService.WaitForWebIdle(ctx); err != nil {
				return
			}
			scanStart := time.Now()
			if _, err := scannerService.Scan(ctx); err != nil && !errors.Is(err, context.Canceled) {
				log.Printf("warning: initial background scan error: %v", err)
			}
			lastScanDuration := time.Since(scanStart)

			if cfg.AutoScanInterval <= 0 {
				return
			}

			for {
				// Slow disks (encrypted/external volumes) can take much longer than the
				// configured interval to walk all media. Never run scans back-to-back:
				// leave at least as much idle time as the previous scan took.
				waitFor := cfg.AutoScanInterval
				if lastScanDuration > waitFor {
					waitFor = lastScanDuration
				}
				timer := time.NewTimer(waitFor)
				select {
				case <-ctx.Done():
					timer.Stop()
					return
				case <-timer.C:
				}
				if !scannerService.IsScanning() {
					if err := scannerService.WaitForWebIdle(ctx); err != nil {
						return
					}
					scanStart = time.Now()
					if _, err := scannerService.Scan(ctx); err != nil && !errors.Is(err, context.Canceled) {
						log.Printf("warning: periodic background scan error: %v", err)
					}
					lastScanDuration = time.Since(scanStart)
				}
			}
		}()
	}

	<-ctx.Done()
	log.Println("Shutting down DiffusionCatalog...")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		log.Printf("http shutdown error: %v", err)
	}
	log.Println("DiffusionCatalog stopped cleanly.")
}

func formatStartupBanner(webURL, configFile, mediaDir, dbPath string) string {
	return fmt.Sprintf("\n"+
		"================================================================\n"+
		"  DiffusionCatalog Web UI\n"+
		"  ➜  %s\n"+
		"----------------------------------------------------------------\n"+
		"  config : %s\n"+
		"  media  : %s\n"+
		"  db     : %s\n"+
		"================================================================\n\n",
		strings.TrimSpace(webURL), configFile, mediaDir, dbPath)
}
