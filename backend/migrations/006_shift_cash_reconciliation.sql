ALTER TABLE advances
  ADD COLUMN IF NOT EXISTS disbursement_location TEXT;

ALTER TABLE payroll_payouts
  ADD COLUMN IF NOT EXISTS location TEXT;

ALTER TABLE shift_records
  ADD COLUMN IF NOT EXISTS cash_counts JSONB NOT NULL DEFAULT '{}'::jsonb;

DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM pg_constraint
    WHERE conname = 'advances_disbursement_location_check'
      AND conrelid = 'advances'::regclass
  ) THEN
    ALTER TABLE advances ADD CONSTRAINT advances_disbursement_location_check
      CHECK (disbursement_location IS NULL OR disbursement_location IN ('warehouse', 'store'));
  END IF;

  IF NOT EXISTS (
    SELECT 1 FROM pg_constraint
    WHERE conname = 'payroll_payouts_location_check'
      AND conrelid = 'payroll_payouts'::regclass
  ) THEN
    ALTER TABLE payroll_payouts ADD CONSTRAINT payroll_payouts_location_check
      CHECK (location IS NULL OR location IN ('warehouse', 'store'));
  END IF;
END $$;
