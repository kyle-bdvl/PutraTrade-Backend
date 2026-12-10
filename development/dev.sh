#!/bin/sh
set -eu

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
repository_dir=$(dirname -- "$script_dir")

# Single source of truth for dev secrets/config: the repo-root .env.
# It is passed to compose explicitly so POSTGRES_PASSWORD is the same value
# the server and goose use, no matter which directory this script runs from.
env_file="$repository_dir/.env"

compose() {
  docker compose --env-file "$env_file" -f "$script_dir/compose.yaml" "$@"
}

# Read one KEY=value from the .env file without sourcing it (the file has
# spaces and glob characters, so `.`/`set -a` would not parse it safely).
# Trailing CR is stripped so CRLF files work too.
env_get() {
  CR=$(printf '\r')
  while IFS= read -r line; do
    case "$line" in
      "$1="*)
        value=${line#*=}
        printf '%s' "${value%"$CR"}"
        return 0
        ;;
    esac
  done < "$env_file"
  return 1
}

case "${1:-}" in
  up)
    compose up -d --wait
    ;;
  down)
    compose down
    ;;
  migrate)
    cd "$repository_dir"
    GOOSE_DRIVER="$(env_get GOOSE_DRIVER)" \
    GOOSE_DBSTRING="$(env_get GOOSE_DBSTRING)" \
      goose -dir db/migrations up
    ;;
  run)
    cd "$repository_dir"
    go run ./cmd
    ;;
  *)
    echo "usage: $0 {up|down|migrate|run}" >&2
    exit 2
    ;;
esac
