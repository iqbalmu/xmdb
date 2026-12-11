CREATE TABLE customers (id UInt32, email String, full_name String, city String, country String, joined Date) ENGINE = MergeTree ORDER BY id
CREATE TABLE products (id UInt32, sku String, name String, category String, price Decimal(10,2), stock_qty Int32) ENGINE = MergeTree ORDER BY sku
CREATE TABLE orders (id UInt32, customer_id UInt32, status String, total Decimal(10,2), placed_at Date) ENGINE = MergeTree ORDER BY id
