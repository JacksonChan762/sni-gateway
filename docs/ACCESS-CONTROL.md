# Access control

## Activate

1. Open the admin UI on `127.0.0.1:8080` or through the existing SSH forward.
2. In **Access Control**, add the public IPv4 and IPv6 addresses or CIDRs that the gateway should trust. Add a description if useful. Use the smallest ranges that cover your clients. The gateway checks the TCP peer seen by Go, so the address used by DNS, a VPN, or a local IP lookup can differ.
3. Enable enforcement and save. Test the saved policy with **Preview saved policy**. Publish a route and test HTTPS from a trusted network and an untrusted network. Both ports require a published route.
4. Optionally install a country database, enable source-country filtering, and select the countries and territories you permit. An enabled filter with no country selected denies all proxy traffic.

The UI stays available on the admin listener when public forwarding is blocked. New installations start with forwarding blocked. On the first upgrade, a pre-existing published routing table with active rules preserves current forwarding and displays an **unprotected** warning until you enable enforcement. Setup and all later policy changes persist in PostgreSQL independently of route publication. Updates take effect for new TLS connections and each HTTP request. Established TLS streams can finish. Turn off **Use manual IP allowlist** to suspend every saved manual IP or CIDR while enforcement stays on. Turn it back on to use those entries again.

Source filtering uses the local socket address of the remote peer. Forwarded-IP headers have no effect. Keep the host management port on loopback and SOCKS port 1080 inside `vpn-net`. Keep the Docker bridge and host firewall in their default NAT configuration and verify the peer address from a separate client over each enabled IP family. If the host or an upstream proxy rewrites source addresses, the gateway will see only the rewritten address. Do not authorize a shared proxy or bridge address as a substitute for the client.

## Country database

Download the [DB-IP Country Lite MMDB](https://db-ip.com/db/download/ip-to-country-lite) and decompress it. It covers IPv4 and IPv6 and is distributed under [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/). IP geolocation by [DB-IP.com](https://db-ip.com/). Downloads are public and require no account.

For the default Compose volume, set `GEOIP_DATABASE_PATH=/var/lib/sni-gateway/country.mmdb` in `.env`. Copy a downloaded MMDB into the existing backend container and rename it into place so the reader sees a complete file.

```bash
docker compose cp ./country.mmdb backend:/var/lib/sni-gateway/country.mmdb.next
docker compose exec -T backend mv /var/lib/sni-gateway/country.mmdb.next /var/lib/sni-gateway/country.mmdb
```

Recreate the backend once after changing environment variables. Repeat the copy and rename when DB-IP publishes a new monthly release. An existing host job can download and install the file. The backend checks for a replacement every `GEOIP_RELOAD_INTERVAL` (24 hours by default) and keeps the last valid file in memory after an unsuccessful reload. When the file is missing, invalid at startup, or older than `GEOIP_MAX_AGE` (45 days by default, measured from the database build), country-filtered sources are denied. The **Country database** panel shows the active database age.

GeoIP is approximate. Roaming, mobile networks, VPNs, and outdated IP allocations can change the observed country. Country filtering is an additional restriction. Manual IP grants may be shared by clients behind the same NAT or carrier-grade NAT.

## Control D

The read-only client lists available endpoints and checks Known IPs for selected endpoints. The official Known IPs reference describes both logged and authorized IPs, and its response schema specifies no per-IP authorization or activity timestamp. The gateway reports **Unverified** and issues zero dynamic grants. It discards Known IP records, and incoming proxy traffic never initiates a Control D request. Existing DNS redirection and device profiles can continue to be used with the manual allowlist. [List All Endpoints](https://docs.controld.com/reference/get_devices) · [List Known IPs](https://docs.controld.com/reference/get_access)

For diagnostics, set the read-only token as `CONTROL_D_API_TOKEN` in the private deployment environment or set `CONTROL_D_API_TOKEN_FILE` to an existing Docker secret file mounted in the backend container. The file takes precedence when set. Recreate the backend after changing the token. The UI shows only whether a token was configured. Treat endpoint IDs and resolver identifiers as private.

Use **Test token and load endpoints** to discover the endpoints, select the ones you want to check, enable periodic checks, and save. Checks share one worker and start at least five seconds apart across the account. The refresh interval is per endpoint, with longer effective intervals when the shared budget is exhausted. Read timeouts and failures back off, and HTTP 429 can defer all calls. **Check next endpoint now** uses the same limits. No credentials, Known IP records, or resolver configuration are stored by the diagnostics.

To leave only Control D checks enabled, select an endpoint, enable periodic checks, and turn off **Use manual IP allowlist** and **Enable source-country filtering**. Keep **Enforce access control** enabled. This configuration blocks all public forwarding while Control D issues zero verified grants. The admin UI remains accessible, and both lists are kept for later use.

### Source policy for verified Control D grants

When verified Control D grants become available, an unexpired grant for the direct source IP from a selected endpoint will pass the source check on its own. Manual IP entries and country settings will be optional for those clients. Sources without a verified grant will still need a manual allowlist match and, if enabled, a matching country. Both paths will require a published destination rule.

For a deployment using Control D alone, the gateway will deny any source without a verified, unexpired grant.

## Upgrade and recovery

Keep the PostgreSQL and published-route volumes. Existing exit containers keep their original sing-box configuration until recreated. Restart each active exit from **Exits** after upgrading to load the destination rules and turn off sing-box connection logs. Schedule this step for a period when restarting VPN connections is acceptable. Test an allowed route through each recreated exit and verify that private destinations are rejected in your staging network. The backend checks destination DNS answers inside the VPN exit before dialing, including private, loopback, link-local and metadata address ranges.

Run a backup and confirm [the IPv6 bridge migration](UPDATES.md#access-control-upgrade) before upgrading. In the Oracle VPS security list, network security groups and host firewall, expose only intended TCP ports and keep TCP 8080 and TCP 1080 private for both IP families. A source policy change can always be corrected from the localhost admin interface. A rollback to a release that predates source access control restores that release's public forwarding behavior. A release that predates the manual allowlist toggle can enforce saved manual entries again. Restrict the public ports at the firewall first if the rollback would grant unintended access.

TLS stays end to end. The gateway matches cleartext SNI and cannot enforce the encrypted HTTP Host or HTTP/2 authority. A shared CDN may serve other origins through the same endpoint. Use published domains whose sharing behavior fits your intended access, and assess application-layer isolation separately. The access counters are aggregate decisions since process startup, with TLS capacity rejects reported separately on the dashboard.
