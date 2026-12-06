CREATE TABLE IF NOT EXISTS bottle_returns (
  id BIGSERIAL PRIMARY KEY,
  sale_id BIGINT REFERENCES sales(id),
  location TEXT NOT NULL,
  quantity INT NOT NULL,
  deposit_amount NUMERIC(12,2) NOT NULL,
  refund_amount NUMERIC(12,2) NOT NULL,
  receipt_reference TEXT,
  processed_by BIGINT REFERENCES users(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS damaged_stock (
  id BIGSERIAL PRIMARY KEY,
  location TEXT NOT NULL,
  product_id BIGINT NOT NULL REFERENCES products(id),
  quantity INT NOT NULL,
  reason TEXT,
  absorbed_cost NUMERIC(12,2) NOT NULL DEFAULT 0,
  recorded_by BIGINT REFERENCES users(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS purchase_orders (
  id BIGSERIAL PRIMARY KEY,
  supplier_id BIGINT REFERENCES suppliers(id),
  receipt_reference TEXT,
  status TEXT NOT NULL DEFAULT 'pending',
  total_cost NUMERIC(12,2) NOT NULL DEFAULT 0,
  received_at TIMESTAMPTZ,
  discrepancy TEXT,
  created_by BIGINT REFERENCES users(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS purchase_order_items (
  id BIGSERIAL PRIMARY KEY,
  purchase_order_id BIGINT NOT NULL REFERENCES purchase_orders(id) ON DELETE CASCADE,
  product_id BIGINT NOT NULL REFERENCES products(id),
  ordered_quantity INT NOT NULL,
  received_quantity INT NOT NULL DEFAULT 0,
  damaged_quantity INT NOT NULL DEFAULT 0,
  unit_cost NUMERIC(12,2) NOT NULL
);

CREATE TABLE IF NOT EXISTS deliveries (
  id BIGSERIAL PRIMARY KEY,
  sale_id BIGINT REFERENCES sales(id),
  customer_name TEXT,
  destination TEXT,
  driver_name TEXT,
  status TEXT NOT NULL DEFAULT 'pending',
  dispatched_at TIMESTAMPTZ,
  confirmed_at TIMESTAMPTZ,
  confirmed_by BIGINT REFERENCES users(id)
);

CREATE TABLE IF NOT EXISTS shift_records (
  id BIGSERIAL PRIMARY KEY,
  location TEXT NOT NULL,
  cashier_id BIGINT REFERENCES users(id),
  expected_cash NUMERIC(12,2) NOT NULL DEFAULT 0,
  actual_cash NUMERIC(12,2) NOT NULL DEFAULT 0,
  status TEXT NOT NULL DEFAULT 'open',
  cash_discrepancy NUMERIC(12,2) NOT NULL DEFAULT 0,
  inventory_discrepancy NUMERIC(12,2) NOT NULL DEFAULT 0,
  opened_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  closed_at TIMESTAMPTZ
);

CREATE TABLE IF NOT EXISTS payroll_payouts (
  id BIGSERIAL PRIMARY KEY,
  employee_id BIGINT NOT NULL REFERENCES employees(id),
  gross_amount NUMERIC(12,2) NOT NULL,
  advance_deduction NUMERIC(12,2) NOT NULL DEFAULT 0,
  net_amount NUMERIC(12,2) NOT NULL,
  remaining_balance NUMERIC(12,2) NOT NULL DEFAULT 0,
  approved_by BIGINT REFERENCES users(id),
  paid_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS audit_logs (
  id BIGSERIAL PRIMARY KEY,
  actor_id BIGINT REFERENCES users(id),
  action TEXT NOT NULL,
  entity_type TEXT NOT NULL,
  entity_id BIGINT,
  details TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
