CREATE TABLE IF NOT EXISTS inventory_count_audits (
  id BIGSERIAL PRIMARY KEY,
  location TEXT NOT NULL CHECK (location IN ('warehouse', 'store')),
  product_id BIGINT NOT NULL REFERENCES products(id),
  system_quantity INT NOT NULL,
  physical_quantity INT NOT NULL,
  discrepancy INT NOT NULL,
  recorded_by BIGINT REFERENCES users(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_inventory_count_audits_created
  ON inventory_count_audits(created_at DESC);
