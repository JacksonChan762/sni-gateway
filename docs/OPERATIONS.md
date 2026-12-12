# SNI Gateway operations

[Installation](../README.md) · [繁體中文](OPERATIONS.zh-TW.md) · [API](API.md) · [Updates and backups](UPDATES.md)

## VPN exits and providers

Provider credentials depend on the provider and protocol: OpenVPN may require service credentials and client certificates; WireGuard requires a private key and, where applicable, a tunnel address and preshared key. The UI shows the required fields.

For automatic provider selection, a selected city determines the endpoint filter; otherwise the country is used. Each connection measures up to four candidate endpoints from container startup through a successful public-IP probe. It selects the fastest successful candidate and tries another successful candidate if the final connection fails. Each trial’s public-IP probe allows up to 40 seconds, with a five-minute limit for the overall connection process. Only the sampled candidates are compared. **Restart** repeats selection; **Check status** only probes the current endpoint. The displayed public IP is the measured VPN exit address, which can differ from the catalog endpoint IP.

WireGuard environment YAML and OpenVPN YAML exports are application import/export formats, not standalone Compose files. See the [API reference](API.md) for request examples.

### Use a DDNS hostname for a WireGuard exit

SNI Gateway connects as a WireGuard client to your VPN server. Choose the custom provider and import your client profile (for example, `wg0.conf`) with this line in `[Peer]`.

```ini
Endpoint = vpn.example.com:51820
```

Use a DDNS hostname that resolves to an address the exit container can reach, and set the port to the server's WireGuard UDP port. You can also paste `vpn.example.com:51820` directly into **Endpoint address**. An AAAA-only hostname requires IPv6 connectivity from the exit container. sing-box resolves the peer hostname using the exit container's DNS and can look it up again when initiating a handshake. DNS for traffic sent through the exit goes through the VPN.

The gateway checks active custom WireGuard hostname exits for DNS address changes. When the new DNS answer persists and two VPN probes fail, it attempts one restart of the affected container for that change. The first DNS result after backend startup establishes the comparison baseline. Use **Restart** to retry immediately.

The import preserves `MTU` from `[Interface]` and `PersistentKeepalive` from `[Peer]`. Edit them under **Advanced settings**. An MTU suited to the path can help avoid fragmentation or stalls. Keepalive can keep a NAT mapping open during idle periods.

## Access control

The gateway checks the direct source IP on HTTP and TLS before applying the published domain rules. Optional country filtering uses a local DB-IP Country Lite database. Existing deployments with published routes show an unprotected warning until enforcement is enabled.

[Setup, upgrades and troubleshooting](ACCESS-CONTROL.md)

### Country database and authorization

The backend automatically downloads and updates DB-IP Country Lite without an extra container. Use IP-only, IP and country, or explicitly opt into country-only access. Country-only access is not private authentication and may violate your VPS provider policy. Existing policies are not automatically broadened during upgrade.

## Configuration

The installer creates `.env` on first use. Preserve its credentials when editing optional settings.

| Variable | Default / behavior |
| --- | --- |
| `ADMIN_USERNAME` | `admin` on first install |
| `ADMIN_PASSWORD` | Randomly generated on first install |
| `JWT_SECRET` | Randomly generated on first install |
| `TLS_IDLE_TIMEOUT` | `5m`; closes TLS connections after no traffic in either direction |
| `TLS_MAX_CONNECTIONS` | `2048`; maximum simultaneous TCP/TLS connections across all exits |
| `GEOIP_AUTO_UPDATE` | `true`; download and update the country database automatically |
| `GEOIP_RELOAD_INTERVAL` | `24h` |
| `GEOIP_MAX_AGE` | `1080h` (45 days) |
| `EXIT_RESTART_CRON` | `@every 12h`; use `disabled` to turn off scheduled exit restarts |
| `WIREGUARD_DDNS_CHECK_INTERVAL` | `30s`; set to `0` to disable automatic recovery after DNS changes |
| `PROVIDER_CATALOG_UPDATE_INTERVAL` | `24h` |

Published route snapshots and the downloaded provider catalog file use the `published_routes` volume. PostgreSQL uses `postgres_data`. The backend accesses the Docker socket to create, inspect, and stop exit containers.

## Backend v2 operations

| Optional setting | Default | Meaning |
| --- | --- | --- |
| `DB_MAX_OPEN_CONNS` / `DB_MAX_IDLE_CONNS` | 16 / 4 | Application pool limits. A temporary maintenance connection builds indexes. |
| `DB_CONN_MAX_IDLE_TIME` / `DB_CONN_MAX_LIFETIME` | 5m / 1h | Retire idle and aging connections. |
| `DB_STATEMENT_TIMEOUT` | 60s | Per SQL statement in the application pool. The DSN value takes precedence unless this variable is set. Migrations and concurrent index builds use the DSN. |
| `EXIT_HEALTH_INTERVAL` | 0 | Set at least 30s to check enabled running or unhealthy exits via SOCKS and HTTPS. Probes use api.ipify.org and, on failure, checkip.amazonaws.com. Each service contacted sees the exit IP. |
| `EXIT_AUTO_RECOVER` | false | With health checks enabled, retry a running VPN runtime after three consecutive failed checks. Cooldowns grow from one to 30 minutes. A successful probe resets the backoff. Stopped containers are left alone. |
| `EXIT_FAILOVER` | empty | With health checks enabled, configure one-hop mappings such as `west=east,jp=sg`. A failed initial SOCKS connection can retry once through a published backup with a successful probe within two intervals. This can change the source IP and region. No direct fallback or replay of existing traffic. |
| `HISTORY_RETENTION_DAYS` | 0 | Keep all history. Positive values delete expired exit events and publication history on startup and daily, retaining the latest publication. This does not rotate container logs. |

