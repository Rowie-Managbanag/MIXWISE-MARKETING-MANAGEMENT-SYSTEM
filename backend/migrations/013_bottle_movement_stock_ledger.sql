INSERT INTO stock_transactions (
  location,
  product_id,
  type,
  quantity,
  reference,
  created_by,
  created_at
)
SELECT
  s.location,
  si.product_id,
  'bottle_exchange',
  SUM(si.returned_bottles)::integer,
  'sale:' || s.id,
  s.cashier_id,
  s.created_at
FROM sales s
JOIN sale_items si ON si.sale_id = s.id
WHERE si.returned_bottles > 0
GROUP BY s.id, s.location, si.product_id, s.cashier_id, s.created_at
HAVING NOT EXISTS (
  SELECT 1
  FROM stock_transactions existing
  WHERE existing.type = 'bottle_exchange'
    AND existing.reference = 'sale:' || s.id
    AND existing.product_id = si.product_id
);

INSERT INTO stock_transactions (
  location,
  product_id,
  type,
  quantity,
  reference,
  created_by,
  created_at
)
SELECT
  br.location,
  br.product_id,
  'bottle_return',
  br.quantity,
  'bottle_return:' || br.id,
  br.processed_by,
  br.created_at
FROM bottle_returns br
WHERE NOT EXISTS (
  SELECT 1
  FROM stock_transactions existing
  WHERE existing.type = 'bottle_return'
    AND existing.reference = 'bottle_return:' || br.id
);
