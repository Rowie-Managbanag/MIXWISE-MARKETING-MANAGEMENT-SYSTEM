-- name: ListRecentSales :many
SELECT
    id,
    sale_type,
    location,
    subtotal::double precision AS subtotal,
    discount::double precision AS discount,
    bottle_deposit::double precision AS bottle_deposit,
    total::double precision AS total,
    status,
    created_at
FROM sales
ORDER BY created_at DESC
LIMIT 100;

-- name: GetStoreSaleProduct :one
SELECT
    i.quantity,
    p.name,
    p.retail_price::double precision AS unit_price,
    p.bottle_deposit::double precision AS bottle_deposit
FROM inventory i
JOIN products p ON p.id = i.product_id
WHERE i.location = 'store'
  AND i.product_id = sqlc.arg(product_id)::bigint;

-- name: GetWarehouseSaleProduct :one
SELECT
    i.quantity,
    p.name,
    p.wholesale_price::double precision AS unit_price,
    p.bottle_deposit::double precision AS bottle_deposit
FROM inventory i
JOIN products p ON p.id = i.product_id
WHERE i.location = 'warehouse'
  AND i.product_id = sqlc.arg(product_id)::bigint;

-- name: GetActiveCustomerDiscount :one
SELECT suki_discount::double precision AS suki_discount
FROM customers
WHERE id = sqlc.arg(customer_id)::bigint
  AND active = true
  AND suki_status = 'approved';

-- name: UpdateInventoryForSale :exec
UPDATE inventory
SET
    quantity = sqlc.arg(quantity)::bigint::integer,
    empty_bottles = empty_bottles + sqlc.arg(returned_bottles)::bigint::integer
WHERE location = sqlc.arg(location)
  AND product_id = sqlc.arg(product_id)::bigint;

-- name: CreateSale :one
INSERT INTO sales (
    sale_type,
    location,
    customer_id,
    cashier_id,
    subtotal,
    discount,
    bottle_deposit,
    total,
    status
)
VALUES (
    sqlc.arg(sale_type),
    sqlc.arg(location),
    sqlc.narg(customer_id)::bigint,
    sqlc.arg(cashier_id)::bigint,
    sqlc.arg(subtotal)::double precision::numeric,
    sqlc.arg(discount)::double precision::numeric,
    sqlc.arg(bottle_deposit)::double precision::numeric,
    sqlc.arg(total)::double precision::numeric,
    'completed'
)
RETURNING id, created_at;

-- name: CreateSaleItem :exec
INSERT INTO sale_items (
    sale_id,
    product_id,
    quantity,
    unit_price,
    line_total,
    returned_bottles,
    bottle_deposit
)
VALUES (
    sqlc.arg(sale_id)::bigint,
    sqlc.arg(product_id)::bigint,
    sqlc.arg(quantity)::bigint::integer,
    sqlc.arg(unit_price)::double precision::numeric,
    sqlc.arg(line_total)::double precision::numeric,
    sqlc.arg(returned_bottles)::bigint::integer,
    sqlc.arg(bottle_deposit)::double precision::numeric
);
