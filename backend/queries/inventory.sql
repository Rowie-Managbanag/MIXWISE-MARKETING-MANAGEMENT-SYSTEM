-- name: ListInventory :many
SELECT
    i.location,
    p.name,
    i.quantity,
    i.empty_bottles,
    p.reorder_level
FROM inventory i
JOIN products p ON p.id = i.product_id
ORDER BY i.location, p.name;

-- name: ListInventoryCountAudits :many
SELECT
    a.id,
    a.location,
    p.name AS product,
    a.system_quantity,
    a.physical_quantity,
    a.discrepancy,
    COALESCE(u.name, '') AS recorded_by,
    a.created_at
FROM inventory_count_audits a
JOIN products p ON p.id = a.product_id
LEFT JOIN users u ON u.id = a.recorded_by
ORDER BY a.created_at DESC, a.id DESC
LIMIT 100;

-- name: GetActiveProductForInventoryCount :one
SELECT id
FROM products
WHERE id = sqlc.arg(product_id)::bigint
  AND active = true;

-- name: EnsureInventoryCountRow :exec
INSERT INTO inventory (location, product_id, quantity, empty_bottles)
VALUES (sqlc.arg(location)::text, sqlc.arg(product_id)::bigint, 0, 0)
ON CONFLICT (location, product_id) DO NOTHING;

-- name: LockInventoryCountQuantity :one
SELECT quantity
FROM inventory
WHERE location = sqlc.arg(location)::text
  AND product_id = sqlc.arg(product_id)::bigint
FOR UPDATE;

-- name: CreateInventoryCountAudit :one
INSERT INTO inventory_count_audits (
    location, product_id, system_quantity, physical_quantity, discrepancy, recorded_by
)
VALUES (
    sqlc.arg(location)::text,
    sqlc.arg(product_id)::bigint,
    sqlc.arg(system_quantity)::bigint::integer,
    sqlc.arg(physical_quantity)::bigint::integer,
    sqlc.arg(discrepancy)::bigint::integer,
    sqlc.arg(recorded_by)::bigint
)
RETURNING id;
