ALTER TABLE advances
  ADD COLUMN IF NOT EXISTS requested_by BIGINT REFERENCES users(id),
  ADD COLUMN IF NOT EXISTS requested_at TIMESTAMPTZ,
  ADD COLUMN IF NOT EXISTS approved_at TIMESTAMPTZ,
  ADD COLUMN IF NOT EXISTS rejected_by BIGINT REFERENCES users(id),
  ADD COLUMN IF NOT EXISTS rejected_at TIMESTAMPTZ,
  ADD COLUMN IF NOT EXISTS rejection_reason TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS disbursed_by BIGINT REFERENCES users(id),
  ADD COLUMN IF NOT EXISTS disbursed_at TIMESTAMPTZ,
  ADD COLUMN IF NOT EXISTS repaid_amount NUMERIC(12,2) NOT NULL DEFAULT 0;

UPDATE advances
SET requested_by=COALESCE(requested_by,approved_by),
    requested_at=COALESCE(requested_at,created_at)
WHERE requested_at IS NULL OR requested_by IS NULL;

UPDATE advances
SET status='disbursed',
    disbursed_by=COALESCE(disbursed_by,approved_by),
    disbursed_at=COALESCE(disbursed_at,created_at)
WHERE status='approved';

UPDATE advances
SET disbursed_by=COALESCE(disbursed_by,approved_by),
    disbursed_at=COALESCE(disbursed_at,created_at),
    repaid_amount=amount
WHERE status='deducted';

UPDATE advances
SET approved_at=created_at
WHERE status IN ('disbursed','deducted') AND approved_by IS NOT NULL AND approved_at IS NULL;

UPDATE employees e
SET wage_balance=
  COALESCE((SELECT SUM(a.net_wage) FROM attendance a WHERE a.employee_id=e.id),0)
  - COALESCE((SELECT SUM(a.amount) FROM advances a WHERE a.employee_id=e.id AND a.status IN ('disbursed','deducted')),0)
  - COALESCE((SELECT SUM(p.net_amount) FROM payroll_payouts p WHERE p.employee_id=e.id),0);

ALTER TABLE advances
  ALTER COLUMN status SET DEFAULT 'pending';

DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM pg_constraint
    WHERE conname='advances_status_check' AND conrelid='advances'::regclass
  ) THEN
    ALTER TABLE advances ADD CONSTRAINT advances_status_check
      CHECK (status IN ('pending','approved','rejected','disbursed','deducted'));
  END IF;
  IF NOT EXISTS (
    SELECT 1 FROM pg_constraint
    WHERE conname='advances_repaid_amount_check' AND conrelid='advances'::regclass
  ) THEN
    ALTER TABLE advances ADD CONSTRAINT advances_repaid_amount_check
      CHECK (repaid_amount >= 0 AND repaid_amount <= amount);
  END IF;
END $$;

CREATE INDEX IF NOT EXISTS idx_advances_employee_status_created
  ON advances(employee_id,status,created_at);
