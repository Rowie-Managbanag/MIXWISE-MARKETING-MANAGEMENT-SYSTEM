CREATE TABLE IF NOT EXISTS users (
  id BIGSERIAL PRIMARY KEY,
  name TEXT NOT NULL,
  username TEXT UNIQUE NOT NULL,
  password_hash TEXT NOT NULL,
  role TEXT NOT NULL CHECK (role IN ('owner','warehouse_cashier','store_cashier')),
  active BOOLEAN NOT NULL DEFAULT TRUE,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS employees (
  id BIGSERIAL PRIMARY KEY,
  name TEXT NOT NULL,
  role TEXT NOT NULL,
  daily_rate NUMERIC(12,2) NOT NULL DEFAULT 0,
  wage_balance NUMERIC(12,2) NOT NULL DEFAULT 0,
  active BOOLEAN NOT NULL DEFAULT TRUE,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS products (
  id BIGSERIAL PRIMARY KEY,
  name TEXT NOT NULL,
  category TEXT NOT NULL DEFAULT 'beverage',
  retail_price NUMERIC(12,2) NOT NULL,
  wholesale_price NUMERIC(12,2) NOT NULL,
  bottle_deposit NUMERIC(12,2) NOT NULL DEFAULT 0,
  reorder_level INT NOT NULL DEFAULT 0,
  active BOOLEAN NOT NULL DEFAULT TRUE
);

CREATE TABLE IF NOT EXISTS inventory (
  location TEXT NOT NULL CHECK (location IN ('warehouse','store')),
  product_id BIGINT NOT NULL REFERENCES products(id),
  quantity INT NOT NULL DEFAULT 0,
  empty_bottles INT NOT NULL DEFAULT 0,
  PRIMARY KEY (location, product_id)
);

CREATE TABLE IF NOT EXISTS customers (
  id BIGSERIAL PRIMARY KEY,
  name TEXT NOT NULL,
  phone TEXT,
  suki_discount NUMERIC(5,2) NOT NULL DEFAULT 0,
  active BOOLEAN NOT NULL DEFAULT TRUE
);

CREATE TABLE IF NOT EXISTS suppliers (
  id BIGSERIAL PRIMARY KEY,
  name TEXT NOT NULL,
  contact TEXT
);

CREATE TABLE IF NOT EXISTS stock_transactions (
  id BIGSERIAL PRIMARY KEY,
  location TEXT NOT NULL,
  product_id BIGINT NOT NULL REFERENCES products(id),
  type TEXT NOT NULL,
  quantity INT NOT NULL,
  reference TEXT,
  unit_cost NUMERIC(12,2),
  created_by BIGINT REFERENCES users(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS sales (
  id BIGSERIAL PRIMARY KEY,
  sale_type TEXT NOT NULL CHECK (sale_type IN ('wholesale','retail')),
  location TEXT NOT NULL CHECK (location IN ('warehouse','store')),
  customer_id BIGINT REFERENCES customers(id),
  cashier_id BIGINT REFERENCES users(id),
  subtotal NUMERIC(12,2) NOT NULL,
  discount NUMERIC(12,2) NOT NULL DEFAULT 0,
  bottle_deposit NUMERIC(12,2) NOT NULL DEFAULT 0,
  total NUMERIC(12,2) NOT NULL,
  status TEXT NOT NULL DEFAULT 'completed',
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS sale_items (
  id BIGSERIAL PRIMARY KEY,
  sale_id BIGINT NOT NULL REFERENCES sales(id) ON DELETE CASCADE,
  product_id BIGINT NOT NULL REFERENCES products(id),
  quantity INT NOT NULL,
  unit_price NUMERIC(12,2) NOT NULL,
  line_total NUMERIC(12,2) NOT NULL,
  returned_bottles INT NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS attendance (
  id BIGSERIAL PRIMARY KEY,
  employee_id BIGINT NOT NULL REFERENCES employees(id),
  work_date DATE NOT NULL,
  time_in TIMESTAMPTZ,
  time_out TIMESTAMPTZ,
  half_day BOOLEAN NOT NULL DEFAULT FALSE,
  net_wage NUMERIC(12,2) NOT NULL DEFAULT 0,
  UNIQUE(employee_id, work_date)
);

CREATE TABLE IF NOT EXISTS advances (
  id BIGSERIAL PRIMARY KEY,
  employee_id BIGINT NOT NULL REFERENCES employees(id),
  amount NUMERIC(12,2) NOT NULL,
  status TEXT NOT NULL DEFAULT 'approved',
  approved_by BIGINT REFERENCES users(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS petty_expenses (
  id BIGSERIAL PRIMARY KEY,
  location TEXT NOT NULL,
  amount NUMERIC(12,2) NOT NULL,
  purpose TEXT NOT NULL,
  cashier_id BIGINT REFERENCES users(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO users (name, username, password_hash, role)
VALUES ('System Owner', 'owner', '$2a$10$7rH8IY9P8t6M8h4k0M9gYeyM8n5iJcN8nR9ZkD3r6mQ1f0zL5nY2', 'owner')
ON CONFLICT (username) DO NOTHING;

INSERT INTO products (name, category, retail_price, wholesale_price, bottle_deposit, reorder_level)
SELECT 'RC Cola 1L', 'beverage', 45.00, 38.00, 10.00, 20
WHERE NOT EXISTS (SELECT 1 FROM products WHERE name='RC Cola 1L');

INSERT INTO products (name, category, retail_price, wholesale_price, bottle_deposit, reorder_level)
SELECT 'San Mig Light', 'beverage', 65.00, 58.00, 15.00, 24
WHERE NOT EXISTS (SELECT 1 FROM products WHERE name='San Mig Light');

INSERT INTO inventory (location, product_id, quantity, empty_bottles)
SELECT 'warehouse', id, 100, 0 FROM products
ON CONFLICT (location, product_id) DO NOTHING;

INSERT INTO inventory (location, product_id, quantity, empty_bottles)
SELECT 'store', id, 30, 0 FROM products
ON CONFLICT (location, product_id) DO NOTHING;
