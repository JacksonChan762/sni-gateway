# Application updates

SNI Gateway supports optional unattended updates on Linux hosts using Docker Compose
and a systemd timer. Subscription domain lists already sync and publish automatically;
application updates are a separate operation.

## Prepare a deployment

Use a dedicated, clean Git checkout on a branch tracking a trusted upstream. The updater
updates Compose and scripts from that branch. The backend version is selected separately by the Compose image reference. Choose a stable branch
appropriate for your deployment. It refuses local changes, untracked files, detached HEAD,
and diverged or locally ahead branches. Keep `.env` in the checkout (it is Git-ignored).

Requirements: Bash, Git, `flock`, Docker and Docker Compose v2 supporting `up --wait`.
The stack must already be running, including PostgreSQL (start it with `./sni-gateway.sh install`). The account running the update
needs Docker access and noninteractive Git read access. Registry read access is required for the selected image.

Check for new source without rebuilding or restarting services:

```bash
./sni-gateway.sh update --check
```

Apply an update:

```bash
./sni-gateway.sh update --apply
```

The updater locks out concurrent runs, fetches the configured upstream, saves a
PostgreSQL custom-format dump under `backups/`, records a local rollback tag for the running backend, fast-forwards the source, pulls the backend image,
and starts the stack with a 180-second readiness wait. It records the deployed commit, mode and configured image references
only after success. A failed attempt is retried on the next run even if source already
advanced. The first run establishes that record.

Compose builds include the current frontend and backend. Installation and updates use the sing-box image configured by the backend source at that revision. Existing dynamically managed VPN exits keep their running images until restarted in the UI; this updater does not roll those containers. Edit older Gluetun provider exits in the UI to migrate them to sing-box. Published routes and database volumes are retained. The readiness check
covers Compose service health, not end-to-end VPN routing; test a routed domain afterward.
Backups contain private configuration and have restrictive permissions. Copy them to
secure storage and periodically remove old backups according to your retention policy.

## Release images

The base Compose file contains an image reference and no build context. A normal install or update pulls the selected backend and uses `up --no-build`. A failed pull stops before recreation. Keep the original Compose project, volumes, IPv6 overrides and private credentials. Inspect your own override files for old backend build or image settings. Do not print resolved Compose configurations containing credentials in shared logs.

The default release is `ghcr.io/jacksonchan762/sni-gateway:v1.2.0` (linux/amd64). It must be published and readable before installation. For a private mirror, authenticate on the host with Docker's credential mechanism. Add a full versioned reference or `registry.example/team/gateway@sha256:<64 hex digits>` as `SNI_GATEWAY_IMAGE` in the existing private `.env`. Select an image built from the matching release checkout, including its sing-box version. Never reuse a published version tag for a different image. Use a digest when registry tag immutability is unavailable.

`update --check` checks Git only. Changing the pin and running `update --apply` also applies it when the source revision matches. A new main commit alone does not publish a backend. Use `install --source-build` or `update --source-build --apply` on a development host or another architecture. Specify this flag on each source-mode operation.

**First transition from an older build-based installer.** Pause any unattended update timer. In the existing clean checkout record the old revision, take a private PostgreSQL dump, and fast-forward to the reviewed release source. Then run the **new** script's `update --apply` with the old stack still running. Keep the initial revision and dump for rollback; the updater's second backup records the already advanced checkout. Do not use the old updater to cross this transition because it continues executing its old build instructions after fetching.

**Rollback.** Each apply with a running backend tags its exact local image ID before recreation and stores the tag in `backups/<run>/backend-image` alongside the dump and revision. Keep that image and backup until the upgrade is accepted. For a compatible schema and Compose configuration, use the backup for the last known healthy deployment:

```bash
backup_dir=backups/REPLACE_WITH_RUN_DIRECTORY
rollback_image="$(cat "$backup_dir/backend-image")" &&
  test -n "$rollback_image" &&
  SNI_GATEWAY_IMAGE="$rollback_image" docker compose up -d --no-deps --no-build --pull never --wait backend
```

Set `backup_dir` to the actual directory. Keep unattended updates paused until the desired release is pinned. For a pre-readiness backend, use the previous release's Compose configuration with a final local override setting `services.backend.image` to the recorded rollback tag; keep its original health check, project name, overrides and volumes. See recovery below for schema changes. Database restoration is a separate operator decision.

**Publishing.** Set the default image in Compose to the intended stable release during release preparation. The release workflow validates stable `vMAJOR.MINOR.PATCH` tags and publishes the corresponding linux/amd64 image to GHCR. It also supports manual dispatch on a matching tag. Configure package visibility or grant consumers read access before directing installations to that tag. Record the registry digest for mirrors and rollback.

