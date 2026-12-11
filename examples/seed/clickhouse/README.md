# ClickHouse demo seed

ClickHouse has no portable dump/restore command, so `xmdb create --seed` does
not work for it. Load these single-statement-per-line files through the SQL
executor instead:

```sh
xmdb create ch-demo -p clickhouse
for f in examples/seed/clickhouse/*.sql; do
  while IFS= read -r stmt; do
    [ -n "$stmt" ] || continue
    xmdb exec ch-demo --sql "$stmt" >/dev/null || break
  done < "$f"
done
```

Each line is one statement: `xmdb exec --sql` runs a single statement, and the
files deliberately have no comments or blank statements so the loop stays
simple.
