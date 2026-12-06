-- name: GetReportSales :one
SELECT COALESCE(SUM(total), 0)::double precision AS total
FROM sales
WHERE status = 'completed'
  AND (sqlc.arg(start_date)::text = '' OR created_at >= sqlc.arg(start_date)::date)
  AND (sqlc.arg(end_date)::text = '' OR created_at < sqlc.arg(end_date)::date + INTERVAL '1 day')
  AND (sqlc.arg(location)::text = 'all' OR location = sqlc.arg(location)::text);

-- name: GetReportProductRevenue :one
SELECT COALESCE(SUM(subtotal - discount), 0)::double precision AS total
FROM sales
WHERE status = 'completed'
  AND (sqlc.arg(start_date)::text = '' OR created_at >= sqlc.arg(start_date)::date)
  AND (sqlc.arg(end_date)::text = '' OR created_at < sqlc.arg(end_date)::date + INTERVAL '1 day')
  AND (sqlc.arg(location)::text = 'all' OR location = sqlc.arg(location)::text);

-- name: GetReportBottleDeposits :one
SELECT COALESCE(SUM(bottle_deposit), 0)::double precision AS total
FROM sales
WHERE status = 'completed'
  AND (sqlc.arg(start_date)::text = '' OR created_at >= sqlc.arg(start_date)::date)
  AND (sqlc.arg(end_date)::text = '' OR created_at < sqlc.arg(end_date)::date + INTERVAL '1 day')
  AND (sqlc.arg(location)::text = 'all' OR location = sqlc.arg(location)::text);

-- name: GetReportBottleRefunds :one
SELECT COALESCE(SUM(refund_amount), 0)::double precision AS total
FROM bottle_returns
WHERE (sqlc.arg(start_date)::text = '' OR created_at >= sqlc.arg(start_date)::date)
  AND (sqlc.arg(end_date)::text = '' OR created_at < sqlc.arg(end_date)::date + INTERVAL '1 day')
  AND (sqlc.arg(location)::text = 'all' OR location = sqlc.arg(location)::text);

-- name: GetReportExpenses :one
SELECT COALESCE(SUM(amount), 0)::double precision AS total
FROM petty_expenses
WHERE (sqlc.arg(start_date)::text = '' OR created_at >= sqlc.arg(start_date)::date)
  AND (sqlc.arg(end_date)::text = '' OR created_at < sqlc.arg(end_date)::date + INTERVAL '1 day')
  AND (sqlc.arg(location)::text = 'all' OR location = sqlc.arg(location)::text);

-- name: GetReportPurchaseCost :one
SELECT COALESCE(SUM(total_cost), 0)::double precision AS total
FROM purchase_orders
WHERE status = 'completed'
  AND (
      sqlc.arg(start_date)::text = ''
      OR COALESCE(supplier_receipt_date, received_at::date, created_at::date) >= sqlc.arg(start_date)::date
  )
  AND (
      sqlc.arg(end_date)::text = ''
      OR COALESCE(supplier_receipt_date, received_at::date, created_at::date) < sqlc.arg(end_date)::date + 1
  )
  AND (sqlc.arg(location)::text = 'all' OR sqlc.arg(location)::text = 'warehouse');

-- name: GetReportPayrollCost :one
SELECT COALESCE(SUM(net_wage), 0)::double precision AS total
FROM attendance
WHERE (sqlc.arg(start_date)::text = '' OR work_date >= sqlc.arg(start_date)::date)
  AND (sqlc.arg(end_date)::text = '' OR work_date < sqlc.arg(end_date)::date + INTERVAL '1 day');

-- name: GetReportProductMovement :many
SELECT p.name AS product, COALESCE(movement.units_sold, 0)::bigint AS units_sold
FROM products p
LEFT JOIN (
    SELECT si.product_id, SUM(si.quantity)::bigint AS units_sold
    FROM sale_items si
    JOIN sales s ON s.id = si.sale_id
    WHERE s.status = 'completed'
      AND (sqlc.arg(start_date)::text = '' OR s.created_at >= sqlc.arg(start_date)::date)
      AND (sqlc.arg(end_date)::text = '' OR s.created_at < sqlc.arg(end_date)::date + INTERVAL '1 day')
      AND (sqlc.arg(location)::text = 'all' OR s.location = sqlc.arg(location)::text)
    GROUP BY si.product_id
) movement ON movement.product_id = p.id
WHERE p.active = true
ORDER BY units_sold DESC, p.name;
