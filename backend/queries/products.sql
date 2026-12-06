-- name: ListActiveProducts :many
SELECT
    id,
    name,
    category,
    retail_price::double precision AS retail_price,
    wholesale_price::double precision AS wholesale_price,
    bottle_deposit::double precision AS bottle_deposit,
    reorder_level
FROM products
WHERE active = true
ORDER BY name;

-- name: CreateProduct :exec
INSERT INTO products (
    name,
    category,
    retail_price,
    wholesale_price,
    bottle_deposit,
    reorder_level
) VALUES (
    sqlc.arg(name),
    sqlc.arg(category),
    sqlc.arg(retail_price)::double precision::numeric,
    sqlc.arg(wholesale_price)::double precision::numeric,
    sqlc.arg(bottle_deposit)::double precision::numeric,
    sqlc.arg(reorder_level)::bigint::integer
);

-- name: UpdateProductPrices :exec
UPDATE products
SET
    retail_price = sqlc.arg(retail_price)::double precision::numeric,
    wholesale_price = sqlc.arg(wholesale_price)::double precision::numeric,
    bottle_deposit = sqlc.arg(bottle_deposit)::double precision::numeric,
    reorder_level = sqlc.arg(reorder_level)::bigint::integer
WHERE id = sqlc.arg(id);
