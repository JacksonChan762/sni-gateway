#!/usr/bin/env bash
# Exercise first boot and upgrade with private, disposable containers only.
set -euo pipefail
network=$(docker network create --internal "gateway-ci-$BASHPID")
database=""
gateway=""
cleanup() {
  if [[ -n "$gateway" ]]; then docker rm -f -v "$gateway" >/dev/null || true; fi
  if [[ -n "$database" ]]; then docker rm -f -v "$database" >/dev/null || true; fi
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
  docker exec "$database" psql -X -v ON_ERROR_STOP=1 -U postgres -d gateway_test -Atc "$1"
}
for pass in 1 2; do
  gateway=$(docker run -d --network "$network" \
    -e DATABASE_URL=postgres://postgres:test@postgres:5432/gateway_test?sslmode=disable \
    -e GEOIP_AUTO_UPDATE=false -e PROVIDER_CATALOG_UPDATE_INTERVAL=0 \
    -e WIREGUARD_DDNS_CHECK_INTERVAL=0 -e EXIT_RESTART_CRON=disabled \
    -e EXIT_HEALTH_INTERVAL=60s -e DB_MAX_OPEN_CONNS=4 sni-gateway:check)
  ready=false
  for i in {1..40}; do
    if docker exec "$gateway" wget -qO- http://127.0.0.1:8080/ready 2>/dev/null | grep -qx ok; then
      ready=true
      break
    fi
    sleep 1
  done
  if [[ "$ready" != true ]]; then docker logs "$gateway"; exit 1; fi
  if [[ "$pass" == 1 ]]; then
    psql_test "INSERT INTO rules (pattern,type,source,enabled,priority) VALUES ('keep.example','exact','manual',true,100)"
  fi
  [[ "$(psql_test "SELECT count(*) FROM rules WHERE pattern='keep.example'")" == 1 ]]
  docker stop -t 25 "$gateway" >/dev/null
  docker logs "$gateway"
  [[ "$(docker inspect -f '{{.State.ExitCode}}' "$gateway")" == 0 ]]
  docker rm -v "$gateway" >/dev/null
  gateway=""
  echo "Boot $pass, data preservation and SIGTERM passed"
done
