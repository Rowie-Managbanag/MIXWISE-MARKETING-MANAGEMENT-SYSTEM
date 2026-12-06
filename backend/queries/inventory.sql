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