### Apply configuration changes

After editing `.env`, select the command for the installed image in the original project directory. Confirm the image is already present. Recreating the backend interrupts connections.

```bash
# Source builds
SNI_GATEWAY_IMAGE=sni-gateway-local:dev docker compose up -d --no-deps --no-build --pull never --wait backend
```

Use the following command only for a release image.

```bash
docker compose up -d --no-deps --no-build --pull never --wait backend
```

Start with `EXIT_HEALTH_INTERVAL=60s` alone. Review the probes before enabling automatic recovery or failover. Both require periodic checks. Retention accepts 0–36,500 days. Back up before setting a positive value because pruning begins on startup.

## Operations

```bash
# Check for updates without changing the deployment
./sni-gateway.sh update --check

# Inspect the application and a VPN exit (replace EXIT_NAME)
docker compose ps
docker compose logs --tail=100 backend
docker logs --tail=100 singbox-EXIT_NAME
```

To stop the managed exits and Compose stack, run `./scripts/stop.sh` separately.

The updater preserves database and route volumes. Existing VPN containers keep their current runtime image until restarted; use **Restart** in the UI after an image update. See [application updates](UPDATES.md) for unattended updates, backups, and recovery.

If Docker reports permission denied for its socket, check `docker info` and your current session's group membership. After an administrator grants Docker access, start a new login session so the group change takes effect. If the application is healthy but HTTPS fails, inspect the exit logs and use **Check status**; DNS or tunnel timeouts can prevent forwarding even while the container is running.

## Search performance and monitoring

After migration the backend creates indexes for exit lookups, cursor pagination, subscription replacement and trigram pattern searches in the background with `CREATE INDEX CONCURRENTLY`. The GIN pattern index requires `pg_trgm`. If a managed database restricts extensions, its administrator can enable `pg_trgm` and restart the backend. Searches still work without the indexes. The first build uses additional disk space and I/O. If a build is interrupted, check the validity of `idx_rules_exit_id`, `idx_rules_cursor`, `idx_rules_source_cursor`, `idx_rules_subscription` and `idx_rules_pattern_trgm` before rebuilding any invalid index.

The dashboard reads the counts and latest publication in one PostgreSQL statement. On database errors, `GET /api/stats` returns HTTP 503 and the UI marks cached readings as stale.

- **Monitoring.** Scrape `GET /api/metrics` on the admin listener using a current admin bearer JWT. Renew the credential before expiry. Keep it private. Counters include process CPU on Linux, Go memory, connection and byte totals, SQL pool waits, dial failures and failovers. Probe duration measures the complete HTTPS check through the exit. Check probe age alongside success.
- **Pagination.** Request `GET /api/rules?cursor=start&limit=50`. Send the returned `next_cursor` with the same filters until empty. Avoid mixing cursor and page. Existing array and page clients retain their responses. Cursor pages reflect live data, so restart traversal after changing priorities.
- **Subscriptions.** Four different feeds may download concurrently. Each sync publishes only its own rules and required exits over the last published snapshot. Publish renamed exits manually first. Empty or invalid feeds keep previous rules. A drop greater than 50% requires review. Call `POST /api/subscriptions/{id}/sync` to obtain HTTP 409 with counts and a SHA-256 digest. Review the downloaded file before repeating that request with `X-Confirm-Subscription-SHA256` set to the reviewed digest. A changed file requires a new review. The **Sync** dialog also shows the counts and digest. Verify the file before choosing **Replace and publish**. If the initial download fails, retry on the saved subscription.
- **Exit changes.** Before renaming, disabling or removing a published exit, reassign or disable its rules and publish. Check subscriptions that still reference the exit.
- **Route recovery.** In **Publish**, restore the previous routes or select one of the five archived revisions. Check the timestamp and identifier. Referenced exits must still exist with the same name and runtime and be enabled. Saved rules remain unchanged. Back up the entire route volume, including `routes.json.bak` and `routes.json.history/`.
- **Drafts.** Route tests reuse a separate compiled draft for up to 30 seconds. Routing writes invalidate local caches immediately. Pending status uses a digest of routing fields and rechecks external database changes within five minutes. Run a single gateway writer per snapshot volume.
- **Load checks.** CI holds 1,000, 5,000 and 10,000 simultaneous loopback connections against an in-memory echo peer and benchmarks routing through up to 200,000 synthetic rules. Run `SNI_LOAD_TEST=1 go test -v -run TestLoopbackRelayLoad ./internal/gateway` from backend on a dedicated Linux runner with at least 65,536 file descriptors available. The production connection default remains 2,048.

The dashboard shows used TLS slots and the number of connections rejected at capacity since the backend started. Slots include connections waiting for a ClientHello or SOCKS connection. To test a higher limit, set `TLS_MAX_CONNECTIONS=4096` in `.env` and recreate the backend with the matching command above. Allow more than two open descriptors per established TLS connection in the backend process. At 4,096 established connections, the two relay buffers per connection account for about 256 MiB, in addition to socket, runtime, and VPN memory. Measure sustained traffic and bursts before using a higher limit in production.

Public catalog responses are cached locally for five minutes. See [cache limits](CACHE.md) and [subscription confirmation](API.md#synchronize-subscriptions).
