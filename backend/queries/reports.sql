-- name: GetReportSales :one
SELECT COALESCE(SUM(total), 0)::double precision AS total
FROM sales
WHERE status = 'completed'
  AND (sqlc.arg(start_date)::text = '' OR created_at >= sqlc.arg(start_date)::date)
  AND (sqlc.arg(end_date)::text = '' OR created_at < sqlc.arg(end_date)::date + INTERVAL '1 day')
  AND (sqlc.arg(location)::text = 'all' OR location = sqlc.arg(location)::text);

-- name: GetReportPurchaseCost :one
SELECT COALESCE(SUM(total_cost), 0)::double precision AS total
FROM purchase_orders
WHERE status = 'completed'
  AND (
      sqlc.arg(start_date)::text = ''
      OR COALESCE(received_at, created_at) >= sqlc.arg(start_date)::date
  )
  AND (
      sqlc.arg(end_date)::text = ''
      OR COALESCE(received_at, created_at) < sqlc.arg(end_date)::date + INTERVAL '1 day'
  )
  AND (sqlc.arg(location)::text = 'all' OR sqlc.arg(location)::text = 'warehouse');

-- name: GetReportPayrollCost :one
SELECT COALESCE(SUM(net_amount), 0)::double precision AS total
FROM payroll_payouts
WHERE (sqlc.arg(start_date)::text = '' OR paid_at >= sqlc.arg(start_date)::date)
  AND (sqlc.arg(end_date)::text = '' OR paid_at < sqlc.arg(end_date)::date + INTERVAL '1 day');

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
