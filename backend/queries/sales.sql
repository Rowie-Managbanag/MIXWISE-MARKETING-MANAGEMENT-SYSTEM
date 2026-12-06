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
