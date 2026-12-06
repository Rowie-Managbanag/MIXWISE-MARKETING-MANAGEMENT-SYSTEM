ALTER TABLE sale_items
  ADD COLUMN IF NOT EXISTS bottle_deposit NUMERIC(12,2);

UPDATE sale_items si
SET bottle_deposit=p.bottle_deposit
FROM products p
WHERE p.id=si.product_id AND si.bottle_deposit IS NULL;

ALTER TABLE sale_items
  ALTER COLUMN bottle_deposit SET DEFAULT 0,
  ALTER COLUMN bottle_deposit SET NOT NULL;

ALTER TABLE bottle_returns
  ADD COLUMN IF NOT EXISTS product_id BIGINT REFERENCES products(id);

CREATE INDEX IF NOT EXISTS idx_bottle_returns_sale_product
  ON bottle_returns(sale_id,product_id);
