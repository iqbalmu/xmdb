-- xmdb demo: customers
INSERT INTO customers (id, email, full_name, city, country, joined_on) VALUES
    (1, 'amelia@example.com', 'Amelia Nakamura', 'Berlin', 'Germany', '2026-03-03'),
    (2, 'rani@example.com', 'Rani Hartono', 'Jakarta', 'Indonesia', '2026-06-22'),
    (3, 'jonas@example.com', 'Jonas Tanaka', 'Osaka', 'Japan', '2026-03-14'),
    (4, 'sofia@example.com', 'Sofia Hartono', 'Stockholm', 'Sweden', '2026-01-05'),
    (5, 'kenji@example.com', 'Kenji Bergmann', 'Sao Paulo', 'Brazil', '2026-03-28');

-- xmdb demo: products
INSERT INTO products (id, sku, name, category, price, stock_qty) VALUES
    (101, 'SKU-1001', 'Mechanical Keyboard', 'peripherals', 89.90, 42),
    (102, 'SKU-1002', 'USB-C Hub', 'accessories', 39.50, 120),
    (103, 'SKU-1003', 'Desk Lamp', 'home', 64.00, 17),
    (104, 'SKU-1004', 'Laptop Stand', 'accessories', 49.00, 8);

-- xmdb demo: orders
INSERT INTO orders (id, customer_id, status, total, placed_at) VALUES
    (5001, 1, 'paid', 153.90, '2026-10-02'),
    (5002, 2, 'shipped', 39.50, '2026-10-05'),
    (5003, 3, 'paid', 89.90, '2026-10-11'),
    (5004, 4, 'pending', 64.00, '2026-10-14');
