# xmdb demo seeds

Ready-to-load sample data for every engine xmdb manages. The datasets share
a small shop theme — customers, products and orders — so switching engines
feels familiar. All paths are relative to the repository root.

## Run everything at once

```sh
make demo        # create one seeded instance per engine
make demo-down   # remove only those demo instances
```

Instances already present are skipped. Ports are chosen automatically;
`xmdb list` and `xmdb connect <name>` show the details. The script is
[`run-all.sh`](run-all.sh) if you prefer to call it directly (`up` by default,
`down` to tear down).

| Engine | Seed | Load command |
|---|---|---|
| PostgreSQL | `ecommerce/` (24 customers, 14 products, 42 orders, 94 items) | `xmdb create shop-pg -p postgres --seed examples/seed/ecommerce` |
| PostgreSQL | `analytics/` (regions + monthly sales rollup) | `xmdb create analytics-pg -p postgres --seed examples/seed/analytics` |
| MySQL | `mysql/` (5 customers, 4 products, 4 orders) | `xmdb create shop-mysql -p mysql --seed examples/seed/mysql` |
| MariaDB | `mysql/` (same schema, MySQL/MariaDB compatible) | `xmdb create shop-mariadb -p mariadb --seed examples/seed/mysql` |
| ClickHouse | `clickhouse/` (customers, products, orders) | see the loop below — `--seed` is unsupported |
| Redis | `redis/demo.kv.json.gz` (8 keys: profiles, session, cart, tags, leaderboard) | `xmdb create cache-redis -p redis --seed examples/seed/redis/demo.kv.json.gz` |
| Valkey | `valkey/demo.kv.json.gz` (same keys) | `xmdb create cache-valkey -p valkey --seed examples/seed/valkey/demo.kv.json.gz` |
| MongoDB | `mongodb/demo.archive.gz` (customers, products, orders) | `xmdb create xmdb-demo -p mongodb --seed examples/seed/mongodb/demo.archive.gz` |

For a project manifest, use `seed: ./seed/ecommerce` (relative to the
manifest directory, as in [`../xmdb.yaml`](../xmdb.yaml)) and run
`xmdb up -f examples/xmdb.yaml --reseed` to reload.

## How seeds are loaded

`--seed` streams each file through the engine's own restore path:

- **SQL engines** accept a `.sql` file or a directory of `.sql` files. The
  directory is non-recursive and ignores non-SQL files.
- **Redis / Valkey** require an xmdb KV dump: a gzipped JSON array of
  `{"key","ttl_ms","dump_b64"}` entries, produced by `xmdb backup`. The
  bundled blobs contain real `DUMP` payloads plus TTLs; a plain `.json` or
  `.rdb` file will not work. A directory seed is not supported.
- **MongoDB** requires a gzipped `mongodump --archive` blob, also produced by
  `xmdb backup`. Plain JSON documents or `mongosh` scripts will not work.
- **ClickHouse** has no portable dump/restore command, so `--seed` cannot be
  used. Load its single-statement-per-line SQL files with:

  ```sh
  xmdb create ch-demo -p clickhouse
  for f in examples/seed/clickhouse/*.sql; do
    while IFS= read -r stmt; do
      [ -n "$stmt" ] || continue
      xmdb exec ch-demo --sql "$stmt" >/dev/null || break
    done < "$f"
  done
  ```

## Caveats

- MongoDB archives keep the name of the database they were dumped from. The
  bundled archive was dumped from `xmdb-demo`, so create the instance with
  that exact name (or restore into an instance whose database name is
  `xmdb-demo`).
- Seeds are not idempotent: the SQL files use plain `CREATE TABLE` and fixed
  IDs. Load them into a fresh database, or reset the database first.
- Seeding takes a safety snapshot before each file, so a failed seed can be
  rolled back with `xmdb restore`.

## Regenerating the binary blobs

The KV and MongoDB seeds are real backups, not hand-written files. To refresh
them after changing the sample data:

```sh
# KV: load commands with redis-cli/valkey-cli, then:
xmdb backup <source-redis> -o examples/seed/redis/demo.kv.json.gz
xmdb backup <source-valkey> -o examples/seed/valkey/demo.kv.json.gz

# MongoDB: insert documents with mongosh, then:
xmdb backup xmdb-demo -o examples/seed/mongodb/demo.archive.gz
```
