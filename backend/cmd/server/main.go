package main

import (
	"context"
	"log"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"sni-gateway/internal/accesscontrol"
	"sni-gateway/internal/api"
	"sni-gateway/internal/catalog"
	"sni-gateway/internal/config"
	"sni-gateway/internal/db"
	"sni-gateway/internal/docker"
	"sni-gateway/internal/gateway"
	"sni-gateway/internal/services"

	"github.com/joho/godotenv"
)

func main() {
	_ = godotenv.Load()

	cfg := config.Load()
	if err := catalog.LoadCache(cfg.ProviderCatalogPath); err != nil {
		log.Printf("Provider catalog cache unavailable; using bundled data: %v", err)
	}
	updateInterval, err := time.ParseDuration(cfg.ProviderCatalogUpdateInterval)
	if err != nil {
		log.Fatalf("Invalid PROVIDER_CATALOG_UPDATE_INTERVAL: %v", err)
	}
	idleTimeout, err := time.ParseDuration(cfg.TLSIdleTimeout)
	if err != nil || idleTimeout <= 0 {
		log.Fatalf("Invalid TLS_IDLE_TIMEOUT: %q", cfg.TLSIdleTimeout)
	}
	tlsMaxConnections := gateway.DefaultMaxConnections
	if cfg.TLSMaxConnections != "" {
		tlsMaxConnections, err = strconv.Atoi(cfg.TLSMaxConnections)
		if err != nil || tlsMaxConnections <= 0 {
			log.Fatalf("Invalid TLS_MAX_CONNECTIONS %q. Set it to a positive integer.", cfg.TLSMaxConnections)
		}
	}
	ddnsInterval, err := time.ParseDuration(cfg.WireguardDDNSCheckInterval)
	if err != nil || ddnsInterval < 0 {
		log.Fatalf("Invalid WIREGUARD_DDNS_CHECK_INTERVAL: %q", cfg.WireguardDDNSCheckInterval)
	}

	options, err := services.LoadMonitorOptions()
	if err != nil {
		log.Fatal(err)
	}
	if _, err := db.LoadPoolConfig(); err != nil {
		log.Fatal(err)
	}
	ctx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	// Wait for Postgres
	for i := 0; i < 30; i++ {
		if err := db.Init(cfg.DatabaseURL); err == nil {
			break
		} else {
			log.Printf("Waiting for database... (%d/30): %v", i+1, err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
		if i == 29 {
			log.Fatal("Could not connect to database after 30 attempts")
		}
	}

	// Docker client (optional — gracefully degrade if not available)
	dockerClient, err := docker.NewClient(cfg.DockerSocket)
	if err != nil {
		log.Printf("Warning: Docker client unavailable: %v", err)
		log.Printf("Container management features will be disabled.")
	}

	exitMgr := services.NewExitManagerContext(ctx, dockerClient)

	cfgGen, err := services.NewRoutePublisher(cfg.RouteSnapshotPath)
	if err != nil {
		log.Fatalf("Load published routes: %v", err)
	}
	subMgr := services.NewSubscriptionManager(cfgGen)
	restartScheduler := services.NewExitRestartScheduler(exitMgr, cfg.ExitRestartCron)

	subMgr.Start()
	// Both schedulers are drained before closing the database.
	restartScheduler.Start()

	addr := net.JoinHostPort(cfg.AdminBind, cfg.Port)
	log.Printf("SNI Gateway backend starting on %s", addr)

	indexDone := make(chan struct{})
	go func() {
		defer close(indexDone)
		if err := db.IndexInBackground(ctx, cfg.DatabaseURL); err != nil && ctx.Err() == nil {
			log.Printf("Rule search indexes unavailable, continuing with standard search: %v", err)
		}
	}()
	catalogDone := catalog.StartUpdater(ctx, cfg.ProviderCatalogPath, updateInterval)
	geo, policy, geoDone := initAccessControl(ctx, cfg, cfgGen.HasPublishedRoutes())
	monitor := services.NewExitMonitor(options, exitMgr, cfgGen.PublishedExit)
	ingress := &gateway.Server{
		Backup: monitor.Backup,
		Router: cfgGen, Access: policy, HTTPAddr: ":80", TLSAddr: ":443",
		IdleTimeout: idleTimeout, MaxConnections: tlsMaxConnections,
	}
	if err := ingress.Start(ctx); err != nil {
		log.Fatalf("Start SNI ingress: %v", err)
	}
	defer ingress.Close()
	ddnsDone := make(chan struct{})
	go func() {
		defer close(ddnsDone)
		exitMgr.MonitorWireguardDDNS(ctx, ddnsInterval)
	}()
	accessAPI := api.NewAccessHandler(policy, geo, ingress)
	server := api.NewServer(cfg, exitMgr, subMgr, cfgGen, ingress, accessAPI)
	server.SetMonitor(monitor)
	monitorDone, retentionDone := make(chan struct{}), make(chan struct{})
	go func() { defer close(monitorDone); monitor.Run(ctx) }()
	go func() { defer close(retentionDone); db.RunRetention(ctx, options.RetentionDays) }()
	listenErr := make(chan error, 1)
	go func() { listenErr <- server.Listen(addr) }()
	var apiErr error
	select {
	case err := <-listenErr:
		apiErr = err
		stopSignals()
	case <-ctx.Done():
		log.Println("Shutting down API and background schedulers")
		subMgr.Cancel()
		if err := server.Shutdown(); err != nil {
			log.Printf("HTTP shutdown: %v", err)
		}
	}
	stopSignals()
	subMgr.Stop()
	restartScheduler.Stop()
	exitMgr.Wait()
	<-monitorDone
	<-retentionDone
	<-ddnsDone
	<-indexDone
	<-catalogDone
	<-geoDone
	if sqlDB, err := db.DB.DB(); err == nil {
		_ = sqlDB.Close()
	}
	if apiErr != nil {
		log.Fatal(apiErr)
	}
}

func initAccessControl(ctx context.Context, cfg *config.Config, legacy bool) (*accesscontrol.GeoIP, *accesscontrol.Manager, <-chan struct{}) {
	reload, err := time.ParseDuration(cfg.GeoIPReloadInterval)
	if err != nil || reload <= 0 {
		log.Fatal("GEOIP_RELOAD_INTERVAL must be a positive duration")
	}
	maxAge, err := time.ParseDuration(cfg.GeoIPMaxAge)
	if err != nil || maxAge <= 0 {
		log.Fatal("GEOIP_MAX_AGE must be a positive duration")
	}
	autoUpdate, err := strconv.ParseBool(cfg.GeoIPAutoUpdate)
	if err != nil {
		log.Fatal("GEOIP_AUTO_UPDATE must be true or false")
	}
	geo := accesscontrol.NewGeoIP(cfg.GeoIPPath, maxAge, autoUpdate)
	if err := geo.Reload(); err != nil {
		log.Printf("Load country database: %v", err)
	}
	geoDone := make(chan struct{})
	go func() { defer close(geoDone); geo.Run(ctx, reload) }()

	initCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	policy, err := accesscontrol.New(initCtx, accesscontrol.PostgresStore{DB: db.DB}, legacy, geo)
	if err != nil {
		log.Fatalf("Load access-control policy: %v", err)
	}
	switch policy.State().Mode() {
	case "setup_required":
		log.Print("Public forwarding is blocked until access control is configured")
	case "unprotected":
		log.Print("Warning: source access control is disabled for public forwarding")
	}

	return geo, policy, geoDone
}
