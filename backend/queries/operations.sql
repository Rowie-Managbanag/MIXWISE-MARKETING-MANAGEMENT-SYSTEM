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
    sr.id,
    sr.location,
    sr.expected_cash::double precision AS expected_cash,
    sr.actual_cash::double precision AS actual_cash,
    sr.status,
    sr.cash_discrepancy::double precision AS cash_discrepancy,
    sr.inventory_discrepancy::double precision AS inventory_discrepancy,
    sr.cash_counts::text AS cash_counts,
    COALESCE(sr.owner_actual_cash, 0)::double precision AS owner_actual_cash,
    COALESCE(sr.owner_cash_discrepancy, 0)::double precision AS owner_cash_discrepancy,
    COALESCE(sr.owner_cash_counts, '{}'::jsonb)::text AS owner_cash_counts,
    COALESCE(u.name, '') AS owner_audited_by,
    COALESCE(cashier.name, '') AS cashier,
    sr.owner_audited_at,
    sr.opened_at,
    sr.closed_at
FROM shift_records sr
LEFT JOIN users u ON u.id = sr.owner_audited_by
LEFT JOIN users cashier ON cashier.id = sr.cashier_id
ORDER BY sr.opened_at DESC
LIMIT 100;

-- name: ListRecentCashDrawerAudits :many
SELECT
    cda.id,
    cda.location,
    cda.expected_cash::double precision AS expected_cash,
    cda.actual_cash::double precision AS actual_cash,
    cda.cash_discrepancy::double precision AS cash_discrepancy,
    cda.cash_counts::text AS cash_counts,
    COALESCE(u.name, '') AS audited_by,
    cda.audited_at
FROM cash_drawer_audits cda
LEFT JOIN users u ON u.id = cda.audited_by
ORDER BY cda.audited_at DESC, cda.id DESC
LIMIT 100;

-- name: ListSupplierProductPrices :many
SELECT
    spp.supplier_id,
    s.name AS supplier,
    spp.product_id,
    p.name AS product,
    spp.unit_cost::double precision AS unit_cost,
    COALESCE(u.name, '') AS updated_by,
    spp.updated_at
FROM supplier_product_prices spp
JOIN suppliers s ON s.id = spp.supplier_id
JOIN products p ON p.id = spp.product_id
JOIN users u ON u.id = spp.updated_by
ORDER BY s.name, p.name;

-- name: ListRecentStockTransactions :many
SELECT
    st.id,
    st.location,
    p.name AS product,
    st.type AS transaction_type,
    st.quantity,
    COALESCE(st.reference, '') AS reference,
    COALESCE(st.unit_cost, 0)::double precision AS unit_cost,
    st.unit_cost IS NOT NULL AS has_unit_cost,
    COALESCE(u.name, '') AS recorded_by,
    st.created_at
FROM stock_transactions st
JOIN products p ON p.id = st.product_id
LEFT JOIN users u ON u.id = st.created_by
ORDER BY st.created_at DESC, st.id DESC
LIMIT 250;
