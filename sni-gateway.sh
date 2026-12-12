#!/usr/bin/env bash
# Manage an existing or new SNI Gateway Compose deployment.
set -Eeuo pipefail

# The backend creates VPN containers from this image. Keep the installer and
# updater on the same revision without maintaining a second pinned tag here.
singbox_image() {
  local line image=''
  while IFS= read -r line; do
    if [[ "$line" =~ ^[[:space:]]*const[[:space:]]+SingBoxImage[[:space:]]*=[[:space:]]*\"([^\"]+)\" ]]; then
      image="${BASH_REMATCH[1]}"
      break
    fi
  done < backend/internal/docker/singbox.go
  if [[ -z "$image" ]]; then
    echo "Cannot find the sing-box image in backend/internal/docker/singbox.go." >&2
    return 1
  fi
  printf '%s\n' "$image"
}

prepare_singbox_image() {
  local image
  image="$(singbox_image)" || return
  docker image inspect "$image" >/dev/null 2>&1 || docker pull "$image"
}

require_docker_compose() {
  command -v docker >/dev/null || { echo "Docker is required." >&2; return 1; }
  docker compose version >/dev/null || { echo "Docker Compose v2 is required." >&2; return 1; }
}

# Source builds use a separate local tag and never overwrite a release tag.
prepare_backend() {
  if [[ "$source_build" == true ]]; then
    docker build --pull -f backend/Dockerfile -t "$SNI_GATEWAY_IMAGE" .
  else
    docker compose pull backend
  fi
}

print_access_control_notes() {
  echo "Open Access Control in the admin UI to review the manual IP allowlist and country filter."
  echo "The country database updates automatically. Prefer trusted IPs; country-only access is not private authentication."
  echo "See docs/ACCESS-CONTROL.md for setup and upgrade steps."
}

install_stack() {
  require_docker_compose

  local temp_env='' jwt_secret admin_password
  umask 077
  trap 'if [[ -n "${temp_env:-}" && -f "$temp_env" ]]; then unlink "$temp_env"; fi' EXIT

  if [[ ! -e .env ]]; then
    command -v openssl >/dev/null || { echo "OpenSSL is required to create credentials." >&2; exit 1; }
    jwt_secret="$(openssl rand -hex 32)"
    admin_password="$(openssl rand -hex 24)"
    temp_env="$(mktemp "$(pwd)/.env.XXXXXXXX")"
    printf 'JWT_SECRET=%s\nADMIN_USERNAME=admin\nADMIN_PASSWORD=%s\nEXIT_RESTART_CRON="@every 12h"\n' \
      "$jwt_secret" "$admin_password" > "$temp_env"
    cat >> "$temp_env" <<'EOF'

# Automatic country database download and update.
GEOIP_AUTO_UPDATE=true
EOF
    chmod 600 "$temp_env"
    mv -- "$temp_env" .env
    temp_env=''
    echo "Created .env with random credentials (read ADMIN_PASSWORD there to sign in)."
  else
    echo "Using existing .env; credentials were not changed."
  fi

  # Read values as text; never execute .env as shell code.
  env_value() {
    local value
    value="$(awk -v key="$1" 'index($0, key "=") == 1 { print substr($0, length(key) + 2); exit }' .env)"
    value="${value%$'\r'}"
    if [[ "$value" == \"*\" && "$value" == *\" ]]; then value="${value:1:${#value}-2}"; fi
    if [[ "$value" == \'*\' && "$value" == *\' ]]; then value="${value:1:${#value}-2}"; fi
    printf '%s' "$value"
  }

  jwt_secret="$(env_value JWT_SECRET)"
  admin_password="$(env_value ADMIN_PASSWORD)"
  if [[ "${#jwt_secret}" -lt 32 || "$jwt_secret" == replace-with-a-long-random-secret || "$jwt_secret" == change-me-in-production ]]; then
    echo "Set a unique JWT_SECRET of at least 32 characters in .env." >&2
    exit 1
  fi
  if [[ "${#admin_password}" -lt 12 || "$admin_password" == admin || "$admin_password" == replace-this-password ]]; then
    echo "Set a unique ADMIN_PASSWORD of at least 12 characters in .env." >&2
    exit 1
  fi
  unset jwt_secret admin_password

  docker compose config --quiet
  echo "Preparing images and starting services..."
  trap 'echo "Installation did not complete. Check: docker compose ps; docker compose logs --tail=100" >&2' ERR
  prepare_singbox_image
  prepare_backend
  local state
  if state="$(git rev-parse --git-path sni-deployed-revision 2>/dev/null)" && [[ -f "$state" ]]; then
    unlink "$state"
  fi
  docker compose up -d --no-build --remove-orphans --wait --wait-timeout 180
  stop_legacy_exits
  trap - EXIT
  echo "SNI Gateway is ready at http://127.0.0.1:8080"
  echo "Read ADMIN_PASSWORD from .env to sign in. Keep that file private."
  print_access_control_notes
}

lock_update() {
  local tool
  umask 077
  for tool in git flock; do
    command -v "$tool" >/dev/null || { echo "Missing prerequisite: $tool" >&2; exit 1; }
  done
  exec 9>"$(git rev-parse --git-path sni-update.lock)"
  flock -n 9 || { echo "Another update is already running." >&2; exit 1; }
}

# The caller owns the backup directory variable so failures can report it.
backup_database() {
  local current="$1" container old_image
  mkdir -p backups
  backup="$(mktemp -d "$(pwd)/backups/$(date -u +%Y%m%dT%H%M%SZ)-${current:0:12}-XXXXXX")"

  docker compose exec -T postgres pg_dump -U sni -d sni_gateway -Fc > "$backup/database.dump.partial"
  [[ -s "$backup/database.dump.partial" ]] || { echo "Database dump is empty." >&2; return 1; }
  mv "$backup/database.dump.partial" "$backup/database.dump"
  printf '%s\n' "$current" > "$backup/revision"
  container="$(docker compose ps -q backend)"
  if [[ -n "$container" ]]; then
    old_image="$(docker inspect --format '{{.Image}}' "$container")"
    local rollback_tag="sni-gateway-rollback:${backup##*/}"
    docker image tag "$old_image" "$rollback_tag"
    printf '%s\n' "$rollback_tag" > "$backup/backend-image"
  fi
}

backup_stack() {
  local backup='' revision
  require_docker_compose
  lock_update
  revision="$(git rev-parse HEAD)"
  trap 'echo "Backup incomplete. Check services and free disk space. ${backup:-}" >&2' ERR
  backup_database "$revision"
  docker compose exec -T backend tar -C /var/lib/sni-gateway -cf - . > "$backup/routes.tar.partial"
  [[ -s "$backup/routes.tar.partial" ]] || { echo "Empty route archive." >&2; exit 1; }
  mv "$backup/routes.tar.partial" "$backup/routes.tar"
  if [[ -f .env ]]; then
    cat .env > "$backup/.env"
  fi
  echo "Private backup saved / 備份位置  $backup"
}

update_stack() {
  local mode="${1:---apply}" branch remote upstream current target state backup="" changes
  if [[ "$#" -gt 1 || ( "$mode" != --apply && "$mode" != --check ) ]]; then
    usage >&2
    exit 2
  fi
  lock_update
  changes="$(git status --porcelain)"
  if [[ -n "$changes" ]]; then
    echo "Update stopped: commit or move local changes first (including untracked files)." >&2
    exit 1
  fi
  branch="$(git symbolic-ref --quiet --short HEAD)" || { echo "Check out a tracking branch first." >&2; exit 1; }
  remote="$(git config --get "branch.$branch.remote")" || { echo "Configure a remote tracking branch first." >&2; exit 1; }
  [[ "$remote" != . ]] || { echo "A remote tracking branch is required." >&2; exit 1; }
  upstream="$(git config --get "branch.$branch.merge")" || { echo "No upstream branch for $branch." >&2; exit 1; }
  [[ "$upstream" == refs/heads/* ]] || { echo "Expected a remote branch." >&2; exit 1; }
  # Fetch only this branch. A deleted, unrelated refspec must not break updates.
  if ! git fetch --no-tags "$remote" "$upstream"; then
    echo "Could not fetch $remote/${upstream#refs/heads/}. Check the network and git branch -vv. See docs/UPDATES.md." >&2
    exit 1
  fi
  current="$(git rev-parse HEAD)"
  target="$(git rev-parse --verify 'FETCH_HEAD^{commit}')"
  echo "Tracking $remote/${upstream#refs/heads/}"
  git merge-base --is-ancestor "$current" "$target" || {
    echo "Update stopped: local branch has commits absent from upstream. Reconcile it manually." >&2
    exit 1
  }
  echo "Local checkout:   $current"
  echo "Available source: $target"
  if [[ "$mode" == --check ]]; then
    if [[ "$current" == "$target" ]]; then
      echo "Source is up to date."
    else
      echo "Update available. Run ./sni-gateway.sh to review deployment options."
    fi
    return 0
  fi
  require_docker_compose
  state="$(git rev-parse --git-path sni-deployed-revision)"
  local image identity
  image="$(backend_image)"
  if [[ "$source_build" == true ]]; then
    echo "Build from source / 原始碼建置  $image"
  else
    echo "Compose image before update / 更新前設定  $image"
  fi
  identity="$target $source_build $image"
  if [[ "$current" == "$target" && -f "$state" && "$(cat "$state")" == "$identity" ]]; then
    if [[ -z "$installed" || "$installed" == "$image" ]]; then
      echo "Already deployed this revision."
      return 0
    fi
  fi
  if [[ "$interactive" == true ]]; then
    confirm "Back up PostgreSQL and update? Connections may drop. 備份資料庫並更新？連線可能短暫中斷。" || return 0
  fi
  trap 'echo "Update failed. Database backup (if completed): $backup/database.dump. Source may have advanced; deployment may be partially updated. Review logs before retrying. See docs/UPDATES.md." >&2' ERR
  backup_database "$current"
  git merge --ff-only "$target"
  docker compose config --quiet
  if [[ "$interactive" == true && "$source_build" == false ]]; then
    local next_image
    next_image="$(backend_image)"
    if [[ "$next_image" != "$image" ]]; then
      echo "New image / 新映像  $next_image"
      confirm "Image changed. Deploy it? 映像已變更，繼續部署？" || {
        echo "Source updated only. Running services unchanged. Backup: $backup"
        return 0
      }
    fi
  fi
  prepare_singbox_image
  prepare_backend
  # A failed recreation must never leave an earlier success marker valid.
  [[ ! -f "$state" ]] || unlink "$state"
  docker compose up -d --no-build --remove-orphans --wait --wait-timeout 180
  stop_legacy_exits
  image="$(backend_image)"
  printf '%s %s %s\n' "$target" "$source_build" "$image" > "$state.tmp"
  mv "$state.tmp" "$state"
  echo "Update complete: $target"
  echo "Database backup: $backup/database.dump"
  print_access_control_notes
}

stop_legacy_exits() {
  local name prefix legacy_names
  legacy_names="$(docker compose exec -T postgres psql -v ON_ERROR_STOP=1 -U sni -d sni_gateway -Atc "SELECT name FROM exits WHERE runtime IS DISTINCT FROM 'sing-box' AND runtime IS DISTINCT FROM 'gluetun' ORDER BY id")"
  while IFS= read -r name; do
    [[ -n "$name" ]] || continue
    for prefix in gluetun- relay-; do
      if docker container inspect "${prefix}${name}" >/dev/null 2>&1; then
        docker container stop "${prefix}${name}" >/dev/null
      fi
    done
  done <<< "$legacy_names"
  docker compose exec -T postgres psql -v ON_ERROR_STOP=1 -U sni -d sni_gateway -c "UPDATE exits SET status = 'stopped', public_ip = '', updated_at = NOW() WHERE runtime IS DISTINCT FROM 'sing-box' AND runtime IS DISTINCT FROM 'gluetun'" >/dev/null
}

confirm() {
  local reply
  printf '%s [y/N] ' "$1"
  if IFS= read -r reply && [[ "$reply" =~ ^([yY]|[yY][eE][sS])$ ]]; then
    return 0
  fi
  echo "Cancelled / 已取消"
  return 1
}

use_source() {
  source_build=true
  export SNI_GATEWAY_IMAGE=sni-gateway-local:dev
}

# Some Compose versions include the database dependency in --images backend.
# Compare exact image names, independent of output order or registry host.
backend_image() {
  local images database line selected=''
  images="$(docker compose config --images backend)" || return 1
  if [[ "$images" == *$'\n'* ]]; then
    database="$(docker compose config --images postgres)" || return 1
    while IFS= read -r line; do
      [[ -n "$line" && "$line" != "$database" ]] || continue
      if [[ -n "$selected" && "$line" != "$selected" ]]; then
        echo "Multiple backend images found. Check Compose overrides." >&2
        return 1
      fi
      selected="$line"
    done <<< "$images"
  else
    selected="$images"
  fi
  [[ -n "$selected" ]] || { echo "Missing backend image in Compose." >&2; return 1; }
  printf '%s\n' "$selected"
}

# Read the actual container image, even when a previous source build used
# a one-command environment override. Never source .env or print secrets.
read_deployment() {
  local id
  require_docker_compose
  configured="$(backend_image)"
  id="$(docker compose ps --all --quiet backend)"
  installed=''
  if [[ -n "$id" ]]; then
    installed="$(docker inspect --format '{{.Config.Image}}' "$id")"
    [[ -n "$installed" ]] || { echo "Cannot identify the backend image." >&2; exit 1; }
  fi
}

keep_mode() {
  case "$installed" in
    sni-gateway-local:dev|sni-gateway-backend|sni-gateway_backend)
      use_source ;;
    '')
      echo "Backend not found. Choose Install or verify the Compose project." >&2
      return 1 ;;
    "$configured"|ghcr.io/jacksonchan762/sni-gateway:v[0-9]*)
      # Switch to a private mirror only when explicitly requested.
      if [[ "$installed" != "$configured" && "$configured" != ghcr.io/jacksonchan762/sni-gateway:v[0-9]* ]]; then
        echo "Image changed. Review the configured image in the menu." >&2
        return 1
      fi ;;
    *)
      echo "Running image differs from Compose. Select a deployment mode explicitly." >&2
      return 1 ;;
  esac
}

show_summary() {
  local branch revision
  branch="$(git symbolic-ref -q --short HEAD 2>/dev/null || printf 'detached')"
  revision="$(git rev-parse --short HEAD 2>/dev/null || printf 'unknown')"
  printf '\n  SNI Gateway    %s @ %s\n' "$branch" "$revision"
  printf '  Backend        %s\n' "${installed:-Not installed / 未安裝}"
  printf '  Compose        %s\n' "$configured"
  printf '  Console        http://127.0.0.1:8080\n\n'
  docker compose ps --all
}

menu() {
  local choice action
  interactive=true
  while true; do
    read_deployment
    show_summary
    if [[ -n "$installed" ]]; then
      action=update
      echo "  1  Update in current mode   沿用目前模式更新"
    else
      action=install
      echo "  1  Quick install            快速安裝"
    fi
    cat <<'EOF'
  2  Check for updates        檢查更新
  3  Refresh status           重新整理狀態
  4  View backend logs        查看最近 100 行日誌
  5  Back up data             備份資料
  6  Restart backend          重啟後端
  7  Use Compose image        使用設定的 Docker 映像
  8  Build from source        使用原始碼建置
  0  Exit                     離開
EOF
    printf '\nChoose / 請選擇 [0] > '
    IFS= read -r choice || return 0
    case "$choice" in
      0|q|Q|'') return 0 ;;
      1|7|8)
        if [[ "$choice" == 8 ]]; then
          use_source
        elif [[ "$choice" == 1 && "$action" == update ]]; then
          keep_mode || continue
        elif [[ "$choice" == 1 && "$configured" == ghcr.io/jacksonchan762/sni-gateway:v* ]]; then
          # The published image is amd64 only. Respect custom registry pins.
          if [[ "$(docker version --format '{{.Server.Arch}}')" != amd64 ]]; then
            use_source
          fi
        fi
        if [[ "$action" == update ]]; then
          update_stack --apply
        else
          if [[ "$source_build" == true ]]; then
            echo "Build locally / 本機建置  sni-gateway-local:dev"
          else
            echo "Pull image / 下載映像  $configured"
          fi
          confirm "Install SNI Gateway? 確認安裝？" || return 0
          install_stack
        fi
        return 0 ;;
      2) "$BASH" ./sni-gateway.sh check || echo "Check failed / 檢查失敗" >&2 ;;
      3) continue ;;
      4) docker compose logs --tail=100 backend ;;
      5)
        confirm "Save a private backup including .env? 備份資料及 .env？" || continue
        backup_stack
        return 0 ;;
      6)
        confirm "Restart backend and disconnect active sessions? 重啟後端會中斷連線，繼續？" || continue
        docker compose restart backend
        return 0 ;;
      *) echo "Choose 0–8 / 請輸入 0 至 8" ;;
    esac
  done
}

usage() {
  cat <<'EOF'
SNI Gateway
  ./sni-gateway.sh                        Interactive menu / 互動選單
  ./sni-gateway.sh status                 Branch, images and service health
  ./sni-gateway.sh logs [-f|--follow]     Last 100 backend log lines
  ./sni-gateway.sh check                  Check upstream without deploying
  ./sni-gateway.sh update                 Update using current deployment mode
  ./sni-gateway.sh backup                 Save database, route volume and .env
  ./sni-gateway.sh restart                Restart the backend only

Explicit modes for automation
  ./sni-gateway.sh install [--source-build]
  ./sni-gateway.sh update [--source-build] [--check|--apply]
  ./sni-gateway.sh menu                   Open the menu explicitly

Use update --apply for the configured release image or update --source-build
to build locally. Direct commands run without confirmation.
EOF
}

invalid_usage() {
  usage >&2
  exit 2
}

main() {
  cd "$(dirname "${BASH_SOURCE[0]}")"
  local command="${1:-}" source_build=false interactive=false installed='' configured=''
  if [[ "$#" -gt 0 ]]; then shift; fi
  if [[ "$command" != install && "$command" != update && "$command" != logs && "$#" -gt 0 ]]; then
    invalid_usage
  fi
  case "$command" in
    '') if [[ -t 0 && -t 1 ]]; then menu; else usage; fi ;;
    menu) menu ;;
    --help|-h|help) usage ;;
    check) update_stack --check ;;
    status) read_deployment; show_summary ;;
    backup) backup_stack ;;
    restart) require_docker_compose; docker compose restart backend ;;
    logs)
      [[ "$#" -le 1 ]] || invalid_usage
      case "${1:-}" in
        '') docker compose logs --tail=100 backend ;;
        -f|--follow) docker compose logs --tail=100 --follow backend ;;
        *) invalid_usage ;;
      esac ;;
    install|update)
      if [[ "$command" == update && "$#" -eq 0 ]]; then
        read_deployment
        keep_mode
      elif [[ "${1:-}" == --source-build ]]; then
        use_source
        shift
      fi
      if [[ "$command" == install ]]; then
        [[ "$#" -eq 0 ]] || invalid_usage
        install_stack
      else
        update_stack "$@"
      fi ;;
    *) invalid_usage ;;
  esac
}

main "$@"
