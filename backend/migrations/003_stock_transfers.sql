CREATE TABLE IF NOT EXISTS stock_transfers (
  id BIGSERIAL PRIMARY KEY,
  source_location TEXT NOT NULL CHECK (source_location IN ('warehouse','store')),
  destination_location TEXT NOT NULL CHECK (destination_location IN ('warehouse','store')),
  status TEXT NOT NULL DEFAULT 'requested' CHECK (status IN ('requested','released','completed','rejected')),
  requested_by BIGINT NOT NULL REFERENCES users(id),
  released_by BIGINT REFERENCES users(id),
  received_by BIGINT REFERENCES users(id),
  rejected_by BIGINT REFERENCES users(id),
  rejection_reason TEXT NOT NULL DEFAULT '',
  requested_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  released_at TIMESTAMPTZ,
  received_at TIMESTAMPTZ,
  rejected_at TIMESTAMPTZ,
  CHECK (source_location <> destination_location),
  CHECK (
    (status = 'requested' AND released_at IS NULL AND received_at IS NULL AND rejected_at IS NULL)
    OR (status = 'released' AND released_at IS NOT NULL AND received_at IS NULL AND rejected_at IS NULL)
    OR (status = 'completed' AND released_at IS NOT NULL AND received_at IS NOT NULL AND rejected_at IS NULL)
    OR (status = 'rejected' AND released_at IS NULL AND received_at IS NULL AND rejected_at IS NOT NULL)
  )
);

CREATE TABLE IF NOT EXISTS stock_transfer_items (
  id BIGSERIAL PRIMARY KEY,
  transfer_id BIGINT NOT NULL REFERENCES stock_transfers(id),
  product_id BIGINT NOT NULL REFERENCES products(id),
  quantity INT NOT NULL CHECK (quantity > 0),
  UNIQUE (transfer_id, product_id)
);

CREATE INDEX IF NOT EXISTS idx_stock_transfers_status_requested_at
  ON stock_transfers(status, requested_at DESC);
