# MySQL / MariaDB demo seed

A small shop schema that works on both **MySQL 8** and **MariaDB 11** (no
PostgreSQL-only `SERIAL` or `setval`). Load it with:

```sh
xmdb create shop-mysql -p mysql --seed examples/seed/mysql
xmdb create shop-mariadb -p mariadb --seed examples/seed/mysql
```

Or add it to a project manifest with `seed: ./seed/mysql`.
