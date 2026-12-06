-- name: GetTodaySales :one
SELECT COALESCE(SUM(total), 0)::double precision AS total
FROM sales
WHERE created_at::date = CURRENT_DATE;

-- name: GetMonthSales :one
SELECT COALESCE(SUM(total), 0)::double precision AS total
FROM sales
WHERE date_trunc('month', created_at) = date_trunc('month', CURRENT_DATE);

-- name: GetInventoryUnits :one
SELECT COALESCE(SUM(quantity), 0)::double precision AS total
FROM inventory;

-- name: GetActiveAdvanceBalance :one
SELECT COALESCE(SUM(amount - repaid_amount), 0)::double precision AS total
FROM advances
WHERE status = 'disbursed';
