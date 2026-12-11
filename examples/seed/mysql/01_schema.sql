-- xmdb demo: small shop for MySQL/MariaDB
CREATE TABLE customers (
    id         INT AUTO_INCREMENT PRIMARY KEY,
    email      VARCHAR(80) NOT NULL UNIQUE,
    full_name  VARCHAR(80) NOT NULL,
    city       VARCHAR(60) NOT NULL,
    country    VARCHAR(60) NOT NULL,
    joined_on  DATE NOT NULL
);

CREATE TABLE products (
    id         INT AUTO_INCREMENT PRIMARY KEY,
    sku        VARCHAR(24) NOT NULL UNIQUE,
    name       VARCHAR(120) NOT NULL,
    category   VARCHAR(40) NOT NULL,
    price      DECIMAL(10,2) NOT NULL,
    stock_qty  INT NOT NULL DEFAULT 0
);

CREATE TABLE orders (
    id           INT AUTO_INCREMENT PRIMARY KEY,
    customer_id  INT NOT NULL,
    status       VARCHAR(20) NOT NULL,
    total        DECIMAL(10,2) NOT NULL DEFAULT 0,
    placed_at    DATE NOT NULL,
    CONSTRAINT fk_orders_customer FOREIGN KEY (customer_id) REFERENCES customers(id)
);

CREATE INDEX idx_orders_status ON orders(status);
