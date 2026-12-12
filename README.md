# SNI Gateway

[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
[繁體中文](README.zh-TW.md)

Route HTTPS connections to different VPN exits by domain name. SNI Gateway uses a Go ingress and **sing-box for both provider and custom VPN exits**, with a web UI for exits, routing rules, subscriptions, and publication.

The gateway reads the TLS Server Name Indication (SNI), selects the published route, and forwards the original connection through the chosen VPN. TLS remains between the client and destination website; the gateway does not need the website's certificate or private key.

**Backend v2** uses the published `v2.0.0` image on Linux AMD64. You can also build locally. Both modes use the existing gateway and PostgreSQL services without Redis.

[Console preview](docs/console/README.md) · [Install](#install) · [Configure routing](#configure-routing) · [Operations](docs/OPERATIONS.md) · [API](docs/API.md) · [Upgrades and rollback](docs/UPDATES.md) · [Cache design](docs/CACHE.md)

## Requirements

- Docker and Docker Compose v2 with `up --wait` support, and an account that can access the Docker daemon.
- Bash and OpenSSL for installation. Git and `flock` for updates.
- Available host TCP ports 80, 443, and loopback port 8080.
- VPN credentials or a complete custom WireGuard/OpenVPN configuration.

## Install

From the project directory, open the interactive menu.

```bash
./sni-gateway.sh
```

Choose **1** to install or update. On a fresh deployment the menu selects the published AMD64 image or a local build on other architectures. On an existing deployment it checks the running image first. Choose **2** to check for updates, **4** for logs or **5** to save a private backup. Press Enter to cancel at a confirmation prompt.

For unattended use, select an explicit command. See the [menu and update guide](docs/UPDATES.md#interactive-menu) for image changes and recovery.

| Goal | First install | Subsequent updates |
| --- | --- | --- |
| Local source build | `./sni-gateway.sh install --source-build` | `./sni-gateway.sh update --source-build --apply` |
| Compose release image | `./sni-gateway.sh install` | `./sni-gateway.sh update --apply` |

Docker builds the UI and backend in source mode. Go and Node.js run inside the build containers. Release mode pulls the configured image from GHCR. Set `SNI_GATEWAY_IMAGE` for a private mirror or digest pin. Both modes prepare sing-box and wait for Compose readiness.

The installer creates a private `.env` with a random password and JWT secret on first use. It keeps an existing file and checks the credentials.

Open `http://127.0.0.1:8080` and sign in with `ADMIN_USERNAME` and `ADMIN_PASSWORD` from `.env`. For a remote server, forward the admin port over SSH:

```bash
ssh -L 8080:127.0.0.1:8080 user@gateway-host
```

Then open the same local URL. Keep `.env` and database backups private; they contain credentials and VPN configuration.

## Configure routing

1. **Create an exit.** Open **VPN exits** and select a built-in provider, country or city, and WireGuard or OpenVPN. Enter the credentials requested by the form. To use your own VPN server, choose the custom provider and import a WireGuard `.conf` or a portable OpenVPN `.ovpn` profile with its required certificates and keys.
2. **Check the exit.** Startup probes the public IP through the VPN. **Running** indicates that the probe succeeded; **Unhealthy** indicates failure. **Check status** probes the current connection again. Managed sing-box exits suppress connection logging.
3. **Add rules.** Map exact domains or domain suffixes to exits. Use **New folder** on the Rules page to organize manual rules, then choose a folder when adding or editing rules. You can filter by folder and search within it. Deleting a folder moves its rules to **Unfiled**.
4. **Publish.** In **Publish**, use **Preview routes**, **Check saved rules** and **Publish routes**. New connections use the published table. Subscription updates apply only their own rules and required exits, leaving manual drafts untouched.
5. **Enable access control.** In **Access control**, add the trusted public source IPs or CIDRs, enable enforcement, and save. New installations block forwarding until this step. See the [access-control guide](docs/ACCESS-CONTROL.md).
6. **Send client traffic to the gateway.** Configure client DNS or a hosts entry for the routed domains, then access them over HTTPS.

### Verify a connection

`GET /ready` checks the HTTP and TLS listeners. To verify the full VPN path, publish an exact rule for `api.ipify.org`. Run this on an allowed client after replacing `GATEWAY_IP` with the gateway address.

```bash
curl --noproxy '*' --max-time 30 \
  --resolve api.ipify.org:443:GATEWAY_IP https://api.ipify.org/
```

The response should be the selected VPN's public IP. `--resolve` sends the connection to the gateway while preserving the destination hostname and TLS certificate verification.

## Architecture

```mermaid
flowchart LR
    Client[HTTPS client] -->|TCP 443 / TLS SNI| Gateway[Go SNI ingress]
    Gateway -->|SOCKS5 on vpn-net| Exit[sing-box per VPN exit]
    Exit -->|WireGuard or OpenVPN| VPN[VPN server]
    VPN --> Website[Destination website]
    Admin[Admin UI / API] -->|Publish routes| Gateway
    Admin --> Database[(PostgreSQL)]
```

Docker Compose runs the backend and PostgreSQL. The backend serves the built React UI, manages a `singbox-<exit-name>` container for each exit, and switches to a prepared routing table when rules are published.

| Port | Purpose |
| --- | --- |
| Host TCP 80 | Redirect allowed sources with matched domains to HTTPS |
| Host TCP 443 | TLS passthrough for allowed sources with published SNI rules |
| `127.0.0.1:8080` | Admin UI and API |
| Container TCP 1080 | Per-exit SOCKS listener on the private `vpn-net` network, accessible only inside that network |

Destination DNS lookups go through the selected VPN. Custom OpenVPN profiles that identify the VPN server by hostname use local DNS to establish the tunnel first.

## Backend v2 operations

Periodic VPN probes, recovery, failover and history cleanup are off by default. The existing 12-hour exit restart schedule and WireGuard DDNS checks run independently. Keep one writer per route snapshot volume.

| Task | Reference |
| --- | --- |
| Set up VPN profiles, DDNS, PostgreSQL, monitoring and retention | [Operations handbook](docs/OPERATIONS.md) |
| Manage IP and country restrictions | [Access control](docs/ACCESS-CONTROL.md) |
| Use cursor pagination, review feed reductions or scrape metrics | [API reference](docs/API.md) |
| Change versions, back up or roll back | [Updates](docs/UPDATES.md) |
| Understand local caching and the future Redis interface | [Catalog cache](docs/CACHE.md) |

The provider catalog uses a local cache. This release has no Redis connection settings. The cache holds no VPN credentials and is outside the forwarding path.

## Scope

The gateway supports HTTPS over TCP with SNI. It does not forward QUIC/HTTP3 or TLS connections without SNI. Plain HTTP is redirected to HTTPS only for matched domains. Idle TLS connections close according to `TLS_IDLE_TIMEOUT`, and active TLS connections close when the gateway shuts down.

## Development checks

Use a current Go 1.27 patch release and Node.js 22.12 or later. CI runs integration tests against a disposable PostgreSQL 16 database. To include these tests locally, set `SNI_TEST_DATABASE_URL` to a dedicated test database where creating the `pg_trgm` extension is allowed.

```bash
(cd backend && go test -race ./... && go vet ./...)
python3 -m unittest discover -s scripts/tests -v
bash -n sni-gateway.sh
(cd frontend && npm ci && npm audit && npm run test:licenses && node --experimental-strip-types --test build/exit-config.test.mjs && npm run build)

# Build the complete application using Docker
docker build -f backend/Dockerfile -t sni-gateway-local:dev .
```

Unit tests and image builds do not establish a real VPN tunnel. Full verification also requires a working VPN exit and a routed HTTPS request as shown above.

## License

Copyright (c) 2026 SNI Gateway contributors.

Original SNI Gateway code is licensed under the [MIT License](LICENSE).
Third-party components retain their own licenses; see
[third-party notices](THIRD_PARTY_NOTICES.md) and the
[complete frontend license texts](backend/public/THIRD_PARTY_NOTICES.txt).
sing-box is a separate component under GPL-3.0-or-later.

## Provider data and attribution

The provider selector uses a bundled snapshot of [Gluetun servers data](https://github.com/qdm12/gluetun-servers) and checks for catalog updates at startup and on the configured interval. Public OpenVPN CA and TLS templates are derived from Gluetun provider definitions. VPN traffic is handled by sing-box.

To refresh the bundled data from local upstream checkouts:

```bash
python3 scripts/update_provider_catalog.py /path/to/gluetun-servers
python3 scripts/update_openvpn_templates.py /path/to/gluetun
```

License notices: [server catalog](backend/internal/catalog/data/LICENSE.gluetun-servers) and [provider templates](backend/internal/provider/data/LICENSE.gluetun). Older [release notes](docs/releases/v1.1.md) describe the architecture of those releases.
