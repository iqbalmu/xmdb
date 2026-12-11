#!/usr/bin/env bash
# Create one demo database per engine from the bundled seeds.
# Usage: bash examples/seed/run-all.sh [up|down]
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT"

mode="${1:-up}"
case "$mode" in
	up | down) ;;
	*)
		echo "usage: $0 [up|down]" >&2
		exit 2
		;;
esac

# Build once: the ClickHouse loader runs many exec calls.
XMDB="$(mktemp "${TMPDIR:-/tmp}/xmdb-demo.XXXXXX")"
trap 'rm -f "$XMDB"' EXIT
go build -o "$XMDB" ./cmd/xmdb

# MongoDB archives carry the source database name (xmdb-demo), so that
# instance must keep this exact name.
names=(demo-pg demo-mysql demo-mariadb demo-ch demo-redis demo-valkey xmdb-demo)

exists() {
	"$XMDB" list --json | grep -q "\"name\": \"$1\""
}

# `xmdb create` uses the engine's default port when --port is omitted and does
# not auto-assign, unlike `xmdb up`. Pick a free high port for each demo.
free_port() {
	local port
	while :; do
		port=$((40000 + RANDOM % 20000))
		(echo >"/dev/tcp/127.0.0.1/$port") 2>/dev/null && continue
		"$XMDB" list --json | grep -q "\"port\": $port," && continue
		echo "$port"
		return
	done
}

if [ "$mode" = down ]; then
	removed=0
	for name in "${names[@]}"; do
		if exists "$name"; then
			echo "==> removing $name"
			"$XMDB" remove "$name" -f >/dev/null
			removed=$((removed + 1))
		fi
	done
	echo "Removed $removed demo database(s)."
	exit 0
fi

created=0
skipped=0

create_seeded() {
	local name="$1" provider="$2" seed="$3"
	if exists "$name"; then
		echo "==> skip $name (already exists)"
		skipped=$((skipped + 1))
		return
	fi
	echo "==> creating $name ($provider) from $seed"
	"$XMDB" create "$name" -p "$provider" --port "$(free_port)" --seed "$seed"
	created=$((created + 1))
}

create_seeded demo-pg postgres examples/seed/ecommerce
create_seeded demo-mysql mysql examples/seed/mysql
create_seeded demo-mariadb mariadb examples/seed/mysql
create_seeded demo-redis redis examples/seed/redis/demo.kv.json.gz
create_seeded demo-valkey valkey examples/seed/valkey/demo.kv.json.gz
create_seeded xmdb-demo mongodb examples/seed/mongodb/demo.archive.gz

# ClickHouse has no portable restore command, so --seed cannot be used.
if exists demo-ch; then
	echo "==> skip demo-ch (already exists)"
	skipped=$((skipped + 1))
else
	echo "==> creating demo-ch (clickhouse) and loading SQL statements"
	"$XMDB" create demo-ch -p clickhouse --port "$(free_port)"
	for f in examples/seed/clickhouse/*.sql; do
		while IFS= read -r stmt; do
			[ -n "$stmt" ] || continue
			"$XMDB" exec demo-ch --sql "$stmt" >/dev/null
		done < "$f"
	done
	created=$((created + 1))
fi

echo
echo "Created $created, skipped $skipped demo database(s)."
echo "Names: ${names[*]}"
echo "Ports are assigned automatically — use 'xmdb list' or 'xmdb connect <name>' for details."
echo "Tear down with: make demo-down"
