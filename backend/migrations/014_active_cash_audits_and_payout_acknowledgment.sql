ALTER TABLE payroll_payouts
  ADD COLUMN IF NOT EXISTS employee_acknowledgment TEXT NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS cash_drawer_audits (
  id BIGSERIAL PRIMARY KEY,
  location TEXT NOT NULL CHECK (location IN ('store', 'warehouse')),
  expected_cash NUMERIC(12,2) NOT NULL,
  actual_cash NUMERIC(12,2) NOT NULL,
  cash_discrepancy NUMERIC(12,2) NOT NULL,
  cash_counts JSONB NOT NULL,
  audited_by BIGINT REFERENCES users(id),
  audited_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS cash_drawer_audits_audited_at_idx
  ON cash_drawer_audits (audited_at DESC);