## Switch an existing deployment to another branch

This procedure assumes an existing sing-box deployment with the `update` command
in `sni-gateway.sh`. Start in the original checkout at the version currently deployed,
with PostgreSQL running. Keep the same `.env` and Compose project name so Docker uses
the existing volumes. This example targets `feature/ddns-tls-rule-folders`.

Create the local tracking branch at the currently deployed commit. That gives the
updater the correct old revision to record alongside the database backup.

```bash
upgrade_branch=feature/ddns-tls-rule-folders
test -z "$(git status --porcelain)" &&
git remote set-branches --add origin "$upgrade_branch" &&
git fetch origin &&
git merge-base --is-ancestor HEAD "origin/$upgrade_branch" &&
git switch -c "$upgrade_branch" &&
git branch --set-upstream-to="origin/$upgrade_branch" &&
./sni-gateway.sh update --check
```

Confirm that `Available source` is the intended commit, then apply the update and
check the Compose services.

```bash
./sni-gateway.sh update --apply && docker compose ps
```

Future manual and scheduled updates use the new tracking branch.

For older deployments with Nginx ingress or a separate `update.sh`, record the
deployed Git revision and make a PostgreSQL backup first. Fast-forward the original
checkout to the target version and run that version's `./sni-gateway.sh install`.
Publish the saved rules if the new gateway has no published routes. If scheduled
updates were enabled, refresh the service unit using the steps below.

## Enable daily updates (optional)

First run a manual update successfully. Edit **both paths** in
`deploy/systemd/sni-gateway-update.service` to match your deployment checkout. The supplied
unit runs as root; configure `User=` if you use a dedicated deployment account with Docker
access, and ensure that account owns the checkout and can authenticate to Git.

```bash
sudo cp deploy/systemd/sni-gateway-update.{service,timer} /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now sni-gateway-update.timer
systemctl list-timers sni-gateway-update.timer
```

The timer runs daily at 04:00 in the host timezone with up to 30 minutes of random delay.
View results or disable it:

```bash
journalctl -u sni-gateway-update.service -n 100
sudo systemctl disable --now sni-gateway-update.timer
```

## Access control upgrade

Before updating to the access-control release, restrict public ports while you configure the new policy. The base Compose file publishes IPv4 forwarding ports. On hosts with Docker IPv6 and an IPv6 firewall, set `COMPOSE_FILE=docker-compose.yml:deploy/compose.ipv6.yml` in `.env` to publish native IPv6 as well. If Compose reports that `sni-net` needs to be recreated, schedule a maintenance window and recreate the Compose network while retaining the existing PostgreSQL and published-route volumes. Keep the same Compose project name.

Open **Access Control**, configure trusted sources and enable enforcement. Recreate each running VPN exit by using **Restart** in the UI, then verify client source addresses and routed traffic over each enabled IP family. Route rollback does not roll back access policy. Older application versions do not enforce this policy, so restrict public ports before rolling back to one.

The updater preserves the deployment's `.env`. The backend no longer uses legacy provider diagnostic tokens; remove unused credentials from your private environment if desired. The country database downloads automatically into the existing volume by default. Review Access Control after updating: use IP-only, IP and country, or explicitly enable country-only access. No existing policy is automatically broadened.

[Access control setup and recovery](ACCESS-CONTROL.md)

## Failed updates and recovery

Pull or build failures leave running containers in place. Startup failures can leave a partially
updated deployment. Updates can briefly interrupt the admin UI or traffic. There is no
automatic database rollback: newer application code may have migrated the schema, and
restoring a dump would discard later changes.

1. Disable the timer and inspect the service logs.
2. Locate the last backup's `revision` and completed `database.dump`; a `.partial` file
   is not a completed backup. Preserve `.env` and the named Docker volumes.
3. For a transient network/build failure, rerun `./sni-gateway.sh update --apply`.
4. For a code regression, review schema compatibility before deploying the recorded
   previous revision from a separate checkout. Use the same Compose project name and
   `.env` to address the existing volumes. Do not run `docker compose down -v`.
5. If database restoration is required, stop writers and have an operator restore the
   custom-format dump with `pg_restore` after reviewing the data-loss implications.

The Publish page's rollback restores the previous routing table only; it does not roll back
application code or database migrations.

## Development verification

Run `python3 scripts/tests/test_update.py` to check updater behavior with temporary Git
repositories and a simulated Docker CLI. These tests do not contact your upstream or
change a running deployment. They cover check-only mode, local-change protection,
backups, successful deployment, repeat runs, and backup/build/health failures.
