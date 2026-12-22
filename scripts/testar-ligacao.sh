#!/usr/bin/env bash
# Sobe Postgres local (sem Docker), o zapgate com ligações ligadas e a página
# de teste. Ctrl+C derruba tudo. Os dados ficam em ~/.zapgate-teste, então o
# QR code só precisa ser lido uma vez.
# Transcrição: defina TRANSCRIPTION_URL e TRANSCRIPTION_API_KEY no .env.
set -euo pipefail
cd "$(dirname "$0")/.."

dir="${ZAPGATE_TEST_DIR:-$HOME/.zapgate-teste}"
pg_port="${PG_PORT:-55433}"
mkdir -p "$dir"
chmod 700 "$dir"

if [ -f .env ]; then set -a; . ./.env; set +a; fi

[ -d "$dir/pg" ] || initdb -D "$dir/pg" -U zapgate --auth=trust >/dev/null
pg_ctl -D "$dir/pg" -o "-p $pg_port -c listen_addresses=127.0.0.1 -k ''" -l "$dir/postgres.log" -w start >/dev/null

pids=()
cleanup() {
  for p in "${pids[@]:-}"; do [ -n "$p" ] && kill "$p" 2>/dev/null || true; done
  wait 2>/dev/null || true
  pg_ctl -D "$dir/pg" -m fast stop >/dev/null 2>&1 || true
}
trap cleanup EXIT
trap 'exit 0' INT TERM

go build -o "$dir/bin/zapgate" ./cmd/zapgate
go build -o "$dir/bin/calltest" ./cmd/calltest

export DATABASE_URL="postgres://zapgate@127.0.0.1:$pg_port/postgres?sslmode=disable"
export API_KEY="teste-local" PORT=8080 CALLS_ENABLED=true CALLS_MAX_PER_INSTANCE=2
export CALL_RECORDINGS_DIR="$dir/gravacoes"

"$dir/bin/zapgate" &
pids+=($!)
"$dir/bin/calltest" &
pids+=($!)
wait
