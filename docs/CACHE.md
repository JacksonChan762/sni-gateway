# Provider catalog cache and Redis integration plan

[English handbook](OPERATIONS.md) · [繁體中文維運手冊](OPERATIONS.zh-TW.md) · [API](API.md#provider-server-catalog)

**Current release** — A bounded in-process cache serves three authenticated catalog endpoints. Redis is not installed, contacted or configured. Setting a Redis URL alone has no effect. The application works with the existing Compose services and PostgreSQL.

**本版狀態**　只有供應商目錄、地區和伺服器搜尋三個 API 使用本機快取。已預留第二層快取接口，尚未連接 Redis。現有部署無須新增容器、連接埠或環境變數。啟用多實例寫入仍需另行設計協調機制。

## Data ownership

| Data | Authority | Shared cache eligibility |
| --- | --- | --- |
| Provider list, countries, cities and server search pages | Loaded provider catalog | Successful catalog responses only |
| Saved rules, exit credentials, subscriptions, history and access policy | PostgreSQL | Excluded |
| Active routes and rollback | Local immutable table and published snapshot files | Excluded |
| Draft route tests, admission checks, VPN health and failover | Current gateway process | Excluded |

The HTTP layer checks the existing admin JWT before it looks up a response. Cache entries never include the bearer token, headers, raw URL, subscription feed, user VPN profile or private keys. Catalog pages can include **public** server keys and addresses. The gateway continues selecting endpoints from its own loaded catalog.

## Current behavior

- Each process holds at most 128 entries and 4 MiB of response payload. The largest admitted value is 256 KiB. Least recently used entries are evicted first. Expiry is five minutes from insertion, independent of hits.
- Keys use `sni:catalog:v1:<kind>:<sha256>`. The digest includes the catalog source commit, provider, protocol, country, search text, offset and limit with unambiguous length prefixes. A new catalog commit immediately selects a fresh key space. Old entries expire or are evicted.
- A miss runs the original handler. Errors are never inserted. A concurrent catalog refresh that changes the source commit bypasses the write. A restart begins with an empty local cache.
- Use [authenticated metrics](API.md#prometheus-metrics) to compare `sni_catalog_cache_hits_total` and `sni_catalog_cache_misses_total`. The shared-store error count stays at zero in local-only mode. A higher hit ratio alone does not justify operating another service.

## Future Redis adapter

The [cache contract](../backend/internal/catalogcache/cache.go) exposes `Shared.Get` and `Shared.Set`. The [server injection point](../backend/internal/api/providers.go) accepts an implementation before the HTTP listener starts. There is currently no Redis client dependency, production adapter or selectable Redis mode.

1. Add a separately configured, private client and inject it at startup. Give each deployment its own namespace. Support a disabled mode with no connection attempts. Close the client after HTTP handlers drain.
2. Map an absent key to `nil, nil`. Set the value and TTL atomically. Honor the 50 ms context deadline on each operation, bound the connection pool and retries, and reject oversize values before allocating large responses. Keep secrets out of URLs in logs. Restrict the client to its own keys and the minimum commands.
3. Read local memory first. With an adapter, a shared hit refills the local tier. The gateway rejects invalid JSON, unexpected endpoint shapes and mismatched revisions. Shared transport errors trigger a 30-second cooldown. The local catalog remains available. A failed shared write cannot invalidate a successful local response.
4. Exercise the adapter against an isolated Redis instance with expiry, connection loss, timeout, permission failure, malformed values, recovery and two deployment namespaces. Compare latency, memory and actual hit rate against the current local-only mode before enabling it by default.
5. To remove the shared tier, stop injecting it and restart the gateway. Keep the key expiry policy. No global flush or PostgreSQL restore is needed.

Shared catalog caching does not coordinate publication, scheduler ownership or Docker operations. Keep one writer per snapshot volume. Multi-writer deployments need a separate consistency design.

## Verification

Run from the repository root.

```bash
(cd backend && go test -race -count=1 ./internal/catalogcache ./internal/api)
```

The [cache tests](../backend/internal/catalogcache/cache_test.go) use an in-memory test double for shared reads, writes and failure recovery. The [API test](../backend/internal/api/catalog_cache_test.go) checks authentication after a warm hit, error handling and response compatibility. These tests require no Redis server.
