#!/usr/bin/env bash
# Exercise clean install, an upgrade from the pinned base, and restore in isolation.
set -euo pipefail
network=$(docker network create --internal "gateway-ci-$BASHPID")
volume=$(docker volume create)
database=""
gateway=""
cleanup() {
  if [[ -n "$gateway" ]]; then docker rm -f -v "$gateway" >/dev/null || true; fi
  if [[ -n "$database" ]]; then docker rm -f -v "$database" >/dev/null || true; fi
  docker volume rm "$volume" >/dev/null || true
  docker network rm "$network" >/dev/null || true
}
trap cleanup EXIT

database=$(docker run -d --network "$network" --network-alias postgres \
  -e POSTGRES_PASSWORD=test -e POSTGRES_DB=gateway_test postgres:16-alpine)
for i in {1..40}; do
  if docker exec "$database" pg_isready -h 127.0.0.1 -U postgres -d gateway_test >/dev/null; then break; fi
  sleep 1
done
psql_test() {
  docker exec "$database" psql -X -v ON_ERROR_STOP=1 -U postgres -d "$db" -Atc "$1"
}
post() {
  docker exec "$gateway" wget -qO- --header="Content-Type: application/json" \
    --header="Authorization: Bearer $token" --post-data="$2" "http://127.0.0.1:8080/api/$1"
}
get() {
  docker exec "$gateway" wget -qO- --header="Authorization: Bearer $token" "http://127.0.0.1:8080/api/$1"
}
check_console() {
  # Request the actual Vite build through the same HTTP server used by the browser.
  local base=http://127.0.0.1:8080 html js css path mime headers expected received
  html=$(docker exec "$gateway" wget -qO- "$base/")
  js=$(grep -oE '/assets/[^"]+\.js"' <<<"$html" | head -1 | tr -d '"')
  css=$(grep -oE '/assets/[^"]+\.css"' <<<"$html" | head -1 | tr -d '"')
  for path in "$js" "$css" /favicon.svg /THIRD_PARTY_NOTICES.txt; do
    case "$path" in
      *.js) mime='(text|application)/javascript' ;;
      *.css) mime='text/css' ;;
      *.svg) mime='image/svg\+xml' ;;
      *.txt) mime='text/plain' ;;
      *) return 1 ;;
    esac
    headers=$(docker exec "$gateway" wget -S -O /dev/null "$base$path" 2>&1)
    if ! grep -Eiq "Content-Type: $mime" <<<"$headers"; then
      echo "Incorrect MIME type for $path: $headers" >&2
      return 1
    fi
    expected=$(docker exec "$gateway" cat "/app/public$path" | sha256sum)
    received=$(docker exec "$gateway" wget -qO- "$base$path" | sha256sum)
    [[ "$received" == "$expected" ]]
    echo "Verified HTTP content and MIME for $path"
  done
  [[ "$(docker exec "$gateway" wget -qO- "$base/rules")" == "$html" ]]
  if docker exec "$gateway" wget -qO /dev/null "$base/assets/expired.js"; then
    echo "Missing asset returned success" >&2
    return 1
  fi
}
db=gateway_test
for pass in clean baseline upgrade restore; do
  image=sni-gateway:check
  if [[ "$pass" == baseline ]]; then
    image=sni-gateway:baseline
    db=legacy
    docker exec "$database" createdb -U postgres "$db"
    docker volume rm "$volume" >/dev/null
    volume=$(docker volume create)
  fi
  if [[ "$pass" == restore ]]; then
    db=restored
    docker exec "$database" createdb -U postgres "$db"
    docker exec "$database" pg_restore --exit-on-error -U postgres -d "$db" /tmp/gateway.dump
    docker volume rm "$volume" >/dev/null
    volume=$(docker volume create)
    docker exec "$database" cat /tmp/routes.tar | docker run --rm -i --network none -v "$volume:/routes" "$image" tar -C /routes -xf -
  fi
  gateway=$(docker run -d --network "$network" \
    -v "$volume:/var/lib/sni-gateway" \
    -e ADMIN_USERNAME=ci -e ADMIN_PASSWORD=ci-fixture \
    -e "DATABASE_URL=postgres://postgres:test@postgres:5432/$db?sslmode=disable" \
    -e GEOIP_AUTO_UPDATE=false -e PROVIDER_CATALOG_UPDATE_INTERVAL=0 \
    -e WIREGUARD_DDNS_CHECK_INTERVAL=0 -e EXIT_RESTART_CRON=disabled \
    -e EXIT_HEALTH_INTERVAL=60s -e DB_MAX_OPEN_CONNS=4 "$image")
  ready=false
  for i in {1..40}; do
    if docker exec "$gateway" wget -qO- http://127.0.0.1:8080/ready 2>/dev/null | grep -qx ok; then
      ready=true
      break
    fi
    sleep 1
  done
  if [[ "$ready" != true ]]; then docker logs "$gateway"; exit 1; fi
  token=""
  token=$(post auth/login '{"username":"ci","password":"ci-fixture"}' | jq -er '.token')
  if [[ "$pass" == baseline || "$pass" == clean ]]; then
    psql_test "INSERT INTO rules (pattern,type,source,enabled,priority) VALUES ('keep.example','exact','manual',false,100)"
    post publish/apply '{}' >/dev/null
  fi
  [[ "$(psql_test "SELECT count(*) FROM rules WHERE pattern='keep.example' AND NOT enabled")" == 1 ]]
  get rules | jq -e 'any(.[]; .pattern=="keep.example" and .enabled==false)' >/dev/null
  docker exec "$gateway" test -s /var/lib/sni-gateway/routes.json
  if [[ "$pass" != baseline ]]; then
    check_console
    [[ "$(psql_test "SELECT count(*) FROM pg_index i JOIN pg_class c ON i.indexrelid=c.oid WHERE i.indisvalid AND c.relname IN ('idx_rules_exit_id','idx_rules_cursor','idx_rules_source_cursor','idx_rules_subscription','idx_rules_pattern_trgm')")" == 5 ]]
    get publish/status | jq -e '.pending==false' >/dev/null
    if [[ "$pass" == upgrade ]]; then
      post rules '{"pattern":"after.example","type":"exact","enabled":false}' | jq -e '.enabled==false' >/dev/null
      post publish/apply '{}' >/dev/null
    fi
    if [[ "$pass" == restore ]]; then
      get rules | jq -e 'any(.[]; .pattern=="after.example" and .enabled==false)' >/dev/null
      get publish/revisions | jq -e 'length>0' >/dev/null
      post publish/rollback '{}' >/dev/null
    fi
  fi
  docker stop -t 25 "$gateway" >/dev/null
  docker logs "$gateway"
  [[ "$(docker inspect -f '{{.State.ExitCode}}' "$gateway")" == 0 ]]
  docker rm -v "$gateway" >/dev/null
  gateway=""
  if [[ "$pass" == upgrade ]]; then
    docker exec "$database" pg_dump -U postgres -Fc -f /tmp/gateway.dump "$db"
    docker run --rm --network none -v "$volume:/routes:ro" "$image" tar -C /routes -cf - . | docker exec -i "$database" sh -c 'cat >/tmp/routes.tar'
  fi
  echo "$pass: authenticated API, persisted data and SIGTERM passed"
done
