UPDATE customers
SET suki_discount = 0
WHERE suki_discount < 0 OR suki_discount > 100;

ALTER TABLE customers
  ADD COLUMN suki_status TEXT NOT NULL DEFAULT 'standard'
  CHECK (suki_status IN ('standard', 'pending', 'approved'));

ALTER TABLE customers
  ADD CONSTRAINT customers_suki_discount_range
  CHECK (suki_discount >= 0 AND suki_discount <= 100);

UPDATE customers
SET suki_status = CASE
  WHEN suki_discount > 0 THEN 'approved'
  ELSE 'standard'
END;
