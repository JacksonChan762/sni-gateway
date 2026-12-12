# Application updates

## Interactive menu

Run `./sni-gateway.sh` in the original checkout. The menu shows the Git branch and commit, actual backend image, configured Compose image, admin address and container status. The Git commit describes the checkout and may differ from the running image. An empty confirmation cancels the operation. Use `0` to exit.

| Key | Action | Direct command |
| --- | --- | --- |
| 1 | Quick install or update in the detected mode | `./sni-gateway.sh update` for an existing installation |
| 2 | Check the tracked Git branch without restarting | `./sni-gateway.sh check` |
| 3 | Refresh status | `./sni-gateway.sh status` |
| 4 | Read 100 backend log lines | `./sni-gateway.sh logs` or `logs -f` to follow |
| 5 | Create a private backup | `./sni-gateway.sh backup` |
| 6 | Restart only the existing backend container | `./sni-gateway.sh restart` |
| 7 | Use the release or custom image configured in Compose | `./sni-gateway.sh update --apply` |
| 8 | Build the backend and console locally | `./sni-gateway.sh update --source-build --apply` |

The menu asks before making changes. Direct commands run without prompting. With no terminal, an empty command prints help. Use `menu` to open it explicitly. Restart interrupts active connections and keeps the existing image and environment.

Quick install selects a local build on non-AMD64 engines when using the supplied image. Keep the original Compose project, volumes and private `.env`. A bare `update` detects the local build tag or the configured release. If a one-off custom image differs from Compose, review the pin and choose a mode explicitly. The menu never edits existing credentials or switches Git branches.

**Manual backup.** Pause edits and publication for a consistent copy. Keep both services running. The command saves a PostgreSQL dump, Git revision, local rollback image reference, `routes.tar` and a copy of `.env` when present under `backups/<run>/`. Protect that directory and copy it off the host. The image reference points to a local tag, so export the image separately for disaster recovery. Automatic updates take the smaller database and image-reference backup described below. A failed backup may leave partial files.

## Explicit deployment modes

Choose the image mode before updating. The Git revision determines which scripts and Compose definition are available. The selected Docker image determines which server and console you actually run.

| Deployment | Update command | Expected image |
| --- | --- | --- |
| Source build of Backend v2 | `./sni-gateway.sh update --source-build --apply` | `sni-gateway-local:dev` |
| Published release or private pin | `./sni-gateway.sh update --apply` | `SNI_GATEWAY_IMAGE` or the Compose default, currently `v2.0.0` |

## Backend v2 source builds

Use this mode to run unreleased changes or to build for another architecture. A new installation from the reviewed checkout uses `./sni-gateway.sh install --source-build`. For a running stack, keep the original checkout, private `.env`, project name and volumes. Start from a trusted tracking branch that contains the new code, or follow the [branch switch](#switch-an-existing-deployment-to-another-branch) below.

1. Pause unattended release-mode updates. Record the current branch, commit and running image. The updater saves a PostgreSQL dump and a rollback image tag. Separately protect the contents of the `published_routes` volume and `.env`. Pause edits and publication while taking a consistent backup.
2. Check the target revision. The source build uses the local tag for that command only.

```bash
./sni-gateway.sh update --source-build --check
```

3. Once the target is reviewed, apply it and check the running container.

```bash
./sni-gateway.sh update --source-build --apply &&
docker compose ps &&
docker inspect --format '{{.Config.Image}} {{.Image}}' "$(docker compose ps -q backend)"
curl --fail --silent --show-error http://127.0.0.1:8080/ready
```

4. Confirm the local image tag, saved routes and access policy. Verify a [routed HTTPS connection](../README.md#verify-a-connection). The new periodic probes, automatic recovery, failover and retention are off by default. No Redis service, credentials or database migration for caching are required.

For subsequent updates use the menu or repeat `--source-build` in automation. An unqualified Compose recreation or release-mode updater can switch the backend back to the pinned release. For configuration-only changes, use [the matching recreation command](OPERATIONS.md#apply-configuration-changes). The updater can skip deployment when the source revision, mode and image are unchanged.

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

Apply a release-image update with the following command.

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

The default release is `ghcr.io/jacksonchan762/sni-gateway:v2.0.0` (linux/amd64). For a private mirror, authenticate on the host with Docker's credential mechanism. Add a full versioned reference or `registry.example/team/gateway@sha256:<64 hex digits>` as `SNI_GATEWAY_IMAGE` in the existing private `.env`. Select an image built from the matching release checkout, including its sing-box version. Never reuse a published version tag for a different image. Use a digest when registry tag immutability is unavailable.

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
the existing volumes. The example returns a merged feature checkout to `main`. An unrelated deleted remote branch no longer blocks the updater. If the tracked branch itself disappeared, choose its successor explicitly.

Use a fresh local branch name at the currently deployed commit. If the local branch already exists, pick a different local name on the `git switch -c` line and keep the remote target unchanged. That gives the
updater the correct old revision to record alongside the database backup.

```bash
upgrade_branch=main
test -z "$(git status --porcelain)" &&
git remote set-branches --add origin "$upgrade_branch" &&
git fetch origin "refs/heads/$upgrade_branch:refs/remotes/origin/$upgrade_branch" &&
git merge-base --is-ancestor HEAD "origin/$upgrade_branch" &&
git switch -c gateway-main &&
git branch --set-upstream-to="origin/$upgrade_branch" &&
./sni-gateway.sh update --check
```

Confirm that `Available source` is the intended commit, then apply the update and
check the Compose services.

```bash
./sni-gateway.sh update --source-build --apply && docker compose ps
```

Future updates follow that tracking branch. Keep the source-build flag on each call until a matching release image is selected.

For older deployments with Nginx ingress or a separate `update.sh`, record the
deployed Git revision and make a PostgreSQL backup first. Fast-forward the original
checkout to the target version and run that version's `./sni-gateway.sh install`.
Publish the saved rules if the new gateway has no published routes. If scheduled
updates were enabled, refresh the service unit using the steps below.

## Enable daily updates (optional)

The supplied timer runs the release-image updater. For source builds, change the service command to use `update --source-build --apply` before enabling it. Avoid scheduling unattended updates on a review branch.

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
3. For a transient network or build failure, repeat the update command for the same image mode.
4. For a code regression, review schema compatibility before deploying the recorded
   previous revision from a separate checkout. Use the same Compose project name and
   `.env` to address the existing volumes. Do not run `docker compose down -v`.
5. If database restoration is required, stop writers and have an operator restore the
   custom-format dump with `pg_restore` after reviewing the data-loss implications.

The **Publish** page restores the previous routing table or a selected archived revision. It leaves application code, database rows and access policy unchanged. Back up the full route volume, including the current JSON, the adjacent `.bak` and the `.history/` directory. Plan for up to five archived snapshots in addition to the current and previous files. Database history retention is independent of this limit.

## Development verification

The image CI job builds the pre-v2 commit `5f533b2` and the proposed image. It checks clean installation, upgrades the pinned database and route volume, then restores a custom-format dump and route archive into a separate database and volume. The fixture uses an internal Docker network, synthetic rules and no host Docker socket inside the gateway. Validate real provider connectivity separately.

Run `python3 -m unittest discover -s scripts/tests -v` to check updater behavior with temporary Git
repositories and a simulated Docker CLI. These tests do not contact your upstream or
change a running deployment. They cover check-only mode, local-change protection,
backups, successful deployment, repeat runs, and backup/build/health failures.
