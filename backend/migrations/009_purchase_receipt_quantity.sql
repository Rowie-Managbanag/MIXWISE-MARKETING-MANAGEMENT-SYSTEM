ALTER TABLE purchase_order_items
  ADD COLUMN IF NOT EXISTS receipt_quantity INT NOT NULL DEFAULT 0;

ALTER TABLE purchase_orders
  ADD COLUMN IF NOT EXISTS supplier_receipt_date DATE;

UPDATE purchase_order_items poi
SET receipt_quantity = poi.received_quantity
FROM purchase_orders po
WHERE poi.purchase_order_id = po.id
  AND po.status = 'completed'
  AND poi.receipt_quantity = 0;

UPDATE purchase_orders
SET supplier_receipt_date = received_at::date
WHERE status = 'completed'
  AND supplier_receipt_date IS NULL
  AND received_at IS NOT NULL;
