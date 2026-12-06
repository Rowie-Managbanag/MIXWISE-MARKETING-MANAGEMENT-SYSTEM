ALTER TABLE shift_records
  ADD COLUMN IF NOT EXISTS owner_actual_cash NUMERIC(12,2),
  ADD COLUMN IF NOT EXISTS owner_cash_discrepancy NUMERIC(12,2),
  ADD COLUMN IF NOT EXISTS owner_cash_counts JSONB,
  ADD COLUMN IF NOT EXISTS owner_audited_by BIGINT REFERENCES users(id),
  ADD COLUMN IF NOT EXISTS owner_audited_at TIMESTAMPTZ;
