package config

import (
	"os"
	"strconv"
)

type Config struct {
	Port                          string
	AdminBind                     string
	GeoIPPath                     string
	GeoIPReloadInterval           string
	GeoIPMaxAge                   string
	ControlDToken                 string
	ControlDTokenFile             string
	DatabaseURL                   string
	JWTSecret                     string
	AdminUsername                 string
	AdminPassword                 string
	RouteSnapshotPath             string
	DockerSocket                  string
	ExitRestartCron               string
	WireguardDDNSCheckInterval    string
	ProviderCatalogPath           string
	ProviderCatalogUpdateInterval string
	TLSIdleTimeout                string
	TLSMaxConnections             string
}

func Load() *Config {
	return &Config{
		Port:                          getEnv("PORT", "8080"),
		AdminBind:                     getEnv("ADMIN_BIND", "127.0.0.1"),
		GeoIPPath:                     os.Getenv("GEOIP_DATABASE_PATH"),
		GeoIPReloadInterval:           getEnv("GEOIP_RELOAD_INTERVAL", "24h"),
		GeoIPMaxAge:                   getEnv("GEOIP_MAX_AGE", "1080h"),
		ControlDToken:                 os.Getenv("CONTROL_D_API_TOKEN"),
		ControlDTokenFile:             os.Getenv("CONTROL_D_API_TOKEN_FILE"),
		DatabaseURL:                   getEnv("DATABASE_URL", "postgres://sni:sni@postgres:5432/sni_gateway?sslmode=disable"),
		JWTSecret:                     getEnv("JWT_SECRET", "change-me-in-production"),
		AdminUsername:                 getEnv("ADMIN_USERNAME", "admin"),
		AdminPassword:                 getEnv("ADMIN_PASSWORD", "admin"),
		RouteSnapshotPath:             getEnv("ROUTE_SNAPSHOT_PATH", "/var/lib/sni-gateway/routes.json"),
		DockerSocket:                  getEnv("DOCKER_SOCKET", "/var/run/docker.sock"),
		ExitRestartCron:               getEnv("EXIT_RESTART_CRON", getEnv("NIGHTLY_RESTART_EXITS_CRON", "@every 12h")),
		WireguardDDNSCheckInterval:    getEnv("WIREGUARD_DDNS_CHECK_INTERVAL", "30s"),
		ProviderCatalogPath:           getEnv("PROVIDER_CATALOG_PATH", "/var/lib/sni-gateway/providers.json.gz"),
		ProviderCatalogUpdateInterval: getEnv("PROVIDER_CATALOG_UPDATE_INTERVAL", "24h"),
		TLSIdleTimeout:                getEnv("TLS_IDLE_TIMEOUT", "5m"),
		TLSMaxConnections:             os.Getenv("TLS_MAX_CONNECTIONS"),
	}
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}
