-- name: ListPurchaseOrders :many
SELECT
    po.id,
    COALESCE(s.name, '') AS supplier,
    COALESCE(po.receipt_reference, '') AS receipt_reference,
    po.supplier_receipt_date,
    po.status,
    po.total_cost::double precision AS total_cost,
    COALESCE(po.discrepancy, '') AS discrepancy,
    po.created_at
FROM purchase_orders po
LEFT JOIN suppliers s ON s.id = po.supplier_id
ORDER BY po.created_at DESC;

-- name: ListDamagedStock :many
SELECT
    d.id,
    d.location,
    p.name AS product,
    d.quantity,
    COALESCE(d.reason, '') AS reason,
    d.absorbed_cost::double precision AS absorbed_cost,
    d.created_at
FROM damaged_stock d
JOIN products p ON p.id = d.product_id
ORDER BY d.created_at DESC;

-- name: ListDeliveries :many
SELECT
    id,
    COALESCE(sale_id, 0) AS sale_id,
    COALESCE(customer_name, '') AS customer_name,
    COALESCE(destination, '') AS destination,
    COALESCE(driver_name, '') AS driver_name,
    status,
    dispatched_at,
    confirmed_at
FROM deliveries
ORDER BY id DESC;

-- name: ListRecentShifts :many
SELECT
    id,
    location,
    expected_cash::double precision AS expected_cash,
    actual_cash::double precision AS actual_cash,
    status,
    cash_discrepancy::double precision AS cash_discrepancy,
    inventory_discrepancy::double precision AS inventory_discrepancy,
    cash_counts::text AS cash_counts,
    opened_at,
    closed_at
FROM shift_records
ORDER BY opened_at DESC
LIMIT 100;
