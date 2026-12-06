UPDATE purchase_orders
SET status = 'awaiting_approval'
WHERE status = 'pending';
