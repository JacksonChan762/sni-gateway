# Backend v2 API reference

The admin API listens on `http://127.0.0.1:8080` by default. `GET /health`, `GET /ready` and `POST /api/auth/login` are public. All other `/api/*` endpoints require `Authorization: Bearer <token>`.

```bash
curl -sS -X POST http://127.0.0.1:8080/api/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"YOUR_ADMIN_PASSWORD"}'
```

The returned `token` expires in 24 hours. Supply it as a bearer token, including for metrics. Examples below use `$BASE` for the admin origin and `$TOKEN` for the current token. The installer stores the generated admin password in `.env`. Never commit real credentials or VPN configuration files.

## Provider server catalog

Authenticated `GET /api/providers` lists providers in the cached [Gluetun servers catalog](https://github.com/qdm12/gluetun-servers), protocol counts, countries, and source commit. The catalog checks upstream at startup and daily by default, retaining the last working copy on failed updates. `GET /api/providers/locations` accepts `provider`, `protocol` (`openvpn` or `wireguard`), and optional `country`; it returns country and city counts. The UI selects provider, country, and optional city. sing-box selects a compatible server from this catalog when the exit starts. `GET /api/providers/servers` remains available with `provider`, `protocol`, optional `country` and `query`, and `offset`/`limit` (at most 100). The response contains `total`, `servers`, and `source_commit`. Client credentials, WireGuard interface keys/addresses, and OpenVPN certificates are not part of the catalog.

All three catalog endpoints require authentication, including on cache hits. Only successful catalog JSON responses are cached. Changes to `source_commit` select new cache keys. Errors and unknown providers are never cached. See [catalog cache scope](CACHE.md).

## Exits

`POST /api/exits` uses `runtime: "sing-box"` for both built-in provider and complete custom connections. It is the default when omitted. `protocol` accepts `wireguard`, `openvpn`, `socks5` or `http` (HTTP CONNECT).

For a custom proxy exit, send a complete `proxy` object on creation or replacement. Omit both credentials for anonymous access. Only use trusted private links because the proxy handshake is unencrypted. The authenticated configuration endpoint returns credentials for editing.

```json
{
  "name": "office-proxy",
  "runtime": "sing-box",
  "provider": "custom",
  "protocol": "socks5",
  "enabled": false,
  "proxy": { "server": "proxy.example.org", "port": 1080 }
}
```

Use optional `proxy.username` and `proxy.password` together. The proxy must be reachable from the exit container and support TCP to public IPv4 destinations including 1.1.1.1 on port 443 for DNS over HTTPS. Private destination addresses remain blocked. Only the proxy hostname uses bootstrap DNS.

```json
{
  "name": "us-west",
  "runtime": "sing-box",
  "protocol": "wireguard",
  "provider": "custom",
  "wireguard_endpoint_ip": "vpn.example.com",
  "wireguard_endpoint_port": "51820",
  "wireguard_public_key": "BASE64_PEER_PUBLIC_KEY",
  "wireguard_private_key": "BASE64_CLIENT_PRIVATE_KEY",
  "wireguard_addresses": "10.2.0.2/32",
  "wireguard_allowed_ips": "0.0.0.0/0",
  "wireguard_dns": "9.9.9.9",
  "wireguard_mtu": "1408",
  "wireguard_persistent_keepalive_interval": "25",
  "enabled": true
}
```

For built-in OpenVPN providers, submit `provider`, `country`, optional `city`, `openvpn_user`, and `openvpn_password`. AirVPN and VPN Secure do not require username/password; IVPN account IDs can omit the password. AirVPN, CyberGhost, VPN Secure, and VPN Unlimited also require `openvpn_cert` and `openvpn_key` (PEM text or base64 body). VPN Secure requires `openvpn_key_passphrase` for its encrypted key. The application supplies the provider’s public CA, TLS settings, server and port to sing-box. For built-in WireGuard, submit `wireguard_private_key`; most providers also require `wireguard_addresses` in CIDR format, while Proton VPN and NordVPN use their documented defaults. AirVPN also requires `wireguard_preshared_key`. `auto_server: true` selects provider mode; it is inferred for a provider if no manual endpoint or profile is supplied. The API validates required fields before creating a container. For example:

```json
{
  "name": "proton-nl",
  "runtime": "sing-box",
  "protocol": "openvpn",
  "provider": "protonvpn",
  "country": "Netherlands",
  "openvpn_user": "YOUR_OPENVPN_SERVICE_USERNAME",
  "openvpn_password": "YOUR_OPENVPN_SERVICE_PASSWORD",
  "enabled": true
}
```

For a custom sing-box WireGuard exit, SNI Gateway acts as the VPN client. Provide a private key, peer public key, tunnel address, and the peer's address and UDP port. The existing `wireguard_endpoint_ip` field accepts an IPv4 address, an unbracketed IPv6 address, or a DNS hostname such as a DDNS domain. Put the port in `wireguard_endpoint_port`. The peer must allow `0.0.0.0/0`. `wireguard_preshared_key` is optional.

For a hostname, sing-box uses the exit container's resolver for the peer address and can resolve it again during handshake attempts. `wireguard_dns` controls DNS for traffic routed through the VPN. To retry after a DDNS change, restart the exit with the same stored hostname.

Optional `wireguard_mtu` and `wireguard_persistent_keepalive_interval` values are strings. The MTU is specified in bytes. Keepalive takes an interval in seconds, `"0"`, or `"off"` to disable it. New exits use the sing-box defaults of MTU 1408 and keepalive disabled when these fields are omitted. Send an empty string for either field to reset it to its default when updating an exit.

Custom OpenVPN accepts a complete portable `.ovpn` profile in `openvpn_profile`. Include the CA and any required client certificate and key inline. External file references and unsupported directives return validation errors.

```json
{
  "name": "office-vpn",
  "runtime": "sing-box",
  "protocol": "openvpn",
  "provider": "custom",
  "openvpn_profile": "client\nproto udp\nremote vpn.example.com 1194\nremote-cert-tls server\n<ca>\n-----BEGIN CERTIFICATE-----\n...\n-----END CERTIFICATE-----\n</ca>\n",
  "openvpn_user": "YOUR_USERNAME",
  "openvpn_password": "YOUR_PASSWORD",
  "enabled": true
}
```

The `config_yaml` import/export format is also accepted. WireGuard uses a `services.singbox.environment` list of `WIREGUARD_*` variables. Set the peer address or hostname in `WIREGUARD_ENDPOINT_IP` and the optional tuning settings in `WIREGUARD_MTU` and `WIREGUARD_PERSISTENT_KEEPALIVE_INTERVAL`. OpenVPN export uses top-level profile or provider credentials, `runtime`, and location fields. Use this application format for importing and exporting exit settings. The config endpoint returns secrets and should be handled accordingly.

| Endpoint | Purpose |
| --- | --- |
| `GET /api/exits` | List exits without secrets |
| `POST /api/exits` | Create an exit and start it if enabled |
| `PUT /api/exits/:id` | Update and reconcile an exit |
| `DELETE /api/exits/:id` | Delete an unused exit |
| `POST /api/exits/:id/start` | Start an enabled exit |
| `POST /api/exits/:id/stop` | Stop an exit |
| `POST /api/exits/:id/restart` | Recreate an enabled exit |
| `POST /api/exits/stop-all` | Stop every exit |
| `GET /api/exits/:id/status` | Check the container and VPN public IP |
| `POST /api/exits/:id/test` | Perform the same connection check |
| `GET /api/exits/:id/logs` | Return sing-box logs; legacy Gluetun exits retain their old logs until converted |
| `GET /api/exits/:id/config` | Return configuration including secrets; handle carefully |

An explicit `"enabled": false` is preserved when creating an exit, subscription, manual rule or mixed rule batch. A disabled exit does not start. A disabled subscription does not download.

Before renaming, disabling or removing a referenced exit, move its rules to another exit or disable them, then publish. The live snapshot includes lower-priority rules that another change could reveal. Protected operations return HTTP 409 while the published reference remains. A delete with active database dependencies still returns HTTP 400 with counts. Runtime failures during create or update include `saved`, `stage` and `code`. If cleanup fails, inspect the retained `exit_id` before retrying.

Starting an exit probes its public IP through the sing-box SOCKS listener. A successful probe records `status: "running"` and `public_ip`. A failed probe preserves the exit as `status: "unhealthy"` so its logs can be inspected and the connection retried. `POST /api/exits/:id/start` and `/restart` return the resulting status and public IP. For automatic server selection, provide a country, a city, or both. When a city is set, server selection ignores the country; the country only filters cities in the picker. Every connection tests up to four distinct catalog endpoints through the VPN and records the one with the shortest successful connect-and-public-IP probe as `endpoint_ip`. The previously chosen endpoint remains eligible and can win again. The catalog holds VPN endpoint IPs from Gluetun servers data and checks upstream daily; `public_ip` is measured through the connected VPN.

The trial time covers container startup through the successful public-IP probe. Each candidate has a 40-second probe deadline, with a five-minute overall connection deadline. If more than four endpoints match, four are sampled and the fastest successful sample is chosen. If the first choice fails on final connection, another successful sample is tried. `GET /api/exits/:id/status` and `POST /api/exits/:id/test` probe the current connection. Automatic provider exits keep the chosen catalog endpoint until `/restart` reruns endpoint selection.

Older Gluetun and relay-based exits remain in the database during migration. Edit one with valid provider credentials or a complete custom configuration to convert it to sing-box. The API rejects new Gluetun exits and attempts to start an unconverted relay exit.

## Rules and subscriptions

Add a rule with `POST /api/rules`:

```json
{"pattern":"example.com","type":"suffix","exit_id":1,"priority":100,"enabled":true}
```

Stored rule types are `exact` and `suffix`. Higher priority wins, with lower rule ID breaking ties. Use `PUT /api/rules/:id`, `DELETE /api/rules/:id` and `POST /api/rules/bulk` to edit saved rules. Changes remain in the draft until published.

### List and test rules

`GET /api/rules` defaults to manual rules. Use `source=subscription` or `source=all` to include generated entries. Available filters include `exit_id`, `folder_id` and `q`. Search matches rule patterns and exit names. The maximum search length is 253 bytes.

| Request | Response |
| --- | --- |
| `GET /api/rules` | Original JSON array |
| `GET /api/rules?page=1&limit=50&q=example` | Object containing `rules`, `total`, `page` and `limit` |
| `GET /api/rules?cursor=start&limit=50` | Object containing `rules`, `next_cursor` and `limit`, without a total count |

Page numbers start at 1. A nonempty search, page or limit selects page mode unless a cursor is supplied. Both modes accept a limit of 1–200, default 50. For the next cursor page, URL-encode the returned `next_cursor` and repeat the same filters. Stop on an empty string. Mixing page and cursor returns HTTP 400. Results reflect live edits, so restart after changing priorities.

`POST /api/rules/test` accepts `{"host":"api.example.com"}`. It checks the saved draft, including pending edits. A match returns `matched`, `host`, `rule` and `exit`. A miss returns `matched: false` and the normalized host. It does not connect to the destination. The separate draft cache lasts up to 30 seconds and app edits invalidate it.

### Manual rule folders

Use `GET /api/rule-folders` to list folders for manual rules. Create one with `POST /api/rule-folders` and a `name` string. Use `PUT /api/rule-folders/:id` to rename it and `DELETE /api/rule-folders/:id` to move its rules to Unfiled and remove the folder.

Set `folder_id` on a manual rule when creating, editing, or importing it in bulk. Set it to `null` to move a rule to Unfiled. On an update, omitting `folder_id` keeps the current folder. Add `folder_id=<id>` or `folder_id=unfiled` to `GET /api/rules` to filter the results before pagination. Folder assignments are for organizing the Rules page and take effect immediately.

### Synchronize subscriptions

Subscriptions use `GET/POST /api/subscriptions`, `PUT/DELETE /api/subscriptions/:id`, and `POST /api/subscriptions/:id/sync`. A subscription includes `name`, `url`, `exit_id`, `enabled`, and `interval_minutes`. A changed feed replaces that subscription's rules over the live snapshot. Other subscriptions and unpublished manual rules remain separate. Disable and delete follow the same isolation rule. A renamed exit may require a manual publish before retrying. Up to four distinct feeds run concurrently.

The sync endpoint retains the previous rules if the download fails, exceeds 10 MiB or yields no valid domains. Empty replacements cannot be confirmed. A nonempty replacement with less than half the previous count requires review. The explicit sync endpoint returns HTTP 409 with `error`, `before`, `after` and `sha256`. The digest covers the downloaded bytes before parsing. A committed create returns HTTP 201 and an update returns HTTP 200 even when the follow-up download fails. Inspect `id`, `last_sync_status` and `last_error`. Retry sync on the saved ID. An edit waits for an older download, which cannot overwrite changed settings. If removal has committed but automatic publication fails, the error includes `saved: true`, `stage: "publish"` and `code: "publish_failed"`. Check the draft and publish to retry activation.

1. Fetch the feed privately and inspect the proposed removal. Check its SHA-256 against the response.
2. Only after approval, retry the same request using the reviewed digest. The server downloads the feed again and checks the bytes if the guard still applies.

```bash
curl --fail-with-body -X POST "$BASE/api/subscriptions/$ID/sync" \
  -H "Authorization: Bearer $TOKEN" \
  -H "X-Confirm-Subscription-SHA256: $REVIEWED_SHA256"
```

Do not automatically echo a conflict digest back to the API. If the file changes, review the new response. In the console, choose **Sync** to see the counts and digest. Verify the source before choosing **Replace and publish**. Cancelling retains the published rules. A changed digest rejects the approved retry even if the new list has grown.

## Publish

| Endpoint | Purpose |
| --- | --- |
| `GET /api/publish/status` | Check whether saved rules differ from active routes |
| `POST /api/publish/preview` | Preview the route snapshot as JSON |
| `POST /api/publish/validate` | Validate rules and referenced exits without applying |
| `POST /api/publish/apply` | Persist and activate the snapshot for new connections |
| `POST /api/publish/rollback` | Activate the previous snapshot |
| `GET /api/publish/revisions` | Return up to five archived route IDs and UTC timestamps, newest first |
| `POST /api/publish/rollback?revision=<id>` | Restore the selected archived snapshot |
| `GET /api/publish/history` | List recent publication events |

Validation and publication reject enabled rules with unassigned, missing or disabled exits. Automatic subscription publication records changes and failures in history. For a selected rollback, use an opaque ID from the revisions endpoint. An expired revision or an incompatible referenced exit returns HTTP 409. Refresh the list before choosing again. The no-argument endpoint still uses the previous backup.

The published snapshot is separate from editable database rules and survives backend restarts. Existing TCP connections keep their selected exit. New connections use the latest published snapshot. Rollback exchanges the active and previous snapshots without changing the draft, application image or access policy. Status returns `{"pending":true}` or `{"pending":false}`. Local writes invalidate the result immediately. Direct database edits can take up to five minutes to appear.

## Dashboard statistics

`GET /api/stats` returns dashboard counters and a `tls` object. `tls.active` counts admitted TCP/TLS connections, including ones still being established. `tls.limit` is the configured simultaneous connection limit. `tls.rejected` counts new connections closed because the limit was reached since the backend process started.

Database read errors return HTTP 503. An unavailable counter must not be displayed as a measured zero.

## Prometheus metrics

`GET /api/metrics` returns Prometheus text through the existing authenticated admin port. An absent or expired JWT returns HTTP 401. Provision a fresh JWT before expiry. A valid administrator JWT also grants other API access, so restrict the scraper's credential file and logs.

| Metric group | Interpretation |
| --- | --- |
| `sni_tls_active`, `sni_tls_limit`, `sni_tls_rejected_total` | Concurrency and admission pressure |
| `sni_client_bytes_read_total`, `sni_client_bytes_written_total` | Client relay bytes, excluding the initial SNI read |
| `sni_exit_dial_failures_total`, `sni_failovers_total` | Failed connection attempts and successful backup connections |
| `sni_exit_probe_success`, `sni_exit_probe_seconds`, `sni_exit_probe_age_seconds` | Per-exit results when periodic checks have run. Check freshness as well as success. |
| `sni_catalog_cache_hits_total`, `sni_catalog_cache_misses_total`, `sni_catalog_cache_errors_total` | Process-wide catalog hits, misses and shared-store errors |
| `sni_db_in_use`, `sni_db_max_open`, `sni_db_wait_total`, `sni_db_wait_seconds_total` | PostgreSQL pool use and contention |
| `sni_process_cpu_seconds_total`, `sni_heap_bytes`, `sni_go_memory_bytes`, `sni_goroutines` | Process CPU where supported and Go runtime measurements |

Counters reset when the gateway restarts. These metrics describe the gateway process. For the original dashboard JSON use `GET /api/stats`.

## Access control

These endpoints require an admin JWT. Responses use `Cache-Control: no-store`.

| Method and path | Purpose |
| --- | --- |
| `GET /api/access-control` | Return policy, revision, effective mode, aggregate ingress decisions, GeoIP status. |
| `PUT /api/access-control` | Validate and persist a complete policy, then activate it for new connections. |
| `GET /api/access-control/countries` | List ISO 3166-1 alpha-2 codes. |
| `POST /api/access-control/preview` | Evaluate the saved source policy for `{"ip":"203.0.113.10"}`, including local country lookup where available. |

Pass the revision from the latest policy response. Stale writes return HTTP 409. Enable enforcement with an active manual IP or CIDR, or explicitly enable country-only access with `country_filter.standalone: true`, `country_filter.enabled: true`, `manual_ip_allowlist_enabled: false` and a nonempty country list. If both manual IP and country filtering are enabled, both must match. Empty or unavailable country data denies country-filtered traffic. Exact IPs and CIDRs are canonicalized; duplicates are rejected.

Set `manual_ip_allowlist_enabled` to `false` to keep saved manual entries inactive. Omit the field to keep the current toggle value. Older saved policies default to using their manual entries.

```json
{
  "revision": 1,
  "settings": {
    "enabled": true,
    "manual_ip_allowlist_enabled": true,
    "manual_ip_allowlist": [{"network": "203.0.113.10", "description": "Home"}],
    "country_filter": {"enabled": false},
    "allowed_countries": []
  }
}
```

Effective modes are `setup_required`, `protected`, and `unprotected`. The preview evaluates the source only. Actual forwarding also requires a published destination rule. See the [access-control guide](ACCESS-CONTROL.md).

## Ingress readiness

`GET /health` reports process liveness. `GET /ready` returns HTTP 200 while both HTTP and TLS ingress loops are running, or 503 otherwise. It exposes no listener addresses or policy details. Neither endpoint probes a VPN exit. The authenticated access-control status includes `counts.exit_dial_failures`, a process-lifetime count of failed exit connection attempts after admission.
