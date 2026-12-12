# Access control

## Activate

Open the admin UI on `127.0.0.1:8080` or through the existing SSH forward.

- **IP only:** enable the manual allowlist and add trusted IPv4/IPv6 IPs or CIDRs.
- **IP and country:** enable both lists. The source must match both.
- **Country only:** turn off the manual allowlist, enable country filtering, select countries, explicitly enable **Allow country-only access**, confirm and save. Anyone in the selected countries can use published routes; this is not private authentication and may be prohibited by the VPS provider. Use trusted individual IPs when possible.

Enable **Enforce access control** and select **Save access control**. Check the saved revision using **Preview saved policy** and test a published HTTPS route from trusted and untrusted networks. Both ports require a published route. With enforcement enabled, an empty or disabled manual list blocks forwarding unless country-only access has been explicitly enabled. The catalog response cache has no role in policy or routing decisions. Existing policies never automatically become country-only during upgrade. The admin UI remains accessible.

Source filtering uses the direct TCP peer, not forwarded headers. Verify both IP families from separate clients. NAT, CGNAT and GeoIP are approximate. Do not authorize a shared proxy or bridge IP as a substitute for individual clients.

## Automatic country database

The backend downloads [DB-IP Country Lite MMDB](https://db-ip.com/db/download/ip-to-country-lite) over HTTPS at startup when needed and checks daily by default. It tries the current monthly release, falling back to the previous month on HTTP 404. A failed download retains the last valid database and retries within 15 minutes (or sooner if the configured interval is shorter). The download is size-limited, validated and atomically renamed into the existing `published_routes` volume; the in-memory snapshot is replaced without restarting the service. Country filtering fails closed if no current valid database is available.

Default settings: `GEOIP_DATABASE_PATH=/var/lib/sni-gateway/country.mmdb`, `GEOIP_AUTO_UPDATE=true`, `GEOIP_RELOAD_INTERVAL=24h`, `GEOIP_MAX_AGE=1080h` (45 days). To use a manually maintained database, set `GEOIP_AUTO_UPDATE=false` and replace the database atomically. No API key or additional container is required. The Country database panel displays the active build date, age and automatic update setting.

IP geolocation by [DB-IP.com](https://db-ip.com/) under [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/).

## Upgrade and recovery

Keep the PostgreSQL and published-route volumes. Existing exit containers keep their original sing-box configuration until recreated. Restart each active exit from **VPN exits** after upgrading to load the destination rules and turn off sing-box connection logs. Schedule this step for a period when restarting VPN connections is acceptable. Test an allowed route through each recreated exit and verify that private destinations are rejected in your staging network. The backend checks destination DNS answers inside the VPN exit before dialing, including private, loopback, link-local and metadata address ranges.

Run a backup and confirm [the IPv6 bridge migration](UPDATES.md#access-control-upgrade) before upgrading. In the Oracle VPS security list, network security groups and host firewall, expose only intended TCP ports and keep TCP 8080 and TCP 1080 private for both IP families. A source policy change can always be corrected from the localhost admin interface. A rollback to a release that predates source access control restores that release's public forwarding behavior. A release that predates the manual allowlist toggle can enforce saved manual entries again. Restrict the public ports at the firewall first if the rollback would grant unintended access.

TLS stays end to end. The gateway matches cleartext SNI and cannot enforce the encrypted HTTP Host or HTTP/2 authority. A shared CDN may serve other origins through the same endpoint. Use published domains whose sharing behavior fits your intended access, and assess application-layer isolation separately. The access counters are aggregate decisions since process startup, with TLS capacity rejects reported separately on the dashboard.
